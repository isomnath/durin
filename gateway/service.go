package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

// Tool labels of durin_gateway_decisions_total for the calls that are not tool calls.
const (
	toolLabelModel = "model"
	toolLabelSpawn = "spawn"
)

// bearerPrefix starts the Authorization header of every /v1 call.
const bearerPrefix = "Bearer "

// payoutOrderID is the order_id shape a payout must carry. Anything else is a malformed body.
var payoutOrderID = regexp.MustCompile(`^order-[a-z0-9]+$`)

// ToolRunFunc runs one allowed, scoped and injected tool call and returns the raw result, before the
// scrub. userID is the calling agent's user. An unreachable upstream wraps errs.ErrUpstreamUnavailable.
type ToolRunFunc func(ctx context.Context, userID string, req contracts.ExecRequest) (contracts.ToolResult, error)

// NewToolRun is the ToolRunFunc that durin wires: payout goes to the payout client and every
// other tool to the executor. A nil executor answers 503. An executor error passes through as it is: an
// ErrUpstreamUnavailable is a 503 and any other error is a fault, a 500. A result maps in
// ExecToolResult.
func NewToolRun(executor Executor, payout *PayoutClient) ToolRunFunc {
	return func(ctx context.Context, _ string, req contracts.ExecRequest) (contracts.ToolResult, error) {
		if req.Tool == ToolPayout {
			if payout == nil {
				return contracts.ToolResult{}, fmt.Errorf("%w: no payout client", errs.ErrUpstreamUnavailable)
			}
			return payout.Pay(ctx, req)
		}
		if executor == nil {
			return contracts.ToolResult{}, fmt.Errorf("%w: no executor for tool %s", errs.ErrUpstreamUnavailable, req.Tool)
		}
		result, err := executor.Run(ctx, req)
		if err != nil {
			return contracts.ToolResult{}, err
		}
		return ExecToolResult(result), nil
	}
}

// ExecToolResult is the mapping of an ExecResult to the agent's tool result: ok, exit_code,
// stdout and stderr are copied. An ok result carries no error. A failed result keeps its error only
// when it is one of contracts.ExecErrorCodes, and any other value, empty included, becomes exec_failed,
// so executor text never reaches the agent as an error code. The scrubber runs on it afterwards.
func ExecToolResult(result contracts.ExecResult) contracts.ToolResult {
	code := ""
	if !result.OK {
		code = result.Error
		if !contracts.IsExecErrorCode(code) {
			code = contracts.ExecErrorExecFailed
		}
	}
	return contracts.ToolResult{
		OK:    result.OK,
		Error: code,
		Fields: map[string]interface{}{
			"exit_code": result.ExitCode,
			"stdout":    result.Stdout,
			"stderr":    result.Stderr,
		},
	}
}

// Denial is an audited refusal: the errs sentinel of the reason, the reason and the audit line's ID.
// The controller writes it with contracts.DenyErrorResponse and the sentinel's public message.
type Denial struct {
	Err     error
	Reason  string
	AuditID string
}

func (d *Denial) Error() string {
	return d.Err.Error()
}

// Unwrap returns the sentinel, so errs.Classify and errs.Public see it.
func (d *Denial) Unwrap() error {
	return d.Err
}

// ServiceDeps are the gateway service's collaborators. Router and Orchestrator may be nil: model calls
// and spawns then answer 503 and step signals are dropped.
type ServiceDeps struct {
	Verifier           TokenVerifier
	Registry           AgentRegistry
	Policies           *Policies
	Budgets            *TokenBudgets
	Auditor            Auditor
	Injector           *Injector
	Scrubber           *Scrubber
	Steps              StepStore
	Router             ModelRouter
	Orchestrator       Orchestrator
	RunTool            ToolRunFunc
	Releaser           AgentReleaser
	Metrics            *obs.Metrics
	AgentNamespace     string
	ModelReserveTokens int
	RequirePeer        bool
	Now                func() time.Time
}

