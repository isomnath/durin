package contracts

import "net/http"

// DenyResponse is the envelope of every audited gateway refusal: the BaseResponse fields plus reason and
// audit_id. A refusal carries no data. The message is the errs public text.
type DenyResponse struct {
	Success bool   `json:"success"`
	Error   *Err   `json:"error,omitempty"`
	Reason  string `json:"reason"`
	AuditID string `json:"audit_id"`
}

// DenyErrorResponse writes a deny envelope with the HTTP status mapped from an ERROR_* constant.
// An unknown constant falls back to 500, the same as ErrorResponse.
func DenyErrorResponse(rw http.ResponseWriter, er error, status, reason, auditID string) {
	httpStatus, ok := errorStatuses[status]
	if !ok {
		httpStatus = http.StatusInternalServerError
	}
	writeJSON(rw, httpStatus, DenyResponse{
		Success: false,
		Error:   &Err{Message: er.Error()},
		Reason:  reason,
		AuditID: auditID,
	})
}
