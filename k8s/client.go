// Package k8s holds Durin's plain net/http clients for the Kubernetes API (no client-go). It
// holds the client and the TokenReview call the gateway uses, and the pod and service account
// calls orchestration uses.
package k8s

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// Paths of the pod's own service account token and the cluster CA, mounted by Kubernetes.
const (
	ServiceAccountTokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	ServiceAccountCAPath    = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
)

// responseLimit bounds how much of an API server response the client reads.
const responseLimit = 1 << 20

// Client calls the Kubernetes API server with the pod's service account token over TLS verified
// against the cluster CA. The token file is read on every call, because the kubelet rotates it. The CA
// is loaded on first use, so a process without the mounts (a local run, a unit suite) still starts and
// every call fails closed.
type Client struct {
	baseURL   string
	tokenPath string
	caPath    string
	timeout   time.Duration

	mu         sync.Mutex
	httpClient *http.Client
}

// NewClient builds a client for baseURL (GATEWAY_KUBERNETES_URL). It reads no file yet. A baseURL that
// is not an https URL with a host is an error, so the service account token never goes out in clear
// text.
func NewClient(baseURL, tokenPath, caPath string, timeout time.Duration) (*Client, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, fmt.Errorf("k8s: GATEWAY_KUBERNETES_URL %q is not an https URL with a host", baseURL)
	}
	return &Client{
		baseURL:   strings.TrimRight(baseURL, "/"),
		tokenPath: tokenPath,
		caPath:    caPath,
		timeout:   timeout,
	}, nil
}

// Timeout is the per-request timeout of the client's HTTP calls.
func (c *Client) Timeout() time.Duration {
	return c.timeout
}

// postJSON sends body as JSON to path and decodes a 2xx answer into out. Any other status, an
// unreadable answer or a transport failure is an error. No token or body is put into an error.
func (c *Client) postJSON(ctx context.Context, path string, body, out interface{}) error {
	status, answer, err := c.do(ctx, http.MethodPost, path, body)
	if err != nil {
		return err
	}
	if status < 200 || status > 299 {
		return fmt.Errorf("k8s: API server answered %d for %s", status, path)
	}
	if err := json.Unmarshal(answer, out); err != nil {
		return fmt.Errorf("k8s: decode answer for %s", path)
	}
	return nil
}

// do sends one request (body as JSON when not nil) and returns the status and the answer. The caller
// judges the status. Only a transport failure or an unreadable answer is an error. No token, no request
// body and no answer goes into an error.
func (c *Client) do(ctx context.Context, method, path string, body interface{}) (int, []byte, error) {
	httpClient, err := c.client()
	if err != nil {
		return 0, nil, err
	}
	token, err := c.serviceAccountToken()
	if err != nil {
		return 0, nil, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("k8s: encode request for %s: %w", path, err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return 0, nil, fmt.Errorf("k8s: build request for %s: %w", path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("k8s: API server unreachable for %s", path)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit))
	if err != nil {
		return 0, nil, fmt.Errorf("k8s: read answer for %s", path)
	}
	return resp.StatusCode, answer, nil
}

// client returns the TLS client, loading the CA on first use. A failed load is not cached, so a CA
// mounted later is picked up.
func (c *Client) client() (*http.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.httpClient != nil {
		return c.httpClient, nil
	}
	pem, err := os.ReadFile(c.caPath)
	if err != nil {
		return nil, fmt.Errorf("k8s: read cluster CA %s: %w", c.caPath, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("k8s: cluster CA %s holds no certificate", c.caPath)
	}
	c.httpClient = &http.Client{
		Timeout: c.timeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		},
	}
	return c.httpClient, nil
}

func (c *Client) serviceAccountToken() (string, error) {
	raw, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return "", fmt.Errorf("k8s: read service account token %s: %w", c.tokenPath, err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("k8s: service account token %s is empty", c.tokenPath)
	}
	return token, nil
}