// Service is the gateway pipeline: the one place where every agent effect is authorized, metered and
// attributed. Every decision comes from the verified identity, the policy and the stored grant, never
// from model output or tool-result text.
type Service struct {
	verifier      TokenVerifier
	registry      AgentRegistry
	policies      *Policies
	budgets       *TokenBudgets
	auditor       Auditor
	injector      *Injector
	scrubber      *Scrubber
	steps         StepStore
	router        ModelRouter
	orchestrator  Orchestrator
	runTool       ToolRunFunc
	releaser      AgentReleaser
	metrics       *obs.Metrics
	calls         *ToolCallCounter
	namespace     string
	reserveTokens int
	requirePeer   bool
	now           func() time.Time
	runsMu        sync.Mutex
	runs          map[string]string
	spawnsMu      sync.Mutex
	spawnOrdinals map[string]int
}

// NewService builds the gateway service.
func NewService(deps ServiceDeps) *Service {
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		verifier:      deps.Verifier,
		registry:      deps.Registry,
		policies:      deps.Policies,
		budgets:       deps.Budgets,
		auditor:       deps.Auditor,
		injector:      deps.Injector,
		scrubber:      deps.Scrubber,
		steps:         deps.Steps,
		router:        deps.Router,
		orchestrator:  deps.Orchestrator,
		runTool:       deps.RunTool,
		releaser:      deps.Releaser,
		runs:          map[string]string{},
		spawnOrdinals: map[string]int{},
		metrics:       deps.Metrics,
		calls:         NewToolCallCounter(),
		namespace:     deps.AgentNamespace,
		reserveTokens: deps.ModelReserveTokens,
		requirePeer:   deps.RequirePeer,
		now:           now,
	}
}

// Identify verifies the bearer token and the Istio peer. xfcc holds every X-Forwarded-Client-Cert
// value: none means the header is absent, which is a 401 when GATEWAY_REQUIRE_PEER is true and else
// leaves the token alone to decide. A present header that does not name one cluster workload is a 401.
// Every failure wraps errs.ErrUnauthenticated. The token is never logged.
func (s *Service) Identify(ctx context.Context, authorization string, xfcc []string) (contracts.AgentIdentity, error) {
	token, ok := strings.CutPrefix(authorization, bearerPrefix)
	token = strings.TrimSpace(token)
	if !ok || token == "" {
		return contracts.AgentIdentity{}, s.unauthenticated(fmt.Errorf("%w: no bearer token", errs.ErrUnauthenticated))
	}
	if len(xfcc) == 0 && s.requirePeer {
		return contracts.AgentIdentity{}, s.unauthenticated(fmt.Errorf("%w: no Istio peer", errs.ErrUnauthenticated))
	}
	peer := ""
	if len(xfcc) > 0 {
		var err error
		if peer, err = PeerServiceAccount(strings.Join(xfcc, ",")); err != nil {
			return contracts.AgentIdentity{}, s.unauthenticated(fmt.Errorf("%w: %v", errs.ErrUnauthenticated, err))
		}
	}
	id, err := s.verifier.Verify(ctx, token, peer)
	if err != nil {
		return contracts.AgentIdentity{}, s.unauthenticated(err)
	}
	return id, nil
}

func (s *Service) unauthenticated(err error) error {
	log.Log.For(log.ContextGateway, log.IDs{}).Warnf("agent not authenticated: %s", s.scrubber.Redact(err.Error()))
	return err
}

// RefuseUnauthenticated audits a 401 on a model, tool or spawn call and returns its Denial.
// The target is the tool name for a tool call and unknown otherwise, because the body is not read
// before identity.
func (s *Service) RefuseUnauthenticated(ctx context.Context, kind, tool string) error {
	target := contracts.Unknown
	if kind == contracts.KindTool {
		target = tool
	}
	unknown := contracts.AgentIdentity{
		AgentID: contracts.Unknown, Role: contracts.Unknown, UserID: contracts.Unknown,
		Tenant: contracts.Unknown, WorkflowID: contracts.Unknown,
	}
	auditID, err := s.record(ctx, unknown, kind, target, contracts.ReasonUnauthenticated, contracts.Usage{})
	if err != nil {
		return err
	}
	return &Denial{Err: errs.ErrUnauthenticated, Reason: contracts.ReasonUnauthenticated, AuditID: auditID}
}

