package modelrouter

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// ModelProvider serves one model turn. Name is the provider name the router reports and logs.
type ModelProvider interface {
	Name() string
	Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error)
}

// SecretStore reads one secret by key. A provider uses it to read its own API key inside Durin.
type SecretStore interface {
	Get(key string) (string, error)
}
