package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

// failingWriter refuses every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stdout closed") }

// lockedBuffer is a bytes.Buffer safe for concurrent writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type AuditTestSuite struct {
	suite.Suite
	ctx    context.Context
	clock  time.Time
	out    *lockedBuffer
	audit  *AuditLog
	schema *jsonschema.Schema
}

func (suite *AuditTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.clock = time.Date(2026, 12, 19, 22, 30, 0, 0, time.UTC)
	suite.out = &lockedBuffer{}
	suite.audit = NewAuditLog(suite.out, 4, func() time.Time { return suite.clock })

	raw, err := os.ReadFile(filepath.Join("..", "api", "audit.schema.json"))
	suite.Require().NoError(err)
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	suite.Require().NoError(err)
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	suite.Require().NoError(compiler.AddResource("audit.schema.json", doc))
	suite.schema, err = compiler.Compile("audit.schema.json")
	suite.Require().NoError(err)
}

func refundLine(kind, target, decision, reason string) contracts.AuditLine {
	return contracts.AuditLine{
		WorkflowID: "refund-user-a-order-1",
		AgentID:    "gateway-fixture-refund",
		Role:       contracts.RoleRefund,
		Tenant:     "acme",
		User:       "user-a",
		Kind:       kind,
		Target:     target,
		Decision:   decision,
		Reason:     reason,
	}
}

func (suite *AuditTestSuite) record(line contracts.AuditLine) string {
	auditID, err := suite.audit.Record(suite.ctx, line)
	suite.Require().NoError(err)
	return auditID
}

// written returns every line written to out, decoded as plain JSON objects.
func (suite *AuditTestSuite) written() []map[string]interface{} {
	var lines []map[string]interface{}
	scanner := bufio.NewScanner(strings.NewReader(suite.out.String()))
	for scanner.Scan() {
		var line map[string]interface{}
		suite.Require().NoError(json.Unmarshal(scanner.Bytes(), &line), scanner.Text())
		lines = append(lines, line)
	}
	return lines
}

func (suite *AuditTestSuite) TestEveryLineValidatesAgainstSchema() {
	audit := NewAuditLog(suite.out, 100, func() time.Time { return suite.clock })
	model := refundLine(contracts.KindModel, contracts.TierSmall, contracts.DecisionAllow, contracts.ReasonGranted)
	model.TokensIn, model.TokensOut = 100, 50
	deniedModel := refundLine(contracts.KindModel, contracts.TierSmall, contracts.DecisionDeny, contracts.ReasonBudgetExhausted)
	deniedModel.TokensIn = 9
	toolWithTokens := refundLine(contracts.KindTool, ToolPayout, contracts.DecisionAllow, contracts.ReasonGranted)
	toolWithTokens.TokensIn, toolWithTokens.TokensOut = 5, 5
	lines := []contracts.AuditLine{
		model,
		deniedModel,
		toolWithTokens,
		refundLine(contracts.KindSpawn, contracts.RoleValidator, contracts.DecisionAllow, contracts.ReasonGranted),
		refundLine(contracts.KindTool, strings.Repeat("x", 200), contracts.DecisionDeny, contracts.ReasonNotGranted),
		refundLine(contracts.KindTool, "", contracts.DecisionDeny, contracts.ReasonNotGranted),
		{Kind: contracts.KindModel, Decision: contracts.DecisionDeny, Reason: contracts.ReasonUnauthenticated},
	}
	for _, reason := range contracts.DenyReasons {
		lines = append(lines, refundLine(contracts.KindTool, ToolPayout, contracts.DecisionDeny, reason))
	}
	for _, line := range lines {
		_, err := audit.Record(suite.ctx, line)
		suite.Require().NoError(err)
	}

	written := suite.written()
	suite.Len(written, len(lines))
	for i, line := range written {
		suite.Len(line, 13, "line %d", i)
		raw, err := json.Marshal(line)
		suite.Require().NoError(err)
		instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		suite.Require().NoError(err)
		suite.NoError(suite.schema.Validate(instance), "line %d: %s", i, raw)
	}
	ring := audit.Lines("")
	suite.Len(ring, len(lines))
	for i, line := range ring {
		raw, err := json.Marshal(line)
		suite.Require().NoError(err)
		instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		suite.Require().NoError(err)
		suite.NoError(suite.schema.Validate(instance), "ring %d", i)
		suite.Equal(written[i]["audit_id"], line.AuditID)
	}

	suite.Equal("2026-12-19T22:30:00Z", written[0]["ts"])
	suite.Equal(float64(100), written[0]["tokens_in"])
	suite.Equal(float64(50), written[0]["tokens_out"])
	suite.Equal(float64(0), written[1]["tokens_in"])
	suite.Equal(float64(0), written[2]["tokens_in"])
	suite.Equal(float64(0), written[2]["tokens_out"])
	suite.Equal(contracts.RoleValidator, written[3]["target"])
	suite.Equal(strings.Repeat("x", 64), written[4]["target"])
	suite.Equal(contracts.Unknown, written[5]["target"])
	suite.Equal(map[string]interface{}{
		"ts": "2026-12-19T22:30:00Z", "audit_id": ring[0].AuditID, "workflow_id": "refund-user-a-order-1",
		"agent_id": "gateway-fixture-refund", "role": "refund", "tenant": "acme", "user": "user-a", "kind": "model",
		"target": "small", "decision": "allow", "reason": "granted", "tokens_in": float64(100), "tokens_out": float64(50),
	}, written[0])
}

