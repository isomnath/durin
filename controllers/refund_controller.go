package controllers

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"unicode/utf8"

	"github.com/gorilla/mux"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
)

// pathVarID is the {id} route variable of /refunds/{id}.
const pathVarID = "id"

// The refund API's 400 messages (api/refund-api.yaml), in the order the checks run.
const (
	msgUserIDRequired  = "user_id is required"
	msgOrderIDRequired = "order_id is required"
	msgUserIDInvalid   = "user_id is invalid"
	msgOrderIDInvalid  = "order_id is invalid"
)

var (
	userIDRule   = regexp.MustCompile(contracts.UserIDPattern)
	orderIDRule  = regexp.MustCompile(contracts.OrderIDPattern)
	refundIDRule = regexp.MustCompile(contracts.RefundIDPattern)
)

// RefundController answers POST /refunds and GET /refunds/{id} on the API listener. The API has no
// caller identity: tenant isolation is the gateway's per-agent scope.
type RefundController struct {
	service  refundService
	redactor secretRedactor
}

// NewRefundController builds the controller over the refund service. redactor removes every secret value
// from a logged error (the gateway scrubber).
func NewRefundController(service refundService, redactor secretRedactor) *RefundController {
	return &RefundController{service: service, redactor: redactor}
}

// Submit is POST /refunds: it checks the body in the order of the 400 messages, then starts or joins the
// refund workflow and answers 202.
func (c *RefundController) Submit(rw http.ResponseWriter, r *http.Request) {
	var req contracts.CreateRefundRequest
	if err := contracts.UnmarshalRequest(r, &req); err != nil {
		contracts.ErrorResponse(rw, errors.New(errs.PublicInvalidRequest), contracts.ErrorBadRequest)
		return
	}
	if msg := checkRefund(req); msg != "" {
		contracts.ErrorResponse(rw, errors.New(msg), contracts.ErrorBadRequest)
		return
	}
	resp, err := c.service.Submit(r.Context(), req)
	if err != nil {
		refundID := "refund-" + req.UserID + "-" + req.OrderID
		switch {
		case errors.Is(err, errs.ErrUserNotInTenant):
			contracts.ErrorResponse(rw, fmt.Errorf("user_id %s is in no tenant", req.UserID), contracts.ErrorBadRequest)
		case errors.Is(err, errs.ErrRefundCompleted):
			contracts.ErrorResponse(rw, fmt.Errorf("refund %s already completed", refundID), contracts.ErrorConflict)
		case errors.Is(err, errs.ErrInvalidRequest):
			contracts.ErrorResponse(rw, errors.New(errs.PublicInvalidRequest), contracts.ErrorBadRequest)
		default:
			c.writeError(rw, r, err)
		}
		return
	}
	contracts.SuccessResponse(rw, resp, contracts.SuccessAccepted)
}

// Status is GET /refunds/{id}: the workflow's status query. An ID outside the pattern is a 404 like an
// unknown refund.
func (c *RefundController) Status(rw http.ResponseWriter, r *http.Request) {
	refundID := mux.Vars(r)[pathVarID]
	notFound := fmt.Errorf("refund %s not found", refundID)
	if !refundIDRule.MatchString(refundID) {
		contracts.ErrorResponse(rw, notFound, contracts.ErrorNotFound)
		return
	}
	status, err := c.service.Status(r.Context(), refundID)
	if err != nil {
		if errors.Is(err, errs.ErrRefundNotFound) {
			contracts.ErrorResponse(rw, notFound, contracts.ErrorNotFound)
			return
		}
		c.writeError(rw, r, err)
		return
	}
	contracts.SuccessResponse(rw, status, contracts.SuccessOK)
}

// checkRefund returns the first 400 message the request fails, or "" when it passes.
func checkRefund(req contracts.CreateRefundRequest) string {
	switch {
	case req.UserID == "":
		return msgUserIDRequired
	case req.OrderID == "":
		return msgOrderIDRequired
	case !userIDRule.MatchString(req.UserID):
		return msgUserIDInvalid
	case !orderIDRule.MatchString(req.OrderID):
		return msgOrderIDInvalid
	case utf8.RuneCountInString(req.TicketText) > contracts.TicketTextMaxLength:
		return fmt.Sprintf("ticket_text is longer than %d characters", contracts.TicketTextMaxLength)
	}
	return ""
}

// writeError answers a Temporal outage with 503 and anything else with 500, each with its public message.
// The log line carries the error text only after secret redaction.
func (c *RefundController) writeError(rw http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errs.ErrWorkflowUnavailable) {
		log.Log.HTTPErrorf(r, "refund workflow service unavailable: %s", c.redactor.Redact(err.Error()))
		contracts.ErrorResponse(rw, errors.New(errs.PublicWorkflowUnavailable), contracts.ErrorUpstreamUnavailable)
		return
	}
	log.Log.HTTPErrorf(r, "refund API fault: %s", c.redactor.Redact(err.Error()))
	contracts.ErrorResponse(rw, errors.New(errs.PublicInternalServer), contracts.ErrorInternalServer)
}
