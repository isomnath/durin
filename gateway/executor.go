package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// Executor names of the policy catalog (policy/policy.yaml tools.<tool>.executor).
const (
	ExecutorScripts = "exec-scripts"
	ExecutorCLI     = "exec-cli"
	ExecutorEgress  = "exec-egress"
	ExecutorGateway = "gateway"
)

// execRunPath is the execd run route (api/execd-api.yaml).
const execRunPath = "/v1/run"

// execResponseLimit bounds how much of an execd answer the client reads. execd caps stdout and stderr
// at EXECUTOR_OUTPUT_LIMIT_BYTES (64 KiB) each, and JSON escaping can grow a byte to six, so 4 MiB
// leaves room for an output_limit result. A longer body is an upstream fault, never a truncated result.
const execResponseLimit = 4 << 20

// execEnvelope is the execd 200 envelope. data is the ExecResult.
type execEnvelope struct {
	Success bool                  `json:"success"`
	Data    *contracts.ExecResult `json:"data"`
}

// ExecutorClient is the gateway's Executor: it posts one allowed, scoped and injected ExecRequest to the
// executor that the policy names for the tool. Credentials travel as request headers only, never
// in the body. It follows no redirect, so a header never reaches another host.
type ExecutorClient struct {
	urls          map[string]string
	toolExecutors map[string]string
	client        *http.Client
}

var _ Executor = (*ExecutorClient)(nil)

// NewExecutorClient builds the client. urls maps each executor name to its base URL
// (GATEWAY_EXEC_*_URL), toolExecutors maps each tool to its executor (Policies.ToolExecutors). Every
// executor that toolExecutors names, other than gateway, needs an http or https URL with a host, else
// the error names the executor, so a bad config fails boot.
func NewExecutorClient(urls map[string]string, toolExecutors map[string]string, timeout time.Duration) (*ExecutorClient, error) {
	if timeout <= 0 {
		return nil, fmt.Errorf("gateway: executor timeout must be positive")
	}
	tools := make([]string, 0, len(toolExecutors))
	for tool := range toolExecutors {
		tools = append(tools, tool)
	}
	sort.Strings(tools)
	bases := map[string]string{}
	routes := map[string]string{}
	for _, tool := range tools {
		executor := toolExecutors[tool]
		routes[tool] = executor
		if executor == ExecutorGateway {
			continue
		}
		base := strings.TrimRight(strings.TrimSpace(urls[executor]), "/")
		parsed, err := url.Parse(base)
		if base == "" || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("gateway: executor %s for tool %s has no http URL", executor, tool)
		}
		bases[executor] = base
	}
	return &ExecutorClient{
		urls:          bases,
		toolExecutors: routes,
		client:        &http.Client{Timeout: timeout, CheckRedirect: refuseRedirect},
	}, nil
}

// refuseRedirect is the CheckRedirect of every gateway client that carries a credential header. Go keeps
// custom headers such as X-API-Key on a redirect, so following one could send the key to another host.
// The 3xx answer comes back as it is and maps like any other non-success status.
func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// Run posts the ExecRequest JSON to <url>/v1/run of the tool's executor. A 200 success envelope gives
// its data as the result, refusals and failed runs included. Any other status, a redirect, a
// body that does not decode or is over the limit, a transport error or the timeout wraps
// errs.ErrUpstreamUnavailable. A tool the policy does not route, or routes to gateway, is a plain
// error (a fault). No error text holds a header value, the request body or the response body.
func (c *ExecutorClient) Run(ctx context.Context, req contracts.ExecRequest) (contracts.ExecResult, error) {
	executor, ok := c.toolExecutors[req.Tool]
	if !ok {
		return contracts.ExecResult{}, fmt.Errorf("gateway: tool %s has no executor in the policy", req.Tool)
	}
	if executor == ExecutorGateway {
		return contracts.ExecResult{}, fmt.Errorf("gateway: tool %s runs in the gateway, not in an executor", req.Tool)
	}
	base, ok := c.urls[executor]
	if !ok {
		return contracts.ExecResult{}, fmt.Errorf("gateway: executor %s has no URL", executor)
	}
	if req.Args == nil {
		req.Args = map[string]interface{}{}
	}
	body, err := json.Marshal(req)
	if err != nil {
		return contracts.ExecResult{}, fmt.Errorf("gateway: encode run for tool %s", req.Tool)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+execRunPath, bytes.NewReader(body))
	if err != nil {
		return contracts.ExecResult{}, fmt.Errorf("gateway: build run request for executor %s", executor)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for header, value := range req.Credentials {
		httpReq.Header.Set(header, value)
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return contracts.ExecResult{}, fmt.Errorf("%w: executor %s unreachable", errs.ErrUpstreamUnavailable, executor)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return contracts.ExecResult{}, fmt.Errorf("%w: executor %s answered %d", errs.ErrUpstreamUnavailable, executor,
			resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, execResponseLimit+1))
	if err != nil {
		return contracts.ExecResult{}, fmt.Errorf("%w: executor %s answer unreadable", errs.ErrUpstreamUnavailable, executor)
	}
	if len(raw) > execResponseLimit {
		return contracts.ExecResult{}, fmt.Errorf("%w: executor %s answer over the limit", errs.ErrUpstreamUnavailable,
			executor)
	}
	var envelope execEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.Success || envelope.Data == nil {
		return contracts.ExecResult{}, fmt.Errorf("%w: executor %s answer is not a success envelope",
			errs.ErrUpstreamUnavailable, executor)
	}
	return *envelope.Data, nil
}
