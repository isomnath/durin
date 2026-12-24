package controllers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
)

// MaxRequestBytes caps the POST /v1/run body (api/execd-api.yaml).
const MaxRequestBytes = 1 << 20

// RunController serves POST /v1/run.
type RunController struct {
	service runService
}

// NewRunController builds the run controller.
func NewRunController(service runService) *RunController {
	return &RunController{service: service}
}

// wireRequest is the ExecRequest as it is on the wire. args stays raw, so null and a non-object can
// be told apart from an absent args.
type wireRequest struct {
	AgentID        string          `json:"agent_id"`
	WorkflowID     string          `json:"workflow_id"`
	Tool           string          `json:"tool"`
	Args           json.RawMessage `json:"args"`
	IdempotencyKey string          `json:"idempotency_key"`
}

// Run answers every run and every refusal with a 200 ExecResult envelope. A body that is not a
// valid ExecRequest is a 400 invalid request body, an agent_id outside its pattern is a 400 invalid
// agent_id, and a fault is the 500 envelope. Neither the header value nor the body is logged.
func (c *RunController) Run(rw http.ResponseWriter, r *http.Request) {
	request, ok := decodeRequest(rw, r)
	if !ok {
		contracts.ErrorResponse(rw, errors.New(errs.PublicInvalidRequest), contracts.ErrorBadRequest)
		return
	}
	result, err := c.service.Run(r.Context(), request, r.Header.Get(contracts.HeaderAPIKey))
	if err != nil {
		if status, _, known := errs.Classify(err); known {
			contracts.ErrorResponse(rw, errors.New(errs.Public(err)), status)
			return
		}
		log.Log.HTTPErrorf(r, "exec run failed for agent %s tool %s: %v", request.AgentID, request.Tool, err)
		contracts.ErrorResponse(rw, errors.New(errs.PublicInternalServer), contracts.ErrorInternalServer)
		return
	}
	contracts.SuccessResponse(rw, result, contracts.SuccessOK)
}

// decodeRequest reads at most MaxRequestBytes, refuses unknown top-level fields, trailing data, a body
// that is not an object, an args that is present but not an object (null included), and an empty tool.
func decodeRequest(rw http.ResponseWriter, r *http.Request) (contracts.ExecRequest, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(rw, r.Body, MaxRequestBytes))
	if err != nil || !isObject(body) {
		return contracts.ExecRequest{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var wire wireRequest
	if err := decoder.Decode(&wire); err != nil {
		return contracts.ExecRequest{}, false
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return contracts.ExecRequest{}, false
	}
	if wire.Tool == "" {
		return contracts.ExecRequest{}, false
	}
	request := contracts.ExecRequest{
		AgentID:        wire.AgentID,
		WorkflowID:     wire.WorkflowID,
		Tool:           wire.Tool,
		IdempotencyKey: wire.IdempotencyKey,
		Args:           map[string]interface{}{},
	}
	if wire.Args != nil {
		if !isObject(wire.Args) {
			return contracts.ExecRequest{}, false
		}
		// UseNumber keeps a jq input number exact when it is marshalled again for stdin.
		argsDecoder := json.NewDecoder(bytes.NewReader(wire.Args))
		argsDecoder.UseNumber()
		if err := argsDecoder.Decode(&request.Args); err != nil {
			return contracts.ExecRequest{}, false
		}
	}
	return request, true
}

func isObject(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}
