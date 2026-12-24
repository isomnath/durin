package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	commonpb "go.temporal.io/api/common/v1"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	taskqueuepb "go.temporal.io/api/taskqueue/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/converter"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/workflows"
)

// apiTimeout bounds one start or query from the refund API, so a Temporal that does not answer gives a
// 503 instead of a hanging request.
const apiTimeout = 10 * time.Second

// startIdentity is the identity durin gives Temporal, on the client and on a start request.
const startIdentity = "durin"

var (
	userIDRule   = regexp.MustCompile(contracts.UserIDPattern)
	orderIDRule  = regexp.MustCompile(contracts.OrderIDPattern)
	refundIDRule = regexp.MustCompile(contracts.RefundIDPattern)
)

// RefundServiceConfig holds the Temporal namespace and task queue of the refund workflow, and the
// longest a child agent may run, which is TEMPORAL_SPAWN_TIMEOUT_MS.
type RefundServiceConfig struct {
	Namespace       string
	TaskQueue       string
	ChildRunTimeout time.Duration
}

// RefundService starts and reads refund workflows for the refund API.
type RefundService struct {
	client  temporalClient
	tenants tenantResolver
	metrics *obs.Metrics
	cfg     RefundServiceConfig
}

// NewRefundService builds the refund service.
func NewRefundService(c temporalClient, tenants tenantResolver, metrics *obs.Metrics, cfg RefundServiceConfig) *RefundService {
	return &RefundService{client: c, tenants: tenants, metrics: metrics, cfg: cfg}
}

// RefundID returns the workflow ID refund-<user_id>-<order_id>.
func RefundID(userID, orderID string) string {
	return "refund-" + userID + "-" + orderID
}

// Submit starts the refund workflow, or joins the running one. It checks the input (errs.ErrInvalidRequest)
// and resolves the user's tenant (errs.ErrUserNotInTenant) before any start. The start uses conflict
// policy use-existing and reuse policy allow-duplicate-failed-only, and joined comes from the server's
// started flag, so of two concurrent duplicates exactly one has joined false. A completed workflow is
// errs.ErrRefundCompleted. Any other Temporal error is errs.ErrWorkflowUnavailable.
func (s *RefundService) Submit(ctx context.Context, req contracts.CreateRefundRequest) (contracts.CreateRefundResponse, error) {
	if err := validate(req); err != nil {
		return contracts.CreateRefundResponse{}, err
	}
	tenant, err := s.tenants.TenantOf(req.UserID)
	if err != nil {
		return contracts.CreateRefundResponse{}, err
	}
	refundID := RefundID(req.UserID, req.OrderID)
	input, err := converter.GetDefaultDataConverter().ToPayloads(workflows.RefundInput{
		UserID: req.UserID, OrderID: req.OrderID, TicketText: req.TicketText, Tenant: tenant,
		ChildRunTimeoutMS: s.cfg.ChildRunTimeout.Milliseconds(),
	})
	if err != nil {
		return contracts.CreateRefundResponse{}, fmt.Errorf("orchestrator: encode refund input: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	resp, err := s.client.StartWorkflow(ctx, &workflowservice.StartWorkflowExecutionRequest{
		Namespace:                s.cfg.Namespace,
		WorkflowId:               refundID,
		WorkflowType:             &commonpb.WorkflowType{Name: workflows.WorkflowRefund},
		TaskQueue:                &taskqueuepb.TaskQueue{Name: s.cfg.TaskQueue, Kind: enumspb.TASK_QUEUE_KIND_NORMAL},
		Input:                    input,
		Identity:                 startIdentity,
		RequestId:                uuid.NewString(),
		WorkflowIdReusePolicy:    enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE_FAILED_ONLY,
		WorkflowIdConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	})
	if err != nil {
		var started *serviceerror.WorkflowExecutionAlreadyStarted
		if errors.As(err, &started) {
			return contracts.CreateRefundResponse{}, fmt.Errorf("%w: %s", errs.ErrRefundCompleted, refundID)
		}
		return contracts.CreateRefundResponse{}, fmt.Errorf("%w: start %s: %s", errs.ErrWorkflowUnavailable, refundID,
			err.Error())
	}
	if resp.GetStarted() {
		s.metrics.IncWorkflow(obs.WorkflowStarted)
	} else {
		s.metrics.IncWorkflowDuplicateJoined()
	}
	return contracts.CreateRefundResponse{
		RefundID: refundID,
		Status:   contracts.RefundStatusRunning,
		Joined:   !resp.GetStarted(),
	}, nil
}

// Status runs the status query of the refund workflow. An ID outside contracts.RefundIDPattern and a
// workflow Temporal does not know are errs.ErrRefundNotFound. Any other Temporal error is
// errs.ErrWorkflowUnavailable.
func (s *RefundService) Status(ctx context.Context, refundID string) (contracts.RefundStatusResponse, error) {
	if !refundIDRule.MatchString(refundID) {
		return contracts.RefundStatusResponse{}, fmt.Errorf("%w: %s", errs.ErrRefundNotFound, refundID)
	}
	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	var status contracts.RefundStatusResponse
	if err := s.client.QueryWorkflow(ctx, refundID, workflows.QueryStatus, &status); err != nil {
		var notFound *serviceerror.NotFound
		if errors.As(err, &notFound) {
			return contracts.RefundStatusResponse{}, fmt.Errorf("%w: %s", errs.ErrRefundNotFound, refundID)
		}
		return contracts.RefundStatusResponse{}, fmt.Errorf("%w: query %s: %s", errs.ErrWorkflowUnavailable, refundID,
			err.Error())
	}
	return status, nil
}

// validate checks the refund input in the order of the refund API's 400 messages. The controller runs
// the same checks first with the exact messages, so this is the service's own guard.
func validate(req contracts.CreateRefundRequest) error {
	switch {
	case req.UserID == "":
		return fmt.Errorf("%w: user_id is required", errs.ErrInvalidRequest)
	case req.OrderID == "":
		return fmt.Errorf("%w: order_id is required", errs.ErrInvalidRequest)
	case !userIDRule.MatchString(req.UserID):
		return fmt.Errorf("%w: user_id is invalid", errs.ErrInvalidRequest)
	case !orderIDRule.MatchString(req.OrderID):
		return fmt.Errorf("%w: order_id is invalid", errs.ErrInvalidRequest)
	case utf8.RuneCountInString(req.TicketText) > contracts.TicketTextMaxLength:
		return fmt.Errorf("%w: ticket_text is longer than %d characters", errs.ErrInvalidRequest,
			contracts.TicketTextMaxLength)
	}
	return nil
}