// CallTool runs one tool call in the pinned order: cap counter plus one and the cap, expiry,
// grant, user scope, inject, run, scrub (inside JSON stdout too), audit, signal. A payout without a valid order_id is a malformed
// body only for a caller whose grant lists payout: it is refused before anything is counted or audited.
// Every other caller goes through the cap and CheckTool and gets an audited, counted not_granted.
func (s *Service) CallTool(ctx context.Context, id contracts.AgentIdentity, tool string,
	req contracts.ToolCallRequest) (contracts.ToolCallResponse, error) {
	if tool == ToolPayout && s.policies.ListsTool(id, ToolPayout) {
		if order, ok := req.Args[ArgOrderID].(string); !ok || !payoutOrderID.MatchString(order) {
			return contracts.ToolCallResponse{}, fmt.Errorf("%w: payout needs order_id order-<id>", errs.ErrInvalidRequest)
		}
	}
	// A fault from here on (a grant fault in CheckTool or Grant, a failed Inject) answers 500 with
	// no audit line and no decision metric, though the call already counts toward the cap and
	// durin_tool_calls_total. A fault is not a decision, so it has no deny reason. The controller
	// suite pins it.
	s.metrics.IncToolCall(id.AgentID)
	if s.calls.Next(id.AgentID) > s.toolCallCap(ctx, id) {
		return contracts.ToolCallResponse{}, s.deny(ctx, id, contracts.KindTool, tool, contracts.ReasonToolCallLimit)
	}
	decision, err := s.policies.CheckTool(ctx, id, tool, req.Args)
	if err != nil {
		return contracts.ToolCallResponse{}, err
	}
	if !decision.Allow {
		return contracts.ToolCallResponse{}, s.deny(ctx, id, contracts.KindTool, tool, decision.Reason)
	}
	grant, err := s.policies.Grant(ctx, id.AgentID)
	if err != nil {
		return contracts.ToolCallResponse{}, err
	}
	execReq, err := s.injector.Inject(contracts.ExecRequest{
		AgentID:        id.AgentID,
		WorkflowID:     id.WorkflowID,
		Tool:           tool,
		Args:           ScopedArgs(grant, tool, req.Args),
		IdempotencyKey: id.WorkflowID,
	})
	if err != nil {
		return contracts.ToolCallResponse{}, err
	}
	result, runErr := s.runTool(ctx, id.UserID, execReq)
	var scrubbed contracts.ToolResult
	if runErr == nil {
		if err := s.scrubber.ScrubToolResultInto(result, id.UserID, &scrubbed); err != nil {
			runErr = err
		}
	}
	if err := s.allow(ctx, id, contracts.KindTool, tool, contracts.Usage{}); err != nil {
		return contracts.ToolCallResponse{}, err
	}
	if runErr != nil {
		return contracts.ToolCallResponse{}, s.upstream(id, runErr)
	}
	return contracts.ToolCallResponse{Result: scrubbed}, nil
}

