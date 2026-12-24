// Package modelrouter routes one model turn by tier to a primary provider and, past the primary's token
// limit or on its failure, to a secondary provider. Only the gateway calls it.
package modelrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// Provider names, pinned.
const (
	ProviderFake          = "fake"
	ProviderFakeSecondary = "fake-secondary"
	ProviderAnthropic     = "anthropic"
	ProviderLMStudio      = "lmstudio"
)

// responseLimit bounds how much of a provider response is read.
const responseLimit = 4 << 20

// Router modes (MODELROUTER_MODE), pinned.
const (
	// ModeDefault routes between MODELROUTER_PRIMARY and MODELROUTER_SECONDARY.
	ModeDefault = "default"
	// ModeFake plays the scripted fake provider, for the scripted scenarios. Local and test only.
	ModeFake = "fake"
)

// Modes lists every router mode.
var Modes = []string{ModeDefault, ModeFake}

// ProviderNames lists every provider name.
var ProviderNames = []string{ProviderFake, ProviderFakeSecondary, ProviderAnthropic, ProviderLMStudio}

// LiveProviderNames lists the names MODELROUTER_PRIMARY and MODELROUTER_SECONDARY may hold. The fake
// providers are never among them: only ModeFake brings them in.
var LiveProviderNames = []string{ProviderLMStudio, ProviderAnthropic}

// TestOnlyEnvironment reports whether the APP_ENVIRONMENT allows the test-only paths, such as ModeFake.
func TestOnlyEnvironment(environment string) bool {
	return testOnlyEnvironment(environment)
}

// testOnlyEnvironments is the exact APP_ENVIRONMENT allow-list for the test-only paths, which are
// ModeFake and MODELROUTER_FAKE_FAULTS.
var testOnlyEnvironments = []string{"local", "test"}

func testOnlyEnvironment(environment string) bool {
	for _, allowed := range testOnlyEnvironments {
		if environment == allowed {
			return true
		}
	}
	return false
}

// tierModel maps a request tier to one of two models. A tier outside contracts.Tiers is a plain error.
func tierModel(provider, tier, large, small string) (string, error) {
	switch tier {
	case contracts.TierLarge:
		return large, nil
	case contracts.TierSmall:
		return small, nil
	default:
		return "", fmt.Errorf("modelrouter: %s: unknown tier %q", provider, tier)
	}
}

// statusError classifies a non-2xx HTTP status. The text names the provider and the status only.
// 429 is a rate limit. 401, 403, 408, every 5xx (529 included) and any other non-2xx status are an
// outage, so the router falls back. Every other 4xx is a request the provider refused, ErrProviderRejected,
// which the router returns without a failover, because the next provider would refuse it too.
func statusError(provider string, status int) error {
	switch {
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %s answered HTTP %d", errs.ErrRateLimited, provider, status)
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusRequestTimeout:
		return fmt.Errorf("%w: %s answered HTTP %d", errs.ErrProviderUnavailable, provider, status)
	case status >= 400 && status <= 499:
		return fmt.Errorf("%w: %s answered HTTP %d", errs.ErrProviderRejected, provider, status)
	default:
		return fmt.Errorf("%w: %s answered HTTP %d", errs.ErrProviderUnavailable, provider, status)
	}
}

// unavailable wraps ErrProviderUnavailable with a fixed reason. It never takes an underlying error,
// because a transport or decode error can quote a URL, a header or a body.
func unavailable(provider, reason string) error {
	return fmt.Errorf("%w: %s %s", errs.ErrProviderUnavailable, provider, reason)
}

// newHTTPClient returns a client that never follows a redirect, so a header such as x-api-key is never
// sent to another host.
func newHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// postJSON sends body to url with headers and decodes a 2xx answer into out. Every failure wraps
// ErrRateLimited, ErrProviderUnavailable or ErrProviderRejected and names the provider and the status only.
func postJSON(ctx context.Context, client *http.Client, provider, url string, headers map[string]string,
	body, out interface{}) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return unavailable(provider, "request did not encode")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return unavailable(provider, "request could not be built")
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return unavailable(provider, "timed out")
		}
		return unavailable(provider, "was unreachable")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, responseLimit))
		return statusError(provider, resp.StatusCode)
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit))
	if err != nil {
		return unavailable(provider, "response could not be read")
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return unavailable(provider, "response did not decode")
	}
	return nil
}
