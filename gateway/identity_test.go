package gateway

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const (
	validatorSA = "system:serviceaccount:durin-agents:agent-gateway-fixture-validator"
	refundSA    = "system:serviceaccount:durin-agents:agent-gateway-fixture-refund"
)

type VerifierTestSuite struct {
	suite.Suite
	ctx      context.Context
	reviewer *MockTokenReviewer
	registry *Registry
	verifier *Verifier
	identity contracts.AgentIdentity
}

func (suite *VerifierTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.reviewer = &MockTokenReviewer{}
	suite.registry = NewRegistry()
	suite.verifier = NewVerifier(suite.reviewer, suite.registry, "durin-agents")
	suite.identity = contracts.AgentIdentity{AgentID: "gateway-fixture-validator", Role: contracts.RoleValidator,
		UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"}
	suite.Require().NoError(suite.registry.Register(suite.ctx, validatorSA, suite.identity))
}

func (suite *VerifierTestSuite) TestVerifyRejectsUnregisteredServiceAccount() {
	suite.reviewer.On("Review", suite.ctx, "token").
		Return("system:serviceaccount:durin-agents:agent-gateway-fixture-unregistered", nil)

	_, err := suite.verifier.Verify(suite.ctx, "token", "")

	suite.ErrorIs(err, errs.ErrUnauthenticated)
}

func (suite *VerifierTestSuite) TestVerifyRejectsOtherNamespace() {
	suite.Require().NoError(suite.registry.Register(suite.ctx, "system:serviceaccount:durin-system:agent-gateway-fixture-validator",
		suite.identity))
	suite.reviewer.On("Review", suite.ctx, "token").
		Return("system:serviceaccount:durin-system:agent-gateway-fixture-validator", nil)

	_, err := suite.verifier.Verify(suite.ctx, "token", "")

	suite.ErrorIs(err, errs.ErrUnauthenticated)
}

func (suite *VerifierTestSuite) TestVerifyRejectsNonServiceAccountUser() {
	suite.reviewer.On("Review", suite.ctx, "token").Return("kubernetes-admin", nil)

	_, err := suite.verifier.Verify(suite.ctx, "token", "")

	suite.ErrorIs(err, errs.ErrUnauthenticated)
}

func (suite *VerifierTestSuite) TestVerifyRejectsPeerMismatch() {
	suite.Require().NoError(suite.registry.Register(suite.ctx, refundSA, contracts.AgentIdentity{AgentID: "gateway-fixture-refund",
		Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"}))
	suite.reviewer.On("Review", suite.ctx, "stolen-refund-token").Return(refundSA, nil)

	_, err := suite.verifier.Verify(suite.ctx, "stolen-refund-token", validatorSA)

	suite.ErrorIs(err, errs.ErrUnauthenticated)
}

func (suite *VerifierTestSuite) TestVerifyAcceptsMatchingPeer() {
	suite.reviewer.On("Review", suite.ctx, "token").Return(validatorSA, nil)

	id, err := suite.verifier.Verify(suite.ctx, "token", validatorSA)

	suite.Require().NoError(err)
	suite.Equal(suite.identity, id)
}

func (suite *VerifierTestSuite) TestVerifyAcceptsTokenAloneWhenPeerAbsent() {
	suite.reviewer.On("Review", suite.ctx, "token").Return(validatorSA, nil)

	id, err := suite.verifier.Verify(suite.ctx, "token", "")

	suite.Require().NoError(err)
	suite.Equal(suite.identity, id)
}

func (suite *VerifierTestSuite) TestVerifyFailsClosedWhenTokenReviewFails() {
	suite.reviewer.On("Review", suite.ctx, "token").Return("", errors.New("k8s: API server unreachable"))

	_, err := suite.verifier.Verify(suite.ctx, "token", "")

	suite.ErrorIs(err, errs.ErrUnauthenticated)
}

func (suite *VerifierTestSuite) TestPeerServiceAccountReadsLastElementAddedByDurinSidecar() {
	xfcc := `By=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-refund;URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-refund,` +
		`By=spiffe://cluster.local/ns/durin-system/sa/durin;Hash=abc;Subject="";URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-validator`

	peer, err := PeerServiceAccount(xfcc)

	suite.Require().NoError(err)
	suite.Equal(validatorSA, peer)
}

func (suite *VerifierTestSuite) TestPeerServiceAccountKeepsQuotedCommasAndSemicolons() {
	xfcc := `By=spiffe://cluster.local/ns/durin-system/sa/durin;Hash=abc;Subject="CN=a,O=b;c";` +
		`URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-validator`

	peer, err := PeerServiceAccount(xfcc)

	suite.Require().NoError(err)
	suite.Equal(validatorSA, peer)
}

func (suite *VerifierTestSuite) TestPeerServiceAccountRejectsElementWithoutWorkloadURI() {
	for _, xfcc := range []string{
		`By=spiffe://cluster.local/ns/durin-system/sa/durin;Hash=abc`,
		`By=spiffe://cluster.local/ns/durin-system/sa/durin;URI=spiffe://other.domain/ns/durin-agents/sa/x`,
		`By=spiffe://cluster.local/ns/durin-system/sa/durin;URI=spiffe://cluster.local/ns/durin-agents/x`,
		`URI=spiffe://cluster.local/ns/a/sa/x;URI=spiffe://cluster.local/ns/a/sa/y`,
		`URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-validator,`,
		``,
	} {
		_, err := PeerServiceAccount(xfcc)

		suite.Error(err, xfcc)
	}
}

func (suite *VerifierTestSuite) TestPeerServiceAccountRejectsForgedElementWithUnbalancedQuote() {
	durin := `By=spiffe://cluster.local/ns/durin-system/sa/durin;Hash=abc;Subject="";` +
		`URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-validator`
	for _, forged := range []string{
		`URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-refund;Subject="`,
		`Subject="x;URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-refund`,
		`URI="spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-refund`,
	} {
		peer, err := PeerServiceAccount(forged + "," + durin)

		suite.Error(err, forged)
		suite.Empty(peer, forged)
	}
	_, err := PeerServiceAccount(durin + `;Subject="open`)
	suite.Error(err)
}

func TestVerifierTestSuite(t *testing.T) {
	suite.Run(t, new(VerifierTestSuite))
}