// CompleteModel runs one model turn in the pinned order (ordered so the reserve can see the
// input): expiry, redact the agent's messages and tool specs, estimate the input tokens, budget
// reserve, router, settle, scrub, audit, signal. The input estimate is ceil(JSON bytes of the redacted
// messages and tool specs / 4). The hold is min(estimate + GATEWAY_MODEL_RESERVE_TOKENS, remaining), and
// an estimate that leaves no output token in what remains is a budget_exhausted deny before any
// provider sees the call. The router gets the hold minus the estimate as MaxTokens, the output
// allowance. A successful reply that reports no usage is charged its full hold. A failed router call
// settles zero, which releases the hold. A failed redaction is a fault: 500, no audit line.
func (s *Service) CompleteModel(ctx context.Context, id contracts.AgentIdentity,
	req contracts.ModelCompleteRequest) (contracts.ModelCompleteResponse, error) {
	// Every step of the agent runtime starts with one model call, a replayed step included, so this is
	// where the agent's spawn ordinals start again (spawnKey).
	s.resetSpawnOrdinal(id.AgentID)
	grant, err := s.policies.Grant(ctx, id.AgentID)
	if err != nil {
		return contracts.ModelCompleteResponse{}, err
	}
	target := grant.Tier
	if GrantExpired(grant, s.now()) {
		return contracts.ModelCompleteResponse{}, s.deny(ctx, id, contracts.KindModel, target, contracts.ReasonGrantExpired)
	}
	// The agent's messages and tool specs are untrusted and may carry a secret, so they get the
	// secret redaction before any provider sees them. Only redaction, no user-scope drop.
	var messages []contracts.Message
	var tools []contracts.ToolSpec
	if err := s.scrubber.RedactInto(req.Messages, &messages); err != nil {
		return contracts.ModelCompleteResponse{}, err
	}
	if err := s.scrubber.RedactInto(req.Tools, &tools); err != nil {
		return contracts.ModelCompleteResponse{}, err
	}
	estimate, err := estimateInputTokens(messages, tools)
	if err != nil {
		return contracts.ModelCompleteResponse{}, err
	}
	reservationID, held, allowance, err := s.budgets.reserve(id.AgentID, estimate, s.reserveTokens)
	if errors.Is(err, errs.ErrBudgetExhausted) {
		return contracts.ModelCompleteResponse{}, s.deny(ctx, id, contracts.KindModel, target, contracts.ReasonBudgetExhausted)
	}
	if err != nil {
		return contracts.ModelCompleteResponse{}, err
	}

	var resp contracts.ModelResponse
	routeErr := fmt.Errorf("%w: no model router", errs.ErrUpstreamUnavailable)
	if s.router != nil {
		resp, routeErr = s.router.Complete(ctx, contracts.ModelRequest{
			AgentID:    id.AgentID,
			Role:       id.Role,
			WorkflowID: id.WorkflowID,
			UserID:     id.UserID,
			Tenant:     id.Tenant,
			Tier:       grant.Tier,
			MaxTokens:  allowance,
			Messages:   messages,
			Tools:      tools,

			EstimatedInputTokens: estimate,
		})
	}
	usage := contracts.Usage{}
	if routeErr == nil {
		usage = contracts.Usage{TokensIn: nonNegative(resp.Usage.TokensIn), TokensOut: nonNegative(resp.Usage.TokensOut),
			CostUSD: resp.Usage.CostUSD}
	}
	charged := usage.TokensIn + usage.TokensOut
	if routeErr == nil && charged == 0 {
		// A reply without usage is not free: charge what the call held, so a provider that reports no
		// usage cannot spend past the budget. The agent and the audit line still see the reported usage.
		charged = held
		log.Log.For(log.ContextGateway, idsOf(id)).Warnf("model reply reported no usage, charged the hold of %d tokens", held)
	}
	if err := s.budgets.settle(reservationID, charged); err != nil {
		return contracts.ModelCompleteResponse{}, err
	}
	if routeErr == nil {
		s.metrics.AddTokensUsed(id.AgentID, id.UserID, id.Tenant, usage.TokensIn+usage.TokensOut)
	}

	var scrubbed contracts.ModelCompleteResponse
	if routeErr == nil {
		message := resp.Message
		message.ToolCalls = nil
		out := contracts.ModelCompleteResponse{Message: message, Usage: usage}
		if err := s.scrubber.ScrubInto(out, id.UserID, &scrubbed); err != nil {
			routeErr = err
		}
		scrubbed.Message.ToolCalls = nil
		// The tool calls are a proposal: secrets are redacted, but an object naming another user is kept,
		// so CheckTool denies and audits it as cross_user when the agent submits it.
		if routeErr == nil {
			if err := s.scrubber.RedactInto(resp.ToolCalls, &scrubbed.ToolCalls); err != nil {
				routeErr = err
			}
		}
	}
	if err := s.allow(ctx, id, contracts.KindModel, target, usage); err != nil {
		return contracts.ModelCompleteResponse{}, err
	}
	if routeErr != nil {
		return contracts.ModelCompleteResponse{}, s.upstream(id, routeErr)
	}
	return scrubbed, nil
}

