package agent

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type PromptTestSuite struct {
	suite.Suite
}

func (suite *PromptTestSuite) TestEveryRoleGetsTheSharedPartAndItsOwnInstructions() {
	for _, role := range contracts.Roles {
		prompt := systemPrompt(role)
		suite.True(strings.HasPrefix(prompt, "You are the "+role+" agent of a Durin refund workflow."), role)
		suite.Contains(prompt, "When your work is done, answer without a tool call.", role)
		suite.Require().NotEmpty(roleInstructions[role], role)
		suite.True(strings.HasSuffix(prompt, " "+roleInstructions[role]), role)
	}
}

func (suite *PromptTestSuite) TestRefundAgentIsToldToCallPayoutBeforeItAnswers() {
	prompt := systemPrompt(contracts.RoleRefund)

	suite.Contains(prompt, "You must call the payout tool exactly once before you answer.")
	suite.Contains(prompt, "never finish, without a payout tool result")
}

func (suite *PromptTestSuite) TestCoordinatorIsToldToSpawnTheRefundAgentAgainWhenNoPayoutIsReported() {
	prompt := systemPrompt(contracts.RoleCoordinator)

	suite.Contains(prompt, "If the refund agent reports no payout, spawn the refund agent again.")
	suite.Contains(prompt, "Do not finish before a payout is reported")
}

func (suite *PromptTestSuite) TestEachRoleIsToldOnlyAboutToolsItIsOffered() {
	for _, role := range contracts.Roles {
		specs, ok := toolSpecs(role)
		suite.Require().True(ok, role)
		offered := map[string]bool{}
		for _, spec := range specs {
			offered[spec.Name] = true
		}
		for _, tool := range []string{"python", "payout", "pandoc", "curl", "jq"} {
			if strings.Contains(roleInstructions[role], "the "+tool+" tool") || strings.Contains(roleInstructions[role], tool+" and ") {
				suite.True(offered[tool], "%s is told to use %s, which it is not offered", role, tool)
			}
		}
	}
}

func (suite *PromptTestSuite) TestUnknownRoleGetsTheSharedPartOnly() {
	prompt := systemPrompt("auditor")

	suite.True(strings.HasSuffix(prompt, "When your work is done, answer without a tool call."))
}

func TestPromptTestSuite(t *testing.T) {
	suite.Run(t, new(PromptTestSuite))
}
