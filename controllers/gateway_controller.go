// Package controllers holds Durin's HTTP controllers. The gateway controller answers the agent
// routes on :8081.
package controllers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gorilla/mux"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/gateway"
	"github.com/isomnath/durin/log"
)

// headerAuthorization carries the agent's bearer token.
const headerAuthorization = "Authorization"

// pathVarTool is the {tool} route variable of /v1/tools/{tool}/call.
const pathVarTool = "tool"

// GatewayController answers the five /v1 agent routes. Each handler identifies the caller first, then
// reads the body, then calls the service, and answers only through the contracts envelope.
type GatewayController struct {
	service  gatewayService
	redactor secretRedactor
}

// NewGatewayController builds the controller over the gateway service. redactor removes every secret
// value from a logged error (the gateway scrubber).
func NewGatewayController(service gatewayService, redactor secretRedactor) *GatewayController {
	return &GatewayController{service: service, redactor: redactor}
}

// CompleteModel is POST /v1/model/complete.
func (c *GatewayController) CompleteModel(rw http.ResponseWriter, r *http.Request) {
	id, ok := c.identifyAudited(rw, r, contracts.KindModel, "")
	if !ok {
		return
	}
	var req contracts.ModelCompleteRequest
	if !c.decodeBody(rw, r, &req, "messages", "tools") || !c.validMessages(rw, req.Messages) {
		return
	}
	resp, err := c.service.CompleteModel(r.Context(), id, req)
	if err != nil {
		c.writeError(rw, err)
		return
	}
	contracts.SuccessResponse(rw, resp, contracts.SuccessOK)
}

// CallTool is POST /v1/tools/{tool}/call.
func (c *GatewayController) CallTool(rw http.ResponseWriter, r *http.Request) {
	tool := mux.Vars(r)[pathVarTool]
	id, ok := c.identifyAudited(rw, r, contracts.KindTool, tool)
	if !ok {
		return
	}
	var req contracts.ToolCallRequest
	if !c.decodeBody(rw, r, &req, "args", "idempotency_key") {
		return
	}
	resp, err := c.service.CallTool(r.Context(), id, tool, req)
	if err != nil {
		c.writeError(rw, err)
		return
	}
	contracts.SuccessResponse(rw, resp, contracts.SuccessOK)
}

// Spawn is POST /v1/agents/spawn.
func (c *GatewayController) Spawn(rw http.ResponseWriter, r *http.Request) {
	id, ok := c.identifyAudited(rw, r, contracts.KindSpawn, "")
	if !ok {
		return
	}
	var req contracts.SpawnRequest
	if !c.decodeBody(rw, r, &req, "role", "context") {
		return
	}
	resp, err := c.service.Spawn(r.Context(), id, req)
	if err != nil {
		c.writeError(rw, err)
		return
	}
	contracts.SuccessResponse(rw, resp, contracts.SuccessOK)
}

// SelfState is GET /v1/agents/self/state. A 401 here is a plain envelope, not audited.
func (c *GatewayController) SelfState(rw http.ResponseWriter, r *http.Request) {
	id, ok := c.identifyPlain(rw, r)
	if !ok {
		return
	}
	state, err := c.service.SelfState(r.Context(), id)
	if err != nil {
		c.writeError(rw, err)
		return
	}
	contracts.SuccessResponse(rw, state, contracts.SuccessOK)
}

// RecordStep is POST /v1/agents/self/steps. A 401 here is a plain envelope, not audited.
func (c *GatewayController) RecordStep(rw http.ResponseWriter, r *http.Request) {
	id, ok := c.identifyPlain(rw, r)
	if !ok {
		return
	}
	var req contracts.RecordStepRequest
	if !c.decodeBody(rw, r, &req, "step", "result") {
		return
	}
	if req.Step < 1 {
		c.writeError(rw, errs.ErrInvalidRequest)
		return
	}
	if err := c.service.RecordStep(r.Context(), id, req); err != nil {
		c.writeError(rw, err)
		return
	}
	contracts.SuccessResponse(rw, nil, contracts.SuccessOK)
}

// identifyAudited verifies the caller of a model, tool or spawn call. A failure is an audited deny.
func (c *GatewayController) identifyAudited(rw http.ResponseWriter, r *http.Request, kind, tool string) (contracts.AgentIdentity, bool) {
	id, err := c.service.Identify(r.Context(), r.Header.Get(headerAuthorization), r.Header.Values(gateway.HeaderXFCC))
	if err == nil {
		return id, true
	}
	c.writeError(rw, c.service.RefuseUnauthenticated(r.Context(), kind, tool))
	return contracts.AgentIdentity{}, false
}

// identifyPlain verifies the caller of a self route. A failure is a plain 401 envelope.
func (c *GatewayController) identifyPlain(rw http.ResponseWriter, r *http.Request) (contracts.AgentIdentity, bool) {
	id, err := c.service.Identify(r.Context(), r.Header.Get(headerAuthorization), r.Header.Values(gateway.HeaderXFCC))
	if err == nil {
		return id, true
	}
	contracts.ErrorResponse(rw, errors.New(errs.Public(errs.ErrUnauthenticated)), contracts.ErrorUnauthorized)
	return contracts.AgentIdentity{}, false
}

// decodeBody reads a JSON object body that holds every required key with a non-null value, then decodes
// it into destination. Anything else is a plain 400 with the public message, not audited.
func (c *GatewayController) decodeBody(rw http.ResponseWriter, r *http.Request, destination interface{}, required ...string) bool {
	var fields map[string]json.RawMessage
	if err := contracts.UnmarshalRequest(r, &fields); err != nil {
		c.writeError(rw, errs.ErrInvalidRequest)
		return false
	}
	for _, key := range required {
		if raw, ok := fields[key]; !ok || string(raw) == "null" {
			c.writeError(rw, errs.ErrInvalidRequest)
			return false
		}
	}
	raw, err := json.Marshal(fields)
	if err == nil {
		err = json.Unmarshal(raw, destination)
	}
	if err != nil {
		c.writeError(rw, errs.ErrInvalidRequest)
		return false
	}
	return true
}

// validMessages checks each message role against the spec enum.
func (c *GatewayController) validMessages(rw http.ResponseWriter, messages []contracts.Message) bool {
	for _, message := range messages {
		known := false
		for _, role := range contracts.MessageRoles {
			known = known || message.Role == role
		}
		if !known {
			c.writeError(rw, errs.ErrInvalidRequest)
			return false
		}
	}
	return true
}

// writeError answers an error with its public message only. A gateway.Denial is the deny envelope
// with its reason and audit ID. Any other error maps through the errs table, and an unknown one is 500.
// The log line of a 500 carries the error text only after secret redaction.
func (c *GatewayController) writeError(rw http.ResponseWriter, err error) {
	public := errors.New(errs.Public(err))
	var denial *gateway.Denial
	if errors.As(err, &denial) {
		status, ok := contracts.ReasonStatus(denial.Reason)
		if !ok {
			status = contracts.ErrorInternalServer
		}
		contracts.DenyErrorResponse(rw, public, status, denial.Reason, denial.AuditID)
		return
	}
	status, _, ok := errs.Classify(err)
	if !ok {
		status = contracts.ErrorInternalServer
		log.Log.For(log.ContextGateway, log.IDs{}).Errorf("gateway fault: %s", c.redactor.Redact(err.Error()))
	}
	contracts.ErrorResponse(rw, public, status)
}