// estimateInputTokens is the input estimate of one model call: ceil(JSON bytes of the messages plus
// the JSON bytes of the tool specs, divided by 4).
func estimateInputTokens(messages []contracts.Message, tools []contracts.ToolSpec) (int, error) {
	rawMessages, err := json.Marshal(messages)
	if err != nil {
		return 0, fmt.Errorf("gateway: estimate encode: %w", err)
	}
	rawTools, err := json.Marshal(tools)
	if err != nil {
		return 0, fmt.Errorf("gateway: estimate encode: %w", err)
	}
	return (len(rawMessages) + len(rawTools) + 3) / 4, nil
}

// Spawn starts one sub-agent in the pinned order: the spawn key, expiry and the spawn check, the
// child grant and budget, the child's service account registration, the orchestrator, scrub, audit,
// signal. A replayed spawn (the same key, spawnKey) gets the child it got the first time: the same
// grant and agent ID, no new count against max_spawns, and the orchestrator sends the spawn Update with
// the same Update ID, which Temporal answers with the first Update's outcome. It still writes its own
// allow line. Only a spawn whose caller went away is replayed onto its child. A spawn that failed while
// its caller waited is not, so a replay of it makes a new child.
func (s *Service) Spawn(ctx context.Context, id contracts.AgentIdentity, req contracts.SpawnRequest) (contracts.SpawnResponse, error) {
	key, err := s.spawnKey(ctx, id, req.Role)
	if err != nil {
		return contracts.SpawnResponse{}, err
	}
	decision, err := s.policies.CheckSpawnKey(ctx, id, req.Role, key)
	if err != nil {
		return contracts.SpawnResponse{}, err
	}
	if !decision.Allow {
		return contracts.SpawnResponse{}, s.deny(ctx, id, contracts.KindSpawn, req.Role, decision.Reason)
	}
	// A fault in GrantForKey, openBudget or the registration, after an allowed CheckSpawnKey, answers 500
	// with no audit line and no decision metric, the same as a tool call fault. The one decided refusal
	// GrantForKey makes is max_spawns reached by spawns that passed CheckSpawnKey at the same moment: it takes
	// the count atomically, so a race loser is the audited spawn_limit deny, never a 500.
	child, err := s.policies.GrantForKey(ctx, id, req.Role, key)
	if errors.Is(err, errs.ErrSpawnLimit) {
		return contracts.SpawnResponse{}, s.deny(ctx, id, contracts.KindSpawn, req.Role, contracts.ReasonSpawnLimit)
	}
	if err != nil {
		return contracts.SpawnResponse{}, err
	}
	// admit opens the child's budget, then registers its service account agent-<child_id>, before the
	// workflow launches the child's pod, so its first call is identified.
	if err := s.admit(ctx, s.agentServiceAccount(child.AgentID), child); err != nil {
		return contracts.SpawnResponse{}, err
	}

	var resp contracts.SpawnResponse
	spawnErr := fmt.Errorf("%w: no orchestrator", errs.ErrUpstreamUnavailable)
	if s.orchestrator != nil {
		resp, spawnErr = s.orchestrator.Spawn(ctx, id, child, req.Context)
	}
	var scrubbed contracts.SpawnResponse
	if spawnErr == nil {
		if err := s.scrubber.ScrubInto(resp, id.UserID, &scrubbed); err != nil {
			spawnErr = err
		}
	}
	if err := s.allow(ctx, id, contracts.KindSpawn, req.Role, contracts.Usage{}); err != nil {
		return contracts.SpawnResponse{}, err
	}
	if spawnErr != nil {
		// A spawn whose caller is still here failed for good: the child failed, the spawn wait ran out
		// or Temporal refused the Update, which Temporal would answer the same way for the same Update
		// ID. Its key is forgotten, so a replay makes a new child. A caller that went away (a killed
		// parent pod) leaves its child running, so its key stays and the replay reattaches to it.
		if ctx.Err() == nil {
			s.policies.ForgetSpawnKey(key)
		}
		return contracts.SpawnResponse{}, s.upstream(id, spawnErr)
	}
	return scrubbed, nil
}

