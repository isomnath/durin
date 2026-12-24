package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

type WorkDirTestSuite struct {
	suite.Suite
	base     string
	workdirs *WorkDirs
}

func (suite *WorkDirTestSuite) SetupTest() {
	loadTestLog(suite.T())
	suite.base = realTempDir(suite.T())
	suite.workdirs = NewWorkDirs(suite.base)
}

func (suite *WorkDirTestSuite) TestEachAgentGetsItsOwnFolder() {
	allowlist, err := NewAllowlist(KindCLI, tableWithArgv("", map[string]func(string) []string{ToolJQ: fixedArgv("/bin/pwd")}))
	suite.Require().NoError(err)
	service := NewService(allowlist, suite.workdirs, NewProcess(testTimeout, testLimit))

	for _, agentID := range []string{"exec-fixture-a", "exec-fixture-b"} {
		result, err := service.Run(context.Background(), contracts.ExecRequest{AgentID: agentID, Tool: ToolJQ,
			Args: map[string]interface{}{"filter": "."}}, "")

		suite.Require().NoError(err)
		suite.Equal(filepath.Join(suite.base, agentID)+"\n", result.Stdout, agentID)
	}
	entries, err := os.ReadDir(suite.base)
	suite.Require().NoError(err)
	suite.Len(entries, 2)
	a, errA := suite.workdirs.Ensure("exec-fixture-a")
	b, errB := suite.workdirs.Ensure("exec-fixture-b")
	suite.NoError(errA)
	suite.NoError(errB)
	suite.NotEqual(a, b)
}

func (suite *WorkDirTestSuite) TestFolderModeIs0700() {
	old := syscall.Umask(0)
	defer syscall.Umask(old)
	suite.Require().NoError(os.Mkdir(filepath.Join(suite.base, "exec-fixture-old"), 0o755))

	for _, agentID := range []string{"exec-fixture-new", "exec-fixture-old"} {
		dir, err := suite.workdirs.Ensure(agentID)
		suite.Require().NoError(err)
		info, err := os.Stat(dir)

		suite.Require().NoError(err)
		suite.True(info.IsDir())
		suite.Equal(os.FileMode(0o700), info.Mode().Perm(), agentID)
	}
}

func (suite *WorkDirTestSuite) TestSymlinkInPlaceOfAFolderIsRefused() {
	target := realTempDir(suite.T())
	suite.Require().NoError(os.Symlink(target, filepath.Join(suite.base, "exec-fixture-link")))

	_, err := suite.workdirs.Ensure("exec-fixture-link")

	suite.ErrorContains(err, "is not a folder")
}

func (suite *WorkDirTestSuite) TestAgentIDOutsidePatternIsRefusedWithoutCreatingAnything() {
	allowlist, err := NewAllowlist(KindCLI, tableWithArgv("", map[string]func(string) []string{ToolJQ: fixedArgv("/bin/pwd")}))
	suite.Require().NoError(err)
	service := NewService(allowlist, suite.workdirs, NewProcess(testTimeout, testLimit))
	bad := []string{"../exec-fixture", "exec-fixture/..", "EXEC-FIXTURE", "", "-exec-fixture", "exec-fixture a", "exec-fixture/b", ".", "..", "exec-fixture_a",
		"a" + strings.Repeat("b", 63), "/etc"}

	for _, agentID := range bad {
		dir, ensureErr := suite.workdirs.Ensure(agentID)
		result, runErr := service.Run(context.Background(), contracts.ExecRequest{AgentID: agentID, Tool: ToolJQ,
			Args: map[string]interface{}{"filter": "."}}, "")

		suite.Empty(dir, agentID)
		suite.ErrorIs(ensureErr, errs.ErrInvalidAgentID, agentID)
		suite.ErrorIs(runErr, errs.ErrInvalidAgentID, agentID)
		suite.Equal(contracts.ExecResult{}, result, agentID)
	}
	entries, err := os.ReadDir(suite.base)
	suite.Require().NoError(err)
	suite.Empty(entries, "nothing was created for a refused agent_id")
	suite.True(ValidAgentID("a"+strings.Repeat("b", 62)), "63 characters is the maximum")
}

func TestWorkDirTestSuite(t *testing.T) {
	suite.Run(t, new(WorkDirTestSuite))
}
