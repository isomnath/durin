// Package controllers holds execd's one HTTP controller, POST /v1/run (api/execd-api.yaml).
package controllers

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// runService is what the run controller needs from the run path: run one request for one agent with
// the optional X-API-Key header value.
type runService interface {
	Run(ctx context.Context, request contracts.ExecRequest, apiKey string) (contracts.ExecResult, error)
}
