package contracts

// AuditListResponse is the 200 data of GET /audit on the metrics listener: the audit ring, oldest
// first, filtered by agent_id when the query sets it. Lines is always an array on the wire.
type AuditListResponse struct {
	Lines []AuditLine `json:"lines"`
}
