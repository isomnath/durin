package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// Gateway paths the runtime calls. Nothing else is ever called.
const (
	pathSelfState     = "/v1/agents/self/state"
	pathSelfSteps     = "/v1/agents/self/steps"
	pathModelComplete = "/v1/model/complete"
	pathSpawn         = "/v1/agents/spawn"
	pathToolPrefix    = "/v1/tools/"
	pathToolSuffix    = "/call"
)

const (
	// transportRetries is how often a retryable transport error (no HTTP status) is retried, so the
	// first call survives the sidecar start. A GET retries any transport error. Any other method
	// retries only a dial error, where the request never reached the gateway, so a POST that may have
	// been served (a spawn that minted a child, a payout) is never sent twice. An HTTP status is never
	// retried.
	transportRetries = 5
	// defaultRetryInterval is the wait between two transport attempts.
	defaultRetryInterval = time.Second
	// callTimeout bounds every call but spawn. It is well above the fake turn delay.
	callTimeout = 120 * time.Second
	// answerLimit bounds how much of a gateway answer the client reads.
	answerLimit = 4 << 20
)

// DenyError is an audited gateway refusal (a 403 or 429 deny envelope). It wraps the errs sentinel of
// its reason, so errors.Is(err, errs.ErrBudgetExhausted) works.
type DenyError struct {
	Reason string
	Err    error
}

func (e *DenyError) Error() string {
	return "gateway denied the call: " + e.Reason
}

func (e *DenyError) Unwrap() error {
	return e.Err
}

// GatewayClient calls the gateway with the agent's projected token. The token file is read on every
// call, because the kubelet rotates it. No token and no body goes into an error.
type GatewayClient struct {
	baseURL       string
	tokenFile     string
	client        *http.Client
	spawnClient   *http.Client
	retryInterval time.Duration
}

// NewGatewayClient builds the client for AGENT_GATEWAY_URL and AGENT_TOKEN_FILE.
func NewGatewayClient(baseURL, tokenFile string) *GatewayClient {
	return newGatewayClient(baseURL, tokenFile, defaultRetryInterval)
}

func newGatewayClient(baseURL, tokenFile string, retryInterval time.Duration) *GatewayClient {
	return &GatewayClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		tokenFile: tokenFile,
		client:    &http.Client{Timeout: callTimeout},
		// A spawn blocks for the child's whole run and is bounded by the child's RunAgent, not here.
		spawnClient:   &http.Client{},
		retryInterval: retryInterval,
	}
}

// SelfState reads the agent's recorded steps.
func (c *GatewayClient) SelfState(ctx context.Context) (contracts.SelfStateResponse, error) {
	state := contracts.SelfStateResponse{}
	err := c.do(ctx, c.client, http.MethodGet, pathSelfState, nil, &state)
	return state, err
}

// CompleteModel runs one model turn.
func (c *GatewayClient) CompleteModel(ctx context.Context, req contracts.ModelCompleteRequest) (contracts.ModelCompleteResponse, error) {
	resp := contracts.ModelCompleteResponse{}
	err := c.do(ctx, c.client, http.MethodPost, pathModelComplete, req, &resp)
	return resp, err
}

// CallTool runs one tool call. The caller checks the tool name before.
func (c *GatewayClient) CallTool(ctx context.Context, tool string, req contracts.ToolCallRequest) (contracts.ToolResult, error) {
	resp := contracts.ToolCallResponse{}
	err := c.do(ctx, c.client, http.MethodPost, pathToolPrefix+tool+pathToolSuffix, req, &resp)
	return resp.Result, err
}

// Spawn asks the gateway for a child agent and waits for its result, with no client timeout.
func (c *GatewayClient) Spawn(ctx context.Context, req contracts.SpawnRequest) (contracts.SpawnResponse, error) {
	resp := contracts.SpawnResponse{}
	err := c.do(ctx, c.spawnClient, http.MethodPost, pathSpawn, req, &resp)
	return resp, err
}

