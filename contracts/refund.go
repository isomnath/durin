package contracts

import "time"

// CreateRefundRequest is the body of POST /refunds.
type CreateRefundRequest struct {
	UserID     string `json:"user_id"`
	OrderID    string `json:"order_id"`
	TicketText string `json:"ticket_text,omitempty"`
}

// CreateRefundResponse is the 202 data of POST /refunds, for a new run and for a joined run.
// RefundID is the workflow ID refund-{user_id}-{order_id}.
type CreateRefundResponse struct {
	RefundID string `json:"refund_id"`
	Status   string `json:"status"`
	Joined   bool   `json:"joined"`
}

// RefundStatusResponse is the 200 data of GET /refunds/{id}. Outcome is set only once the refund is
// settled, that is once a refund agent reported a successful payout result for a payout call the
// gateway allowed, and is left out otherwise.
type RefundStatusResponse struct {
	Status  string         `json:"status"`
	Steps   []StepRow      `json:"steps"`
	Agents  []AgentRow     `json:"agents"`
	Outcome *RefundOutcome `json:"outcome,omitempty"`
}

// RefundOutcome is the settled payout of a refund. Paid is always true. PayoutID and PaymentMethodID
// are empty when the only payout result was the provider's duplicate answer for this refund's key.
type RefundOutcome struct {
	Paid            bool   `json:"paid"`
	PaymentMethodID string `json:"payment_method_id"`
	PayoutID        string `json:"payout_id"`
}

// StepRow is one step of a refund, named like the audit line fields.
type StepRow struct {
	TS        time.Time `json:"ts"`
	AuditID   string    `json:"audit_id"`
	AgentID   string    `json:"agent_id"`
	Role      string    `json:"role"`
	Kind      string    `json:"kind"`
	Target    string    `json:"target"`
	Decision  string    `json:"decision"`
	Reason    string    `json:"reason"`
	TokensIn  int       `json:"tokens_in"`
	TokensOut int       `json:"tokens_out"`
}

// AgentRow is one agent of a refund with its spend against budget.
type AgentRow struct {
	AgentID     string  `json:"agent_id"`
	Role        string  `json:"role"`
	State       string  `json:"state"`
	TokensUsed  int     `json:"tokens_used"`
	TokenBudget int     `json:"token_budget"`
	CostUSD     float64 `json:"cost_usd"`
}
