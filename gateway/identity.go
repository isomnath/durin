package gateway

import (
	"context"
	"fmt"
	"strings"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// HeaderXFCC is the header durin's Istio sidecar sets with the caller's mTLS identity.
const HeaderXFCC = "X-Forwarded-Client-Cert"

// ServiceAccountPrefix starts every Kubernetes service account username.
const ServiceAccountPrefix = "system:serviceaccount:"

// spiffePrefix is the start of an Istio workload URI in the cluster trust domain.
const spiffePrefix = "spiffe://cluster.local/ns/"

// Verifier is the TokenVerifier. TokenReview names the token's service account, which
// must be in the agent namespace, must match the Istio peer when one is given, and must be registered.
// Every failure wraps errs.ErrUnauthenticated, so the caller fails closed.
type Verifier struct {
	reviewer  TokenReviewer
	registry  AgentRegistry
	namespace string
}

var _ TokenVerifier = (*Verifier)(nil)

// NewVerifier builds the verifier. namespace is GATEWAY_AGENT_NAMESPACE.
func NewVerifier(reviewer TokenReviewer, registry AgentRegistry, namespace string) *Verifier {
	return &Verifier{reviewer: reviewer, registry: registry, namespace: namespace}
}

// Verify returns the registered identity of the token's service account. peerServiceAccount is the
// username form (system:serviceaccount:<ns>:<sa>) of the XFCC peer, or empty when the header is absent.
func (v *Verifier) Verify(ctx context.Context, token, peerServiceAccount string) (contracts.AgentIdentity, error) {
	username, err := v.reviewer.Review(ctx, token)
	if err != nil {
		return contracts.AgentIdentity{}, fmt.Errorf("%w: token review failed: %v", errs.ErrUnauthenticated, err)
	}
	name, ok := strings.CutPrefix(username, ServiceAccountPrefix+v.namespace+":")
	if !ok || name == "" || strings.Contains(name, ":") {
		return contracts.AgentIdentity{}, fmt.Errorf("%w: %s is not a service account in %s",
			errs.ErrUnauthenticated, username, v.namespace)
	}
	if peerServiceAccount != "" && peerServiceAccount != username {
		return contracts.AgentIdentity{}, fmt.Errorf("%w: token of %s sent by peer %s",
			errs.ErrUnauthenticated, username, peerServiceAccount)
	}
	id, err := v.registry.Lookup(ctx, username)
	if err != nil {
		return contracts.AgentIdentity{}, fmt.Errorf("%w: %v", errs.ErrUnauthenticated, err)
	}
	return id, nil
}

// ServiceAccountUsername returns the TokenReview username of a service account.
func ServiceAccountUsername(namespace, name string) string {
	return ServiceAccountPrefix + namespace + ":" + name
}

// PeerServiceAccount reads the caller's service account from an X-Forwarded-Client-Cert value and
// returns its username form. It reads the last element, the one durin's own sidecar added, because the
// caller's sidecar strips anything the caller sent. A value with an unbalanced double quote, an element
// without exactly one URI, or a URI that is not a cluster workload identity, is an error. The quote
// check stops a forged element whose open quote would swallow the element durin's sidecar added.
func PeerServiceAccount(xfcc string) (string, error) {
	elements, err := splitQuoted(xfcc, ',')
	if err != nil {
		return "", err
	}
	last := strings.TrimSpace(elements[len(elements)-1])
	if last == "" {
		return "", fmt.Errorf("gateway: empty XFCC element")
	}
	fields, err := splitQuoted(last, ';')
	if err != nil {
		return "", err
	}
	uri := ""
	for _, field := range fields {
		key, value, found := strings.Cut(strings.TrimSpace(field), "=")
		if !found || !strings.EqualFold(key, "URI") {
			continue
		}
		if uri != "" {
			return "", fmt.Errorf("gateway: XFCC element has more than one URI")
		}
		uri = strings.Trim(value, `"`)
	}
	rest, ok := strings.CutPrefix(uri, spiffePrefix)
	if !ok {
		return "", fmt.Errorf("gateway: XFCC URI is not a cluster workload identity")
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] != "sa" || parts[2] == "" {
		return "", fmt.Errorf("gateway: XFCC URI is not ns/<ns>/sa/<sa>")
	}
	return ServiceAccountUsername(parts[0], parts[2]), nil
}

// splitQuoted splits text on sep outside double quotes. It returns at least one element, or an error
// when a double quote is left open.
func splitQuoted(text string, sep rune) ([]string, error) {
	var parts []string
	var current strings.Builder
	quoted, escaped := false, false
	for _, r := range text {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quoted:
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == sep && !quoted:
			parts = append(parts, current.String())
			current.Reset()
			continue
		}
		current.WriteRune(r)
	}
	if quoted {
		return nil, fmt.Errorf("gateway: XFCC value has an unbalanced quote")
	}
	return append(parts, current.String()), nil
}