func (suite *AuditTestSuite) TestTargetIsCutOnARuneBoundary() {
	target := strings.Repeat("a", 63) + "é" + "tail"
	suite.record(refundLine(contracts.KindTool, target, contracts.DecisionDeny, contracts.ReasonNotGranted))
	suite.Equal(strings.Repeat("a", 63), suite.audit.Lines("")[0].Target)
	suite.Equal(contracts.Unknown, truncateTarget(strings.Repeat("\x80", 70)))
}

func (suite *AuditTestSuite) TestUnauthenticatedLineHasUnknownIdentity() {
	forged := refundLine(contracts.KindTool, ToolPython, contracts.DecisionAllow, contracts.ReasonUnauthenticated)
	forged.TokensIn = 10
	auditID := suite.record(forged)
	suite.Equal([]contracts.AuditLine{{
		TS:         suite.clock,
		AuditID:    auditID,
		WorkflowID: contracts.Unknown,
		AgentID:    contracts.Unknown,
		Role:       contracts.Unknown,
		Tenant:     contracts.Unknown,
		User:       contracts.Unknown,
		Kind:       contracts.KindTool,
		Target:     ToolPython,
		Decision:   contracts.DecisionDeny,
		Reason:     contracts.ReasonUnauthenticated,
	}}, suite.audit.Lines(""))
	written := suite.written()
	suite.Require().Len(written, 1)
	for _, field := range []string{"agent_id", "role", "tenant", "user", "workflow_id"} {
		suite.Equal(contracts.Unknown, written[0][field], field)
	}
}

func (suite *AuditTestSuite) TestRingKeepsNewestLines() {
	suite.Empty(suite.audit.Lines(""))
	suite.NotNil(suite.audit.Lines(""))
	ids := []string{}
	for i := 0; i < 6; i++ {
		line := refundLine(contracts.KindTool, ToolPayout, contracts.DecisionAllow, contracts.ReasonGranted)
		if i%2 == 1 {
			line.AgentID = "gateway-fixture-other"
		}
		ids = append(ids, suite.record(line))
	}
	ring := suite.audit.Lines("")
	suite.Require().Len(ring, 4)
	for i, line := range ring {
		suite.Equal(ids[i+2], line.AuditID)
	}
	other := suite.audit.Lines("gateway-fixture-other")
	suite.Require().Len(other, 2)
	suite.Equal(ids[3], other[0].AuditID)
	suite.Equal(ids[5], other[1].AuditID)
	suite.Empty(suite.audit.Lines("nobody"))
	suite.NotNil(suite.audit.Lines("nobody"))
	suite.Len(suite.written(), 6)

	ring[0].AgentID = "changed"
	suite.Equal("gateway-fixture-refund", suite.audit.Lines("")[0].AgentID)
	suite.Len(NewAuditLog(suite.out, 0, time.Now).ring, DefaultAuditRingSize)
}

func (suite *AuditTestSuite) TestAuditIDsAreUnique() {
	audit := NewAuditLog(suite.out, 5000, time.Now)
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			auditID, err := audit.Record(suite.ctx,
				refundLine(contracts.KindTool, ToolPayout, contracts.DecisionAllow, contracts.ReasonGranted))
			suite.NoError(err)
			mu.Lock()
			defer mu.Unlock()
			suite.False(seen[auditID], auditID)
			seen[auditID] = true
		}()
	}
	wg.Wait()
	suite.Len(seen, 2000)
	suite.Len(audit.Lines(""), 2000)
	suite.Len(suite.written(), 2000)
}

func (suite *AuditTestSuite) TestRecordIgnoresCallerAuditID() {
	line := refundLine(contracts.KindTool, ToolPayout, contracts.DecisionAllow, contracts.ReasonGranted)
	line.AuditID = "chosen-by-caller"
	auditID := suite.record(line)
	suite.NotEqual("chosen-by-caller", auditID)
	suite.Equal(auditID, suite.audit.Lines("")[0].AuditID)
}

func (suite *AuditTestSuite) TestWriteFailureStillKeepsLineInRing() {
	audit := NewAuditLog(failingWriter{}, 2, func() time.Time { return suite.clock })
	auditID, err := audit.Record(suite.ctx, refundLine(contracts.KindTool, ToolPayout, contracts.DecisionDeny, contracts.ReasonNotGranted))
	suite.Error(err)
	suite.NotEmpty(auditID)
	suite.Require().Len(audit.Lines(""), 1)
	suite.Equal(auditID, audit.Lines("")[0].AuditID)
}

func TestAuditTestSuite(t *testing.T) {
	suite.Run(t, new(AuditTestSuite))
}
