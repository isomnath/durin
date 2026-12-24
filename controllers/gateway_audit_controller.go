package controllers

import (
	"net/http"

	"github.com/isomnath/durin/contracts"
)

// queryAgentID filters GET /audit to one agent.
const queryAgentID = "agent_id"

// GatewayAuditController serves the gateway audit ring on the :9090 metrics listener
// (api/ops-api.yaml). Agents cannot reach that listener.
type GatewayAuditController struct {
	ring auditRing
}

// NewGatewayAuditController builds the controller over the audit ring.
func NewGatewayAuditController(ring auditRing) *GatewayAuditController {
	return &GatewayAuditController{ring: ring}
}

// List is GET /audit: the ring, oldest first, only the agent's lines when agent_id is set. An empty
// agent_id is treated as absent. lines is always an array.
func (c *GatewayAuditController) List(rw http.ResponseWriter, r *http.Request) {
	lines := c.ring.Lines(r.URL.Query().Get(queryAgentID))
	contracts.SuccessResponse(rw, contracts.AuditListResponse{Lines: lines}, contracts.SuccessOK)
}
