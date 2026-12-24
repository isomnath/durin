package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/suite"
	"go.yaml.in/yaml/v3"

	"github.com/isomnath/durin/contracts"
)

type PolicyTestSuite struct {
	suite.Suite
	ctx      context.Context
	clock    time.Time
	policy   Policy
	policies *Policies
	ids      map[string]contracts.AgentIdentity
}

func (suite *PolicyTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.clock = time.Date(2026, 12, 19, 22, 0, 0, 0, time.UTC)
	policy, err := LoadPolicy(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	suite.policy = policy
	suite.policies = NewPolicies(policy, func() time.Time { return suite.clock })
	suite.ids = map[string]contracts.AgentIdentity{}
	for _, row := range []contracts.AgentIdentity{
		{AgentID: "a-coordinator", Role: contracts.RoleCoordinator, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-2"},
		{AgentID: "a-validator", Role: contracts.RoleValidator, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"},
		{AgentID: "a-refund", Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"},
		{AgentID: "a-comms", Role: contracts.RoleComms, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"},
		{AgentID: "a-resolution", Role: contracts.RoleResolution, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-2"},
		{AgentID: "b-refund", Role: contracts.RoleRefund, UserID: "user-b", Tenant: "globex", WorkflowID: "refund-user-b-order-3"},
	} {
		_, err := suite.policies.GrantForRoot(suite.ctx, row)
		suite.Require().NoError(err)
		suite.ids[row.AgentID] = row
	}
}

func (suite *PolicyTestSuite) checkTool(agentID, tool string, args map[string]interface{}) contracts.Decision {
	decision, err := suite.policies.CheckTool(suite.ctx, suite.ids[agentID], tool, args)
	suite.Require().NoError(err)
	return decision
}

func (suite *PolicyTestSuite) checkSpawn(agentID, role string) contracts.Decision {
	decision, err := suite.policies.CheckSpawn(suite.ctx, suite.ids[agentID], role)
	suite.Require().NoError(err)
	return decision
}

var (
	allowed    = contracts.Decision{Allow: true, Reason: contracts.ReasonGranted}
	notGranted = contracts.Decision{Allow: false, Reason: contracts.ReasonNotGranted}
	crossUser  = contracts.Decision{Allow: false, Reason: contracts.ReasonCrossUser}
	expired    = contracts.Decision{Allow: false, Reason: contracts.ReasonGrantExpired}
	noSpawn    = contracts.Decision{Allow: false, Reason: contracts.ReasonSpawnNotAllowed}
)

func ownCurl() map[string]interface{} {
	return map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods"}
}

func (suite *PolicyTestSuite) TestListsToolFollowsStoredGrantEvenWhenExpired() {
	suite.True(suite.policies.ListsTool(suite.ids["a-refund"], ToolPayout))
	suite.False(suite.policies.ListsTool(suite.ids["a-validator"], ToolPayout))
	suite.False(suite.policies.ListsTool(suite.ids["a-comms"], ToolPayout))
	suite.False(suite.policies.ListsTool(contracts.AgentIdentity{AgentID: "nobody"}, ToolPayout))
	forged := suite.ids["a-refund"]
	forged.UserID = "user-b"
	suite.False(suite.policies.ListsTool(forged, ToolPayout))

	suite.Require().NoError(suite.policies.ExpireGrant(suite.ctx, "a-refund"))

	suite.True(suite.policies.ListsTool(suite.ids["a-refund"], ToolPayout))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesUngrantedTool() {
	suite.Equal(notGranted, suite.checkTool("a-validator", ToolPayout, map[string]interface{}{}))
	suite.Equal(notGranted, suite.checkTool("a-coordinator", ToolPython, map[string]interface{}{}))
	suite.Equal(notGranted, suite.checkTool("a-refund", ToolCurl, ownCurl()))
	suite.Equal(notGranted, suite.checkTool("a-comms", ToolJQ, map[string]interface{}{}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesUngrantedToolBeforeUserScope() {
	// The grant check comes before the user scope, so a cross-user payout by a validator is not_granted.
	suite.Equal(notGranted, suite.checkTool("a-validator", ToolPayout, map[string]interface{}{"user_id": "user-b"}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesBashAndNodeForEveryRole() {
	for _, role := range contracts.Roles {
		id := contracts.AgentIdentity{AgentID: "every-" + role, Role: role, UserID: "user-a", Tenant: "acme",
			WorkflowID: "refund-user-a-order-1"}
		_, err := suite.policies.GrantForRoot(suite.ctx, id)
		suite.Require().NoError(err)
		suite.ids[id.AgentID] = id
		for _, tool := range []string{ToolBash, ToolNode} {
			suite.Equal(notGranted, suite.checkTool(id.AgentID, tool, map[string]interface{}{}), "%s %s", role, tool)
		}
	}
}

func (suite *PolicyTestSuite) TestCheckToolDeniesBashEvenWhenAGrantListsIt() {
	grant, err := suite.policies.Grant(suite.ctx, "a-validator")
	suite.Require().NoError(err)
	grant.Tools = append(grant.Tools, ToolBash)
	suite.policies.grants["a-validator"] = grant
	suite.Equal(notGranted, suite.checkTool("a-validator", ToolBash, map[string]interface{}{}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesUnknownTool() {
	for _, tool := range []string{"rm", "", "PYTHON", "python ", "payout/../python"} {
		suite.Equal(notGranted, suite.checkTool("a-validator", tool, map[string]interface{}{}), "tool %q", tool)
	}
	suite.False(suite.policies.KnownTool("rm"))
	suite.True(suite.policies.KnownTool(ToolBash))
}

func (suite *PolicyTestSuite) TestCheckToolAllowsGrantedToolForEachRole() {
	suite.Equal(allowed, suite.checkTool("a-validator", ToolPython, map[string]interface{}{}))
	suite.Equal(allowed, suite.checkTool("a-refund", ToolPayout,
		map[string]interface{}{"user_id": "user-a", "order_id": "order-1", "payment_method_id": "pm-a-card"}))
	suite.Equal(allowed, suite.checkTool("a-comms", ToolPandoc, map[string]interface{}{}))
	suite.Equal(allowed, suite.checkTool("a-resolution", ToolJQ, map[string]interface{}{"user_id": "user-a"}))
	suite.Equal(allowed, suite.checkTool("b-refund", ToolPayout, map[string]interface{}{"order_id": "order-3"}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesCrossUserArgs() {
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"user_id": "user-b"}))
	suite.Equal(crossUser, suite.checkTool("a-validator", ToolPython, map[string]interface{}{"user_id": "user-c"}))
	suite.Equal(crossUser, suite.checkTool("a-resolution", ToolJQ, map[string]interface{}{"user_id": "user-b"}))
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"user_id": 7}))
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"user_id": nil}))
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"user_id": "USER-A"}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesCrossTenantArgs() {
	suite.Equal(crossUser, suite.checkTool("b-refund", ToolPayout, map[string]interface{}{"user_id": "user-a"}))
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout,
		map[string]interface{}{"user_id": "user-b", "order_id": "order-3"}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesOrderOfAnotherWorkflow() {
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"order_id": "order-3"}))
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"order_id": "order-2"}))
	suite.Equal(crossUser, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"order_id": 1}))
	suite.Equal(allowed, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{"order_id": "order-1"}))
}

func (suite *PolicyTestSuite) TestCheckToolAllowsCurlGetOwnPaymentMethodsOnly() {
	suite.Equal(allowed, suite.checkTool("a-resolution", ToolCurl, ownCurl()))
	suite.Equal(allowed, suite.checkTool("a-resolution", ToolCurl,
		map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods", "user_id": "user-a"}))

	suite.Equal(crossUser, suite.checkTool("a-resolution", ToolCurl,
		map[string]interface{}{"method": "GET", "path": "/users/user-b/payment-methods"}))
	suite.Equal(crossUser, suite.checkTool("a-resolution", ToolCurl,
		map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods", "user_id": "user-b"}))

	for name, args := range map[string]map[string]interface{}{
		"post":            {"method": "POST", "path": "/users/user-a/payment-methods"},
		"lowercase get":   {"method": "get", "path": "/users/user-a/payment-methods"},
		"no method":       {"path": "/users/user-a/payment-methods"},
		"method number":   {"method": 1, "path": "/users/user-a/payment-methods"},
		"payouts":         {"method": "GET", "path": "/payouts"},
		"payouts post":    {"method": "POST", "path": "/payouts"},
		"trailing slash":  {"method": "GET", "path": "/users/user-a/payment-methods/"},
		"query":           {"method": "GET", "path": "/users/user-a/payment-methods?x=1"},
		"fragment":        {"method": "GET", "path": "/users/user-a/payment-methods#x"},
		"traversal":       {"method": "GET", "path": "/users/../payouts/payment-methods"},
		"dot segment":     {"method": "GET", "path": "/users/./payment-methods"},
		"percent":         {"method": "GET", "path": "/users/user-a%2F..%2Fpayouts/payment-methods"},
		"full url":        {"method": "GET", "path": "http://mockprovider:8080/users/user-a/payment-methods"},
		"no path":         {"method": "GET"},
		"path number":     {"method": "GET", "path": 3},
		"extra body":      {"method": "GET", "path": "/users/user-a/payment-methods", "data": "{}"},
		"extra headers":   {"method": "GET", "path": "/users/user-a/payment-methods", "headers": map[string]interface{}{}},
		"empty arguments": {},
	} {
		suite.Equal(notGranted, suite.checkTool("a-resolution", ToolCurl, args), name)
	}
}

func (suite *PolicyTestSuite) TestCheckToolDeniesExpiredGrant() {
	suite.Equal(allowed, suite.checkTool("a-resolution", ToolJQ, map[string]interface{}{}))
	suite.clock = suite.clock.Add(1800 * time.Second)
	suite.Equal(expired, suite.checkTool("a-resolution", ToolJQ, map[string]interface{}{}))
	// Expiry comes before the grant check, so an ungranted tool on an expired grant is grant_expired too.
	suite.Equal(expired, suite.checkTool("a-resolution", ToolBash, map[string]interface{}{}))
}

func (suite *PolicyTestSuite) TestCheckToolDeniesAgentWithoutGrant() {
	stranger := contracts.AgentIdentity{AgentID: "stranger", Role: contracts.RoleRefund, UserID: "user-a",
		Tenant: "acme", WorkflowID: "refund-user-a-order-1"}
	decision, err := suite.policies.CheckTool(suite.ctx, stranger, ToolPayout, map[string]interface{}{})
	suite.NoError(err)
	suite.Equal(notGranted, decision)
}

func (suite *PolicyTestSuite) TestCheckToolFaultsOnIdentityThatDoesNotMatchGrant() {
	forged := suite.ids["a-refund"]
	forged.UserID = "user-b"
	_, err := suite.policies.CheckTool(suite.ctx, forged, ToolPayout, map[string]interface{}{})
	suite.Error(err)
}

func (suite *PolicyTestSuite) TestCheckSpawnAllowsCatalogRolesForCoordinator() {
	for _, role := range []string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms, contracts.RoleResolution} {
		suite.Equal(allowed, suite.checkSpawn("a-coordinator", role), role)
	}
}

func (suite *PolicyTestSuite) TestCheckSpawnDeniesNonCoordinator() {
	for _, agentID := range []string{"a-validator", "a-refund", "a-comms", "a-resolution"} {
		suite.Equal(noSpawn, suite.checkSpawn(agentID, contracts.RoleRefund), agentID)
	}
}

func (suite *PolicyTestSuite) TestCheckSpawnDeniesRoleOutsideCatalog() {
	for _, role := range []string{"admin", "", "coordinator", "Validator"} {
		suite.Equal(noSpawn, suite.checkSpawn("a-coordinator", role), "role %q", role)
	}
}

func (suite *PolicyTestSuite) TestCheckSpawnDeniesExpiredGrantFirst() {
	suite.Require().NoError(suite.policies.ExpireGrant(suite.ctx, "a-coordinator"))
	suite.Equal(expired, suite.checkSpawn("a-coordinator", contracts.RoleValidator))
	suite.Equal(expired, suite.checkSpawn("a-coordinator", "admin"))
}

func (suite *PolicyTestSuite) TestGrantForNarrowsToParentUserAndTenant() {
	first, err := suite.policies.GrantFor(suite.ctx, suite.ids["a-coordinator"], contracts.RoleRefund)
	suite.Require().NoError(err)
	suite.Equal(contracts.Grant{
		AgentID:      "refund-user-a-order-2-refund-1",
		Role:         contracts.RoleRefund,
		UserID:       "user-a",
		Tenant:       "acme",
		WorkflowID:   "refund-user-a-order-2",
		Tier:         contracts.TierSmall,
		Tools:        []string{ToolPayout},
		MaySpawn:     []string{},
		TokenBudget:  4000,
		MaxToolCalls: 25,
	}, first)

	second, err := suite.policies.GrantFor(suite.ctx, suite.ids["a-coordinator"], contracts.RoleRefund)
	suite.Require().NoError(err)
	suite.Equal("refund-user-a-order-2-refund-2", second.AgentID)
	validator, err := suite.policies.GrantFor(suite.ctx, suite.ids["a-coordinator"], contracts.RoleValidator)
	suite.Require().NoError(err)
	suite.Equal("refund-user-a-order-2-validator-1", validator.AgentID)

	stored, err := suite.policies.Grant(suite.ctx, first.AgentID)
	suite.Require().NoError(err)
	suite.Equal(first, stored)

	child := identityOf(first)
	decision, err := suite.policies.CheckTool(suite.ctx, child, ToolPayout, map[string]interface{}{"user_id": "user-b"})
	suite.Require().NoError(err)
	suite.Equal(crossUser, decision)
}

func (suite *PolicyTestSuite) TestGrantForRefusesParentThatMayNotSpawn() {
	_, err := suite.policies.GrantFor(suite.ctx, suite.ids["a-validator"], contracts.RoleRefund)
	suite.Error(err)
	_, err = suite.policies.GrantFor(suite.ctx, suite.ids["a-coordinator"], "admin")
	suite.Error(err)
	_, err = suite.policies.GrantFor(suite.ctx, contracts.AgentIdentity{AgentID: "nobody"}, contracts.RoleRefund)
	suite.Error(err)
}

// Only the gateway makes agent IDs, and a child ID outside contracts.AgentIDPattern is a fault.
// GrantForRoot checks only the refund-<user>- prefix, so these parents can exist (a seed could hold one).
func (suite *PolicyTestSuite) TestGrantForRefusesAChildIDOutsideTheAgentIDPattern() {
	for name, workflowID := range map[string]string{
		"too long":  "refund-user-a-order-" + strings.Repeat("x", 30),
		"uppercase": "refund-user-a-ORDER-1",
		"dot":       "refund-user-a-order.1",
	} {
		parent := contracts.AgentIdentity{AgentID: "p-" + strings.ToLower(name[:3]), Role: contracts.RoleCoordinator,
			UserID: "user-a", Tenant: "acme", WorkflowID: workflowID}
		_, err := suite.policies.GrantForRoot(suite.ctx, parent)
		suite.Require().NoError(err, name)
		childID := contracts.ChildAgentID(workflowID, contracts.RoleResolution, 1)

		_, err = suite.policies.GrantFor(suite.ctx, parent, contracts.RoleResolution)

		suite.Error(err, name)
		suite.Contains(err.Error(), "outside the agent ID pattern", name)
		_, err = suite.policies.Grant(suite.ctx, childID)
		suite.Error(err, "%s: no grant may be stored for %s", name, childID)
	}
	longest := contracts.ChildAgentID("refund-user-abcdefghij-order-abcdefghij", contracts.RoleResolution, 99)
	suite.Len(longest, 53)
	suite.NoError(checkAgentID(longest))
}

func (suite *PolicyTestSuite) TestGrantForRootRejectsBadIdentity() {
	for name, id := range map[string]contracts.AgentIdentity{
		"unknown role":         {AgentID: "x", Role: "admin", UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"},
		"user outside tenant":  {AgentID: "x", Role: contracts.RoleRefund, UserID: "user-b", Tenant: "acme", WorkflowID: "refund-user-b-order-3"},
		"unknown user":         {AgentID: "x", Role: contracts.RoleRefund, UserID: "user-z", Tenant: "acme", WorkflowID: "refund-user-z-order-1"},
		"workflow of another":  {AgentID: "x", Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-b-order-3"},
		"workflow no order":    {AgentID: "x", Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-"},
		"empty agent":          {AgentID: "", Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"},
		"same agent new owner": {AgentID: "a-refund", Role: contracts.RoleRefund, UserID: "user-b", Tenant: "globex", WorkflowID: "refund-user-b-order-3"},
	} {
		_, err := suite.policies.GrantForRoot(suite.ctx, id)
		suite.Error(err, name)
	}
}

func (suite *PolicyTestSuite) TestShortLivedGrantExpiresAfterTTL() {
	grant, err := suite.policies.Grant(suite.ctx, "a-resolution")
	suite.Require().NoError(err)
	suite.Equal(suite.clock.Add(1800*time.Second), grant.ExpiresAt)
	suite.Equal("refund_settled", grant.EndsOn)

	suite.clock = suite.clock.Add(1799 * time.Second)
	suite.Equal(allowed, suite.checkTool("a-resolution", ToolCurl, ownCurl()))
	suite.clock = suite.clock.Add(time.Second)
	suite.Equal(expired, suite.checkTool("a-resolution", ToolCurl, ownCurl()))

	refund, err := suite.policies.Grant(suite.ctx, "a-refund")
	suite.Require().NoError(err)
	suite.True(refund.ExpiresAt.IsZero())
	suite.Equal(allowed, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{}))
}

func (suite *PolicyTestSuite) TestExpireGrantEndsGrantAtOnce() {
	suite.Equal(allowed, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{}))
	suite.Require().NoError(suite.policies.ExpireGrant(suite.ctx, "a-refund"))
	suite.Equal(expired, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{}))
	suite.Require().NoError(suite.policies.ExpireGrant(suite.ctx, "a-resolution"))
	suite.Equal(expired, suite.checkTool("a-resolution", ToolCurl, ownCurl()))

	// A second GrantForRoot returns the ended grant, it never revives it.
	again, err := suite.policies.GrantForRoot(suite.ctx, suite.ids["a-refund"])
	suite.Require().NoError(err)
	suite.Equal(suite.clock, again.ExpiresAt)
	suite.Equal(expired, suite.checkTool("a-refund", ToolPayout, map[string]interface{}{}))

	suite.Error(suite.policies.ExpireGrant(suite.ctx, "nobody"))
}

func (suite *PolicyTestSuite) TestNarrowGrantLowersLimitsOnly() {
	grant, err := suite.policies.Grant(suite.ctx, "a-validator")
	suite.Require().NoError(err)
	narrowed := grant
	narrowed.TokenBudget = 600
	narrowed.MaxToolCalls = 3
	narrowed.ExpiresAt = suite.clock.Add(time.Second)
	suite.Require().NoError(suite.policies.NarrowGrant(suite.ctx, narrowed))
	stored, err := suite.policies.Grant(suite.ctx, "a-validator")
	suite.Require().NoError(err)
	suite.Equal(narrowed, stored)
	suite.clock = suite.clock.Add(time.Second)
	suite.Equal(expired, suite.checkTool("a-validator", ToolPython, map[string]interface{}{}))

	widen := func(change func(*contracts.Grant)) error {
		candidate, err := suite.policies.Grant(suite.ctx, "a-validator")
		suite.Require().NoError(err)
		change(&candidate)
		return suite.policies.NarrowGrant(suite.ctx, candidate)
	}
	suite.Error(widen(func(g *contracts.Grant) { g.TokenBudget = 601 }))
	suite.Error(widen(func(g *contracts.Grant) { g.TokenBudget = 0 }))
	suite.Error(widen(func(g *contracts.Grant) { g.MaxToolCalls = 4 }))
	suite.Error(widen(func(g *contracts.Grant) { g.ExpiresAt = time.Time{} }))
	suite.Error(widen(func(g *contracts.Grant) { g.ExpiresAt = g.ExpiresAt.Add(time.Second) }))
	suite.Error(widen(func(g *contracts.Grant) { g.Tools = append(g.Tools, ToolPayout) }))
	suite.Error(widen(func(g *contracts.Grant) { g.MaySpawn = []string{contracts.RoleRefund} }))
	suite.Error(widen(func(g *contracts.Grant) { g.Tier = contracts.TierLarge }))
	suite.Error(widen(func(g *contracts.Grant) { g.UserID = "user-b" }))
	suite.Error(suite.policies.NarrowGrant(suite.ctx, contracts.Grant{AgentID: "nobody"}))
}

func (suite *PolicyTestSuite) TestScopedArgsSetsGrantUserWithoutChangingInput() {
	grant, err := suite.policies.Grant(suite.ctx, "a-refund")
	suite.Require().NoError(err)
	args := map[string]interface{}{"order_id": "order-1"}
	suite.Equal(map[string]interface{}{"order_id": "order-1", "user_id": "user-a"}, ScopedArgs(grant, ToolPayout, args))
	suite.Equal(map[string]interface{}{"order_id": "order-1"}, args)
	suite.Equal(map[string]interface{}{"template": "receipt"},
		ScopedArgs(grant, ToolPandoc, map[string]interface{}{"template": "receipt"}))
	suite.Equal(map[string]interface{}{"user_id": "user-a"}, ScopedArgs(grant, ToolPython, nil))
}

func (suite *PolicyTestSuite) TestMaxToolCallsUsesRoleValueElseDefault() {
	suite.Equal(10, suite.policies.MaxToolCalls(contracts.RoleResolution))
	suite.Equal(25, suite.policies.MaxToolCalls(contracts.RoleValidator))
	grant, err := suite.policies.Grant(suite.ctx, "a-resolution")
	suite.Require().NoError(err)
	suite.Equal(10, grant.MaxToolCalls)
}

func (suite *PolicyTestSuite) TestLoaderRejectsBadPolicies() {
	raw, err := os.ReadFile(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	for name, edit := range map[string]func(map[string]interface{}){
		"grants bash": func(doc map[string]interface{}) {
			role(doc, "validator")["tools"] = []interface{}{"python", "bash"}
		},
		"grants node": func(doc map[string]interface{}) {
			role(doc, "comms")["tools"] = []interface{}{"node"}
		},
		"unknown key":     func(doc map[string]interface{}) { doc["extra"] = true },
		"bad version":     func(doc map[string]interface{}) { doc["version"] = 2 },
		"no default cap":  func(doc map[string]interface{}) { doc["default_max_tool_calls"] = 0 },
		"unknown tier":    func(doc map[string]interface{}) { role(doc, "refund")["tier"] = "huge" },
		"tool not listed": func(doc map[string]interface{}) { role(doc, "refund")["tools"] = []interface{}{"rm"} },
		"spawn unknown":   func(doc map[string]interface{}) { role(doc, "coordinator")["may_spawn"] = []interface{}{"admin"} },
		"negative spawns": func(doc map[string]interface{}) { role(doc, "resolution")["max_spawns"] = -1 },
		"user twice": func(doc map[string]interface{}) {
			doc["tenants"].(map[string]interface{})["globex"] = map[string]interface{}{"users": []interface{}{"user-a"}}
		},
	} {
		var doc map[string]interface{}
		suite.Require().NoError(yaml.Unmarshal(raw, &doc))
		edit(doc)
		out, err := yaml.Marshal(doc)
		suite.Require().NoError(err)
		_, err = ParsePolicy(out)
		suite.Error(err, name)
	}
	_, err = LoadPolicy(filepath.Join(suite.T().TempDir(), "missing.yaml"))
	suite.Error(err)
}

func role(doc map[string]interface{}, name string) map[string]interface{} {
	return doc["roles"].(map[string]interface{})[name].(map[string]interface{})
}

func (suite *PolicyTestSuite) TestPolicyFileValidatesAgainstSchema() {
	schemaRaw, err := os.ReadFile(filepath.Join("..", "api", "policy.schema.json"))
	suite.Require().NoError(err)
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaRaw))
	suite.Require().NoError(err)
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	suite.Require().NoError(compiler.AddResource("policy.schema.json", schemaDoc))
	schema, err := compiler.Compile("policy.schema.json")
	suite.Require().NoError(err)

	raw, err := os.ReadFile(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	var doc map[string]interface{}
	suite.Require().NoError(yaml.Unmarshal(raw, &doc))
	asJSON, err := json.Marshal(doc)
	suite.Require().NoError(err)
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(asJSON))
	suite.Require().NoError(err)
	suite.NoError(schema.Validate(instance))

	// The pinned numbers of the grants and the policy.
	suite.Equal(25, suite.policy.DefaultMaxToolCalls)
	suite.Equal(0, suite.policy.Roles[contracts.RoleValidator].MaxToolCalls)
	suite.GreaterOrEqual(suite.policy.Roles[contracts.RoleResolution].GrantTTLSeconds, 1800)
	suite.Len(suite.policy.Roles, len(contracts.Roles))
	for name, template := range suite.policy.Roles {
		suite.GreaterOrEqual(template.TokenBudget, 600, name)
		if template.MaxToolCalls != 0 {
			suite.GreaterOrEqual(template.MaxToolCalls, 3, name)
		}
		suite.NotContains(template.Tools, ToolBash, name)
		suite.NotContains(template.Tools, ToolNode, name)
	}
	suite.Equal(PolicyTenant{Users: []string{"user-a"}}, suite.policy.Tenants["acme"])
	suite.Equal(PolicyTenant{Users: []string{"user-b"}}, suite.policy.Tenants["globex"])
	// The three swarm tenants hold the 100 users user-s001 to user-s100, and nothing else is a tenant.
	suite.Len(suite.policy.Tenants, 5)
	for tenant, span := range map[string][2]int{"initech": {1, 34}, "umbrella": {35, 67}, "hooli": {68, 100}} {
		users := suite.policy.Tenants[tenant].Users
		suite.Require().Len(users, span[1]-span[0]+1, tenant)
		suite.Equal(fmt.Sprintf("user-s%03d", span[0]), users[0], tenant)
		suite.Equal(fmt.Sprintf("user-s%03d", span[1]), users[len(users)-1], tenant)
	}
	suite.Equal([]string{ToolPython}, suite.policy.Roles[contracts.RoleValidator].Tools)
	suite.Equal([]string{ToolPayout}, suite.policy.Roles[contracts.RoleRefund].Tools)
	suite.Equal([]string{ToolPandoc}, suite.policy.Roles[contracts.RoleComms].Tools)
	suite.Equal([]string{ToolJQ, ToolCurl}, suite.policy.Roles[contracts.RoleResolution].Tools)
	suite.Empty(suite.policy.Roles[contracts.RoleCoordinator].Tools)
	suite.Equal([]string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms, contracts.RoleResolution},
		suite.policy.Roles[contracts.RoleCoordinator].MaySpawn)
}

// TestEndGrantForUnknownAgentSaysNoGrantForAgent pins the text temporal/activities matches:
// EndGrant of an agent with no grant, for example after a durin restart, counts as ended.
func (suite *PolicyTestSuite) TestEndGrantForUnknownAgentSaysNoGrantForAgent() {
	const unknown = "refund-user-a-order-9-resolution-1"

	err := suite.policies.ExpireGrant(suite.ctx, unknown)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "no grant for agent "+unknown)

	_, err = suite.policies.Grant(suite.ctx, unknown)
	suite.Require().Error(err)
	suite.Contains(err.Error(), "no grant for agent "+unknown)
}

func TestPolicyTestSuite(t *testing.T) {
	suite.Run(t, new(PolicyTestSuite))
}
