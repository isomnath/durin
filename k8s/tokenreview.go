package k8s

import (
	"context"
	"fmt"
)

// tokenReviewPath is the TokenReview create endpoint.
const tokenReviewPath = "/apis/authentication.k8s.io/v1/tokenreviews"

type tokenReviewRequest struct {
	APIVersion string          `json:"apiVersion"`
	Kind       string          `json:"kind"`
	Spec       tokenReviewSpec `json:"spec"`
}

type tokenReviewResponse struct {
	Status tokenReviewStatus `json:"status"`
}

type tokenReviewSpec struct {
	Token     string   `json:"token"`
	Audiences []string `json:"audiences"`
}

type tokenReviewStatus struct {
	Authenticated bool            `json:"authenticated"`
	User          tokenReviewUser `json:"user"`
	Audiences     []string        `json:"audiences"`
	Error         string          `json:"error"`
}

type tokenReviewUser struct {
	Username string `json:"username"`
}

// TokenReviewer asks the TokenReview API who an agent token belongs to. It implements
// gateway.TokenReviewer.
type TokenReviewer struct {
	client   *Client
	audience string
}

// NewTokenReviewer builds the reviewer. audience is GATEWAY_TOKEN_AUDIENCE (durin-gateway).
func NewTokenReviewer(client *Client, audience string) *TokenReviewer {
	return &TokenReviewer{client: client, audience: audience}
}

// Client is the Kubernetes API client the reviewer calls.
func (r *TokenReviewer) Client() *Client {
	return r.client
}

// Review sends the token with spec.audiences set to the gateway audience. It returns the username
// (system:serviceaccount:<ns>:<name>) only when the API says the token is authenticated and lists the
// audience in status.audiences. Every other answer, and an unreachable API, is an error: the caller
// fails closed. The token never appears in an error.
func (r *TokenReviewer) Review(ctx context.Context, token string) (string, error) {
	if token == "" {
		return "", fmt.Errorf("k8s: empty token")
	}
	request := tokenReviewRequest{
		APIVersion: "authentication.k8s.io/v1",
		Kind:       "TokenReview",
		Spec:       tokenReviewSpec{Token: token, Audiences: []string{r.audience}},
	}
	var answer tokenReviewResponse
	if err := r.client.postJSON(ctx, tokenReviewPath, request, &answer); err != nil {
		return "", err
	}
	if !answer.Status.Authenticated {
		return "", fmt.Errorf("k8s: token not authenticated")
	}
	if !hasAudience(answer.Status.Audiences, r.audience) {
		return "", fmt.Errorf("k8s: token audience is not %s", r.audience)
	}
	if answer.Status.User.Username == "" {
		return "", fmt.Errorf("k8s: token review returned no username")
	}
	return answer.Status.User.Username, nil
}

func hasAudience(audiences []string, audience string) bool {
	for _, value := range audiences {
		if value == audience {
			return true
		}
	}
	return false
}