// spawnKey is the key of this spawn (SpawnKey), derived on the server only: the parent's step is its last
// completed step plus one (the runtime records a step after its tool calls), and the ordinal counts the
// parent's spawn calls since its last model call, allowed or denied. A replayed step makes the same
// calls in the same order, so a repeated spawn gets the same key and the same child.
func (s *Service) spawnKey(ctx context.Context, id contracts.AgentIdentity, role string) (string, error) {
	state, err := s.steps.State(ctx, id.AgentID)
	if err != nil {
		return "", err
	}
	s.spawnsMu.Lock()
	ordinal := s.spawnOrdinals[id.AgentID]
	s.spawnOrdinals[id.AgentID] = ordinal + 1
	s.spawnsMu.Unlock()
	return SpawnKey(id.AgentID, state.LastCompletedStep+1, ordinal, role), nil
}

func (s *Service) resetSpawnOrdinal(agentID string) {
	s.spawnsMu.Lock()
	defer s.spawnsMu.Unlock()
	delete(s.spawnOrdinals, agentID)
}

// SelfState returns the calling agent's recorded progress, scrubbed like every agent-visible body.
func (s *Service) SelfState(ctx context.Context, id contracts.AgentIdentity) (contracts.SelfStateResponse, error) {
	state, err := s.steps.State(ctx, id.AgentID)
	if err != nil {
		return contracts.SelfStateResponse{}, err
	}
	var scrubbed contracts.SelfStateResponse
	if err := s.scrubber.ScrubInto(state, id.UserID, &scrubbed); err != nil {
		return contracts.SelfStateResponse{}, err
	}
	return scrubbed, nil
}

// RecordStep records one completed step of the calling agent. A step below 1 wraps errs.ErrInvalidRequest.
func (s *Service) RecordStep(ctx context.Context, id contracts.AgentIdentity, req contracts.RecordStepRequest) error {
	return s.steps.Record(ctx, id.AgentID, req)
}

// admit opens an agent's budget from its grant and registers its service account. ApplySeed,
// AdmitRoot and Spawn use it.
func (s *Service) admit(ctx context.Context, serviceAccount string, grant contracts.Grant) error {
	if err := s.openBudget(ctx, grant); err != nil {
		return err
	}
	return s.registry.Register(ctx, serviceAccount, identityOf(grant))
}

// agentServiceAccount is the TokenReview username of agent-<agent_id> in the agent namespace.
func (s *Service) agentServiceAccount(agentID string) string {
	return ServiceAccountUsername(s.namespace, contracts.AgentServiceAccount(agentID))
}

// openBudget opens the agent's budget and its workflow's pool and sets durin_token_budget. The pool is
// sized by the policy (Policies.WorkflowTokenBudget), never by the grant that happens to open it first,
// so a seeded agent with a lowered budget does not shrink its workflow's pool. A second Open keeps the
// first budget, so the gauge shows the budget the account really holds.
func (s *Service) openBudget(ctx context.Context, grant contracts.Grant) error {
	if err := s.budgets.Open(ctx, grant.AgentID, grant.WorkflowID, grant.TokenBudget, s.policies.WorkflowTokenBudget()); err != nil {
		return err
	}
	_, budget, err := s.budgets.Remaining(ctx, grant.AgentID)
	if err != nil {
		return err
	}
	s.metrics.SetTokenBudget(grant.AgentID, grant.UserID, budget)
	return nil
}

// deny audits a refusal, signals it and returns its Denial.
func (s *Service) deny(ctx context.Context, id contracts.AgentIdentity, kind, target, reason string) error {
	sentinel, ok := sentinelOf(reason)
	if !ok {
		return fmt.Errorf("gateway: deny with unknown reason %q", reason)
	}
	auditID, err := s.record(ctx, id, kind, target, reason, contracts.Usage{})
	if err != nil {
		return err
	}
	return &Denial{Err: sentinel, Reason: reason, AuditID: auditID}
}

