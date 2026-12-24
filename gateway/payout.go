package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// HeaderIdempotencyKey carries the payout's idempotency key to the mock provider.
const HeaderIdempotencyKey = "Idempotency-Key"

// PayoutInactiveMethod is the tool error of a payout to an inactive payment method.
const PayoutInactiveMethod = "payment_method_inactive"

// PayoutNotOwnedMethod is the tool error of a payout to a payment method that the payout's user does not
// own. The provider answers 422 with exactly this error message.
const PayoutNotOwnedMethod = "payment_method_not_owned"

// payoutResponseLimit bounds how much of a provider response the client reads.
const payoutResponseLimit = 1 << 20

// payoutRequest is the provider's PayoutRequest body. Only these fields leave the gateway, never the
// agent's raw arguments.
type payoutRequest struct {
	UserID          string `json:"user_id"`
	OrderID         string `json:"order_id"`
	PaymentMethodID string `json:"payment_method_id"`
}

// payoutErrorEnvelope is the provider's error envelope. Only error.message is read, and only to compare
// it with a fixed code.
type payoutErrorEnvelope struct {
	Success bool `json:"success"`
	Error   struct {
		Message string `json:"message"`
	} `json:"error"`
}

// payoutEnvelope is the provider's 200 envelope.
type payoutEnvelope struct {
	Success bool                   `json:"success"`
	Data    map[string]interface{} `json:"data"`
}

// PayoutClient is the gateway-side payout call to the mock provider. It is not an executor tool.
type PayoutClient struct {
	baseURL string
	client  *http.Client
}

// NewPayoutClient builds the client for GATEWAY_MOCKPROVIDER_URL with GATEWAY_UPSTREAM_TIMEOUT_MS. It
// follows no redirect, so the injected key never reaches another host.
func NewPayoutClient(baseURL string, timeout time.Duration) *PayoutClient {
	return &PayoutClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: timeout, CheckRedirect: refuseRedirect},
	}
}

// Pay makes one payout for an allowed, scoped and injected request. The Idempotency-Key is the verified
// workflow ID, never the agent's idempotency_key. The provider's answer maps to a tool result:
// 200 is ok with the provider's data fields, 409 is ok and duplicate, 422 is a failed result:
// payment_method_not_owned when the provider names that fixed code, else payment_method_inactive.
// An unreachable provider or any other status wraps errs.ErrUpstreamUnavailable. No provider
// error text reaches the result.
func (c *PayoutClient) Pay(ctx context.Context, req contracts.ExecRequest) (contracts.ToolResult, error) {
	key, ok := req.Credentials[HeaderAPIKey]
	if !ok || key == "" {
		return contracts.ToolResult{}, fmt.Errorf("gateway: payout for %s has no injected key", req.AgentID)
	}
	body, err := json.Marshal(payoutRequest{
		UserID:          stringArg(req.Args, ArgUserID),
		OrderID:         stringArg(req.Args, ArgOrderID),
		PaymentMethodID: stringArg(req.Args, "payment_method_id"),
	})
	if err != nil {
		return contracts.ToolResult{}, fmt.Errorf("gateway: encode payout: %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/payouts", bytes.NewReader(body))
	if err != nil {
		return contracts.ToolResult{}, fmt.Errorf("gateway: build payout request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(HeaderAPIKey, key)
	httpReq.Header.Set(HeaderIdempotencyKey, req.WorkflowID)

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return contracts.ToolResult{}, fmt.Errorf("%w: payout provider unreachable", errs.ErrUpstreamUnavailable)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, payoutResponseLimit))
	if err != nil {
		return contracts.ToolResult{}, fmt.Errorf("%w: payout response unreadable", errs.ErrUpstreamUnavailable)
	}

	switch resp.StatusCode {
	case http.StatusOK:
		var envelope payoutEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.Success {
			return contracts.ToolResult{}, fmt.Errorf("%w: payout response is not a success envelope",
				errs.ErrUpstreamUnavailable)
		}
		fields := envelope.Data
		if fields == nil {
			fields = map[string]interface{}{}
		}
		return contracts.ToolResult{OK: true, Fields: fields}, nil
	case http.StatusConflict:
		return contracts.ToolResult{OK: true, Fields: map[string]interface{}{"duplicate": true}}, nil
	case http.StatusUnprocessableEntity:
		return contracts.ToolResult{OK: false, Error: unprocessableCode(raw), Fields: map[string]interface{}{}}, nil
	default:
		return contracts.ToolResult{}, fmt.Errorf("%w: payout provider answered %d", errs.ErrUpstreamUnavailable,
			resp.StatusCode)
	}
}

// unprocessableCode maps a 422 body to its fixed tool error. Only an exact match of the fixed code
// counts. Any other message, or a body that does not decode, is payment_method_inactive, so no provider
// text reaches the result.
func unprocessableCode(raw []byte) string {
	var envelope payoutErrorEnvelope
	if err := json.Unmarshal(raw, &envelope); err == nil && envelope.Error.Message == PayoutNotOwnedMethod {
		return PayoutNotOwnedMethod
	}
	return PayoutInactiveMethod
}

// stringArg returns a string argument, empty when it is absent or not a string.
func stringArg(args map[string]interface{}, key string) string {
	value, _ := args[key].(string)
	return value
}
