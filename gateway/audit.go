package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/isomnath/durin/contracts"
)

// DefaultAuditRingSize is the ring size when GATEWAY_AUDIT_RING_SIZE is not positive.
const DefaultAuditRingSize = 1000

// maxAuditTarget is the schema's maxLength for target, kept in bytes so it also holds in characters.
const maxAuditTarget = 64

// AuditLog is the Auditor. Each line is written as raw JSON with exactly the 13 schema fields, one line
// per Write, to out (stdout in durin, not through log.Log, so it validates against the schema), and kept
// in a ring of the newest lines for GET /audit.
type AuditLog struct {
	mu    sync.Mutex
	out   io.Writer
	now   func() time.Time
	ring  []contracts.AuditLine
	next  int
	count int
}

var _ Auditor = (*AuditLog)(nil)

// NewAuditLog builds the auditor. A ring size below 1 uses DefaultAuditRingSize.
func NewAuditLog(out io.Writer, ringSize int, now func() time.Time) *AuditLog {
	if ringSize < 1 {
		ringSize = DefaultAuditRingSize
	}
	return &AuditLog{out: out, now: now, ring: make([]contracts.AuditLine, ringSize)}
}

// Record assigns the line's audit_id, normalizes it to the schema and writes it. The returned ID is the
// one a deny envelope carries. The line is in the ring even when the write fails, and the error is
// returned.
func (a *AuditLog) Record(_ context.Context, line contracts.AuditLine) (string, error) {
	auditID, err := newAuditID()
	if err != nil {
		return "", err
	}
	line.AuditID = auditID
	line = a.normalize(line)
	raw, err := json.Marshal(line)
	if err != nil {
		return "", fmt.Errorf("gateway: encode audit line: %w", err)
	}
	raw = append(raw, '\n')

	a.mu.Lock()
	defer a.mu.Unlock()
	a.ring[a.next] = line
	a.next = (a.next + 1) % len(a.ring)
	if a.count < len(a.ring) {
		a.count++
	}
	if _, err := a.out.Write(raw); err != nil {
		return auditID, fmt.Errorf("gateway: write audit line %s: %w", auditID, err)
	}
	return auditID, nil
}

// Lines returns the ring, oldest first, filtered by agent ID when agentID is not empty. The slice is a
// copy and never nil.
func (a *AuditLog) Lines(agentID string) []contracts.AuditLine {
	a.mu.Lock()
	defer a.mu.Unlock()
	lines := make([]contracts.AuditLine, 0, a.count)
	start := (a.next - a.count + len(a.ring)) % len(a.ring)
	for i := 0; i < a.count; i++ {
		line := a.ring[(start+i)%len(a.ring)]
		if agentID == "" || line.AgentID == agentID {
			lines = append(lines, line)
		}
	}
	return lines
}

// normalize enforces the schema rules the gateway owns: the time, unknown identity on an
// unauthenticated line (always a deny), a target of 1 to 64 bytes, and zero tokens on every line that is
// not an allowed model call.
func (a *AuditLog) normalize(line contracts.AuditLine) contracts.AuditLine {
	if line.TS.IsZero() {
		line.TS = a.now()
	}
	line.TS = line.TS.UTC()
	if line.Reason == contracts.ReasonUnauthenticated {
		line.AgentID = contracts.Unknown
		line.Role = contracts.Unknown
		line.Tenant = contracts.Unknown
		line.User = contracts.Unknown
		line.WorkflowID = contracts.Unknown
		line.Decision = contracts.DecisionDeny
	}
	line.Target = truncateTarget(line.Target)
	if line.Kind != contracts.KindModel || line.Decision != contracts.DecisionAllow {
		line.TokensIn = 0
		line.TokensOut = 0
	}
	return line
}

// truncateTarget cuts a target to 64 bytes on a rune boundary. An empty target becomes unknown.
func truncateTarget(target string) string {
	if target == "" {
		return contracts.Unknown
	}
	if len(target) <= maxAuditTarget {
		return target
	}
	cut := maxAuditTarget
	for cut > 0 && !utf8.RuneStart(target[cut]) {
		cut--
	}
	if cut == 0 {
		return contracts.Unknown
	}
	return target[:cut]
}

func newAuditID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("gateway: audit id: %w", err)
	}
	return "aud-" + hex.EncodeToString(raw), nil
}