// allow audits an allowed decision and signals it.
func (s *Service) allow(ctx context.Context, id contracts.AgentIdentity, kind, target string, usage contracts.Usage) error {
	_, err := s.record(ctx, id, kind, target, contracts.ReasonGranted, usage)
	return err
}

// record writes the one audit line and the one durin_gateway_decisions_total increment of a decision
// and, for an authenticated agent, signals the step and its model cost (zero for a tool call, a spawn
// or a deny) to the workflow. The cost rides on the signal, not on the 13-field audit line. A line
// that got no audit ID is a fault and counts nothing. A failed write or signal is logged only. The log stream never repeats an
// audit ID that the raw line carries, so each ID appears once in the pod log.
func (s *Service) record(ctx context.Context, id contracts.AgentIdentity, kind, target, reason string,
	usage contracts.Usage) (string, error) {
	decision := contracts.DecisionDeny
	if reason == contracts.ReasonGranted {
		decision = contracts.DecisionAllow
	}
	line := contracts.AuditLine{
		TS:         s.now().UTC(),
		WorkflowID: id.WorkflowID,
		AgentID:    id.AgentID,
		Role:       id.Role,
		Tenant:     id.Tenant,
		User:       id.UserID,
		Kind:       kind,
		Target:     target,
		Decision:   decision,
		Reason:     reason,
		TokensIn:   usage.TokensIn,
		TokensOut:  usage.TokensOut,
	}
	entry := log.Log.For(log.ContextGateway, idsOf(id))
	auditID, err := s.auditor.Record(ctx, line)
	if auditID == "" {
		return "", fmt.Errorf("gateway: audit line not recorded: %w", err)
	}
	if err != nil {
		entry.Errorf("audit line %s not written: %s", auditID, s.scrubber.Redact(err.Error()))
	}
	line.AuditID = auditID
	s.metrics.IncGatewayDecision(id.Role, s.toolLabel(kind, target), decision)
	if decision == obs.DecisionDeny {
		s.metrics.IncGatewayDenial(id.Role, reason)
	}
	logTarget := s.scrubber.Redact(truncateTarget(target))
	entry.Infof("decision %s on %s %s: %s", decision, kind, logTarget, reason)
	if reason == contracts.ReasonUnauthenticated {
		return auditID, nil
	}
	if s.orchestrator == nil {
		entry.Debugf("step signal for %s %s dropped, no orchestrator", kind, logTarget)
		return auditID, nil
	}
	if err := s.orchestrator.SignalStep(ctx, id.WorkflowID, contracts.StepSignal{Line: line, CostUSD: usage.CostUSD}); err != nil {
		entry.Warnf("step signal for %s %s failed: %s", kind, logTarget, s.scrubber.Redact(err.Error()))
	}
	return auditID, nil
}

// upstream logs a failed run after its allow line, with every secret redacted, and returns the error
// for a 503 or 500 answer.
func (s *Service) upstream(id contracts.AgentIdentity, err error) error {
	log.Log.For(log.ContextGateway, idsOf(id)).Warnf("allowed call failed: %s", s.scrubber.Redact(err.Error()))
	return err
}

// toolLabel is the bounded tool label: the tool name when the policy lists it, else unknown,
// and model or spawn for the other kinds.
func (s *Service) toolLabel(kind, target string) string {
	switch kind {
	case contracts.KindModel:
		return toolLabelModel
	case contracts.KindSpawn:
		return toolLabelSpawn
	}
	if s.policies.KnownTool(target) {
		return target
	}
	return contracts.Unknown
}

func idsOf(id contracts.AgentIdentity) log.IDs {
	return log.IDs{WorkflowID: id.WorkflowID, AgentID: id.AgentID, User: id.UserID, Tenant: id.Tenant}
}

// sentinelOf returns the gateway sentinel of a deny reason from the errs table.
func sentinelOf(reason string) (error, bool) {
	if reason == "" || reason == contracts.ReasonGranted {
		return nil, false
	}
	for _, mapping := range errs.Table {
		if mapping.Reason == reason {
			return mapping.Err, true
		}
	}
	return nil, false
}
