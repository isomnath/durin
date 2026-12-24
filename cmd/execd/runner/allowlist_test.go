package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type AllowlistTestSuite struct {
	suite.Suite
	base  string
	table map[string]Tool
}

func (suite *AllowlistTestSuite) SetupTest() {
	loadTestLog(suite.T())
	suite.base = realTempDir(suite.T())
	suite.table = Tools(ToolOptions{MockProviderURL: testBaseURL, MaxTimeSeconds: 8})
}

func (suite *AllowlistTestSuite) service(kind string) *Service {
	allowlist, err := NewAllowlist(kind, suite.table)
	suite.Require().NoError(err)
	return NewService(allowlist, NewWorkDirs(suite.base), NewProcess(testTimeout, testLimit))
}

func (suite *AllowlistTestSuite) assertRefusedWithNothingCreated(kind, tool string) {
	result, err := suite.service(kind).Run(context.Background(), contracts.ExecRequest{
		AgentID: "exec-fixture-a", Tool: tool, Args: map[string]interface{}{}}, testKey)

	suite.Require().NoError(err, kind+" "+tool)
	suite.Equal(contracts.ExecResult{Error: contracts.ExecErrorCommandNotAllowed, ExitCode: -1}, result, kind+" "+tool)
	_, statErr := os.Stat(filepath.Join(suite.base, "exec-fixture-a"))
	suite.True(os.IsNotExist(statErr), "no folder for a refused tool: "+kind+" "+tool)
}

func (suite *AllowlistTestSuite) TestEachKindAllowsExactlyItsTools() {
	expected := map[string][]string{
		KindScripts: {ToolPython},
		KindCLI:     {ToolJQ, ToolPandoc},
		KindEgress:  {ToolCurl},
	}
	suite.Equal([]string{KindCLI, KindEgress, KindScripts}, Kinds())
	for kind, tools := range expected {
		allowlist, err := NewAllowlist(kind, suite.table)

		suite.Require().NoError(err)
		suite.Equal(kind, allowlist.Kind())
		suite.Equal(tools, allowlist.Names(), kind)
	}
}

func (suite *AllowlistTestSuite) TestBashAndNodeAreRefusedOnEveryKind() {
	for _, kind := range Kinds() {
		for _, tool := range []string{"bash", "node"} {
			suite.assertRefusedWithNothingCreated(kind, tool)
		}
	}
}

func (suite *AllowlistTestSuite) TestUnknownToolIsCommandNotAllowed() {
	for _, kind := range Kinds() {
		for _, tool := range []string{"sh", "rm", "python3", "/usr/bin/python3", "JQ", "curl ", "payout"} {
			suite.assertRefusedWithNothingCreated(kind, tool)
		}
	}
}

func (suite *AllowlistTestSuite) TestToolOfAnotherKindIsCommandNotAllowed() {
	all := []string{ToolPython, ToolJQ, ToolPandoc, ToolCurl}
	for _, kind := range Kinds() {
		own, err := KindTools(kind)
		suite.Require().NoError(err)
		for _, tool := range all {
			if contains(own, tool) {
				continue
			}
			suite.assertRefusedWithNothingCreated(kind, tool)
		}
	}
}

func (suite *AllowlistTestSuite) TestArgvStartsWithAnAbsoluteToolPathNeverAShell() {
	workdir := "/work/exec-fixture-a"
	expected := map[string][]string{
		ToolPython: {"/usr/bin/python3", "-I", "/opt/durin/scripts/order_lookup.py"},
		ToolJQ:     {"/usr/local/bin/jq", "-c", "--from-file", "/work/exec-fixture-a/filter.jq"},
		ToolPandoc: {"/usr/local/bin/pandoc", "/work/exec-fixture-a/receipt.html", "-f", "html", "-o",
			"/work/exec-fixture-a/receipt.pdf", "--pdf-engine=/usr/local/bin/typst", "--sandbox", "--data-dir=/opt/durin/empty"},
		ToolCurl: {"/usr/local/bin/curl", "-q", "--config", "-"},
	}
	shells := []string{"sh", "bash", "dash", "zsh", "ash", "ksh", "busybox", "env"}
	suite.Len(suite.table, len(expected))
	for name, tool := range suite.table {
		argv := tool.Argv(workdir)

		suite.Equal(expected[name], argv, name)
		suite.True(filepath.IsAbs(argv[0]), name)
		suite.False(contains(shells, filepath.Base(argv[0])), name)
		suite.False(contains(argv, "-c") && name != ToolJQ, name)
	}
}

func (suite *AllowlistTestSuite) TestUnknownKindFailsBoot() {
	for _, kind := range []string{"", "exec-shell", "EXEC-CLI", "exec-cli "} {
		allowlist, err := NewAllowlist(kind, suite.table)

		suite.Nil(allowlist, kind)
		suite.ErrorContains(err, "unknown executor kind", kind)
	}
	_, err := NewAllowlist(KindCLI, map[string]Tool{ToolJQ: suite.table[ToolJQ]})
	suite.ErrorContains(err, `tool table has no "pandoc"`)
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func TestAllowlistTestSuite(t *testing.T) {
	suite.Run(t, new(AllowlistTestSuite))
}