// RecordStep records one completed step.
func (c *GatewayClient) RecordStep(ctx context.Context, req contracts.RecordStepRequest) error {
	return c.do(ctx, c.client, http.MethodPost, pathSelfSteps, req, nil)
}

func (c *GatewayClient) do(ctx context.Context, client *http.Client, method, path string, body, out interface{}) error {
	var raw []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("agent: encode request for %s: %w", path, err)
		}
		raw = encoded
	}
	for attempt := 0; ; attempt++ {
		token, err := c.token()
		if err != nil {
			return err
		}
		var reader io.Reader
		if raw != nil {
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
		if err != nil {
			return fmt.Errorf("agent: build request for %s", path)
		}
		req.Header.Set("Accept", "application/json")
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+token)

		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() == nil && attempt < transportRetries && retryable(method, err) && wait(ctx, c.retryInterval) {
				continue
			}
			return fmt.Errorf("%w: gateway unreachable for %s", errs.ErrUpstreamUnavailable, path)
		}
		answer, readErr := io.ReadAll(io.LimitReader(resp.Body, answerLimit))
		_ = resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("%w: read answer for %s", errs.ErrUpstreamUnavailable, path)
		}
		return decodeAnswer(path, resp.StatusCode, answer, out)
	}
}

// retryable reports whether a transport error may be retried. A GET is idempotent, so any transport
// error is. Any other method is retried only when the request never reached the gateway: a dial error
// (connect refused, dial timeout) or a DNS failure. A reset, an EOF or a timeout after the connection
// was made is not retried, because the gateway may already have acted on the request.
func retryable(method string, err error) bool {
	if method == http.MethodGet {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// wait sleeps for d and reports false when ctx ends first.
func wait(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *GatewayClient) token() (string, error) {
	raw, err := os.ReadFile(c.tokenFile)
	if err != nil {
		return "", fmt.Errorf("%w: token file unreadable", errs.ErrUnauthenticated)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("%w: token file empty", errs.ErrUnauthenticated)
	}
	return token, nil
}

// envelope is the success envelope with its data kept raw for the typed decode.
type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
}

func decodeAnswer(path string, status int, answer []byte, out interface{}) error {
	switch {
	case status == http.StatusOK:
		if out == nil {
			return nil
		}
		env := envelope{}
		if err := json.Unmarshal(answer, &env); err != nil || !env.Success {
			return fmt.Errorf("%w: undecodable answer for %s", errs.ErrUpstreamUnavailable, path)
		}
		if len(env.Data) == 0 {
			return nil
		}
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("%w: undecodable data for %s", errs.ErrUpstreamUnavailable, path)
		}
		return nil
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%w: gateway answered 401 for %s", errs.ErrUnauthenticated, path)
	case status == http.StatusBadRequest:
		return fmt.Errorf("%w: gateway answered 400 for %s", errs.ErrInvalidRequest, path)
	case status == http.StatusForbidden || status == http.StatusTooManyRequests:
		if deny := decodeDeny(answer); deny != nil {
			return deny
		}
		return fmt.Errorf("agent: gateway answered %d without a deny reason for %s", status, path)
	case status >= http.StatusInternalServerError:
		return fmt.Errorf("%w: gateway answered %d for %s", errs.ErrUpstreamUnavailable, status, path)
	default:
		return fmt.Errorf("agent: gateway answered %d for %s", status, path)
	}
}

// decodeDeny returns the DenyError of a deny envelope whose reason is in the closed deny enum, else nil.
func decodeDeny(answer []byte) *DenyError {
	deny := contracts.DenyResponse{}
	if err := json.Unmarshal(answer, &deny); err != nil {
		return nil
	}
	for _, mapping := range errs.Table {
		if mapping.Reason != "" && mapping.Reason == deny.Reason && deny.Reason != contracts.ReasonGranted {
			return &DenyError{Reason: deny.Reason, Err: mapping.Err}
		}
	}
	return nil
}

// asDeny returns the DenyError in err, if any.
func asDeny(err error) (*DenyError, bool) {
	var deny *DenyError
	if errors.As(err, &deny) {
		return deny, true
	}
	return nil, false
}
