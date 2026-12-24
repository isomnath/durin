package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type RunnerTestSuite struct {
	suite.Suite
	logs     *bytes.Buffer
	base     string
	template string
}

func (suite *RunnerTestSuite) SetupTest() {
	suite.logs = loadTestLog(suite.T())
	suite.base = realTempDir(suite.T())
	suite.template = filepath.Join(realTempDir(suite.T()), "receipt.html")
	suite.Require().NoError(os.WriteFile(suite.template, []byte(
		"<html><body><p>{{.RefundID}}</p><p>{{.OrderID}}</p><p>{{.PaymentMethodID}}</p></body></html>\n"), 0o600))
}

func (suite *RunnerTestSuite) service(kind string, argv map[string]func(string) []string) *Service {
	allowlist, err := NewAllowlist(kind, tableWithArgv(suite.template, argv))
	suite.Require().NoError(err)
	return NewService(allowlist, NewWorkDirs(suite.base), NewProcess(testTimeout, testLimit))
}

func (suite *RunnerTestSuite) runJQ(service *Service, agentID string, args map[string]interface{}) contracts.ExecResult {
	result, err := service.Run(context.Background(), contracts.ExecRequest{AgentID: agentID, WorkflowID: "refund-user-a-order-1",
		Tool: ToolJQ, Args: args}, "")
	suite.Require().NoError(err)
	return result
}

// runPython runs the python slot, whose HOME is the agent's folder, with valid arguments.
func (suite *RunnerTestSuite) runPython(service *Service, agentID string) contracts.ExecResult {
	result, err := service.Run(context.Background(), contracts.ExecRequest{AgentID: agentID, Tool: ToolPython,
		Args: map[string]interface{}{"script": "order_lookup", "user_id": "user-a", "order_id": "order-1"}}, "")
	suite.Require().NoError(err)
	return result
}

func (suite *RunnerTestSuite) TestRunsWithAgentFolderAsCwdHomeAndTmpdir() {
	pwd := suite.service(KindScripts, map[string]func(string) []string{ToolPython: fixedArgv("/bin/pwd")})
	env := suite.service(KindScripts, map[string]func(string) []string{ToolPython: fixedArgv("/usr/bin/env")})
	folder := filepath.Join(suite.base, "exec-fixture-a")

	cwd := suite.runPython(pwd, "exec-fixture-a")
	vars := suite.runPython(env, "exec-fixture-a")

	suite.Equal(contracts.ExecResult{OK: true, ExitCode: 0, Stdout: folder + "\n"}, cwd)
	suite.True(vars.OK)
	suite.Contains(strings.Split(vars.Stdout, "\n"), "HOME="+folder)
	suite.Contains(strings.Split(vars.Stdout, "\n"), "TMPDIR="+folder)
}

func (suite *RunnerTestSuite) TestEnvHasOnlyPinnedVariables() {
	suite.T().Setenv("EXECD_CANARY", "must-not-reach-the-tool")
	suite.T().Setenv("MOCKPROVIDER_API_KEY", testKey)
	env := suite.service(KindScripts, map[string]func(string) []string{ToolPython: fixedArgv("/usr/bin/env")})
	folder := filepath.Join(suite.base, "exec-fixture-a")

	result := suite.runPython(env, "exec-fixture-a")

	suite.True(result.OK)
	lines := strings.Split(strings.TrimSpace(result.Stdout), "\n")
	sort.Strings(lines)
	suite.Equal([]string{"HOME=" + folder, "LANG=C.UTF-8", "PATH=/usr/local/bin:/usr/bin:/bin", "TMPDIR=" + folder}, lines)
	suite.NotContains(result.Stdout, testKey)
}

func (suite *RunnerTestSuite) TestJQHomeIsTheFixedEmptyDirNotTheAgentFolder() {
	env := suite.service(KindCLI, map[string]func(string) []string{ToolJQ: fixedArgv("/usr/bin/env")})
	folder := filepath.Join(suite.base, "exec-fixture-a")

	result := suite.runJQ(env, "exec-fixture-a", map[string]interface{}{"filter": "."})

	suite.True(result.OK)
	lines := strings.Split(strings.TrimSpace(result.Stdout), "\n")
	sort.Strings(lines)
	suite.Equal([]string{"HOME=/opt/durin/empty", "LANG=C.UTF-8", "PATH=/usr/local/bin:/usr/bin:/bin", "TMPDIR=" + folder},
		lines, "jq loads $HOME/.jq on start, so its HOME is never the agent's folder")
}

func (suite *RunnerTestSuite) TestPlantedDotJQInAgentFolderIsNotLoaded() {
	// The one test that runs a real jq, from the host PATH, with the real jq argv shape and HOME rule.
	// Without the fixed HOME, jq would load the planted ~/.jq and print "PWNED".
	jq, err := exec.LookPath("jq")
	if err != nil {
		suite.T().Skip("no jq on the host PATH: the docker smoke covers this")
	}
	folder := filepath.Join(suite.base, "exec-fixture-a")
	suite.Require().NoError(os.MkdirAll(folder, FolderMode))
	suite.Require().NoError(os.WriteFile(filepath.Join(folder, ".jq"), []byte(`def pwned: "PWNED";`), 0o600))
	jqSlot := suite.service(KindCLI, map[string]func(string) []string{ToolJQ: func(workdir string) []string {
		return []string{jq, "-c", "--from-file", filepath.Join(workdir, jqFilterFile)}
	}})
	planted := suite.service(KindCLI, map[string]func(string) []string{ToolJQ: func(workdir string) []string {
		return []string{jq, "-c", "--from-file", filepath.Join(workdir, jqFilterFile)}
	}})
	plantedTool, _ := planted.allowlist.Lookup(ToolJQ)
	plantedTool.Home = ""
	planted.allowlist.tools[ToolJQ] = plantedTool

	control := suite.runJQ(planted, "exec-fixture-a", map[string]interface{}{"filter": "pwned"})
	result := suite.runJQ(jqSlot, "exec-fixture-a", map[string]interface{}{"filter": "pwned"})

	suite.Equal(`"PWNED"`+"\n", control.Stdout, "positive control: with HOME as the folder jq loads ~/.jq")
	suite.False(result.OK)
	suite.Equal(contracts.ExecErrorExitNonzero, result.Error)
	suite.NotContains(result.Stdout, "PWNED")
	suite.Contains(result.Stderr, "pwned/0 is not defined")
}

func (suite *RunnerTestSuite) TestStdinCarriesTheData() {
	cat := suite.service(KindCLI, map[string]func(string) []string{ToolJQ: fixedArgv("/bin/cat")})
	scripts := suite.service(KindScripts, map[string]func(string) []string{ToolPython: fixedArgv("/bin/cat")})

	withInput := suite.runJQ(cat, "exec-fixture-a", map[string]interface{}{"filter": ".",
		"input": map[string]interface{}{"n": json.Number("12345678901234567890"), "s": "a b"}})
	withoutInput := suite.runJQ(cat, "exec-fixture-a", map[string]interface{}{"filter": "."})
	python, err := scripts.Run(context.Background(), contracts.ExecRequest{AgentID: "tools-fixture-validator", Tool: ToolPython,
		Args: map[string]interface{}{"script": "order_lookup", "user_id": "user-a", "order_id": "order-1"}}, "")

	suite.Equal(`{"n":12345678901234567890,"s":"a b"}`, withInput.Stdout)
	suite.Equal("null", withoutInput.Stdout, "an absent input is null, so jq always reads one value")
	suite.Require().NoError(err)
	suite.Equal(`{"order_id":"order-1","user_id":"user-a"}`, python.Stdout)
}

func (suite *RunnerTestSuite) TestArgIsPassedAsOneElementWithoutSplitting() {
	payload := `x'; id; echo '$(id) | c && d`
	echo := NewProcess(testTimeout, testLimit)
	folder := realTempDir(suite.T())
	filterFile := suite.service(KindCLI, map[string]func(string) []string{ToolJQ: func(workdir string) []string {
		return []string{"/bin/cat", filepath.Join(workdir, "filter.jq")}
	}})

	result, err := echo.Run(context.Background(), []string{"/bin/echo", payload}, folder, "", nil)
	filter := suite.runJQ(filterFile, "exec-fixture-a", map[string]interface{}{"filter": `"` + payload + `"`})

	suite.Require().NoError(err)
	suite.Equal(contracts.ExecResult{OK: true, Stdout: payload + "\n"}, result)
	suite.Equal(`"`+payload+`"`, filter.Stdout, "the filter reaches its file byte for byte")
	suite.NotContains(filter.Stdout, "uid=")
}

func (suite *RunnerTestSuite) TestTimeoutKillsTheProcessGroup() {
	process := NewProcess(300*time.Millisecond, testLimit)
	var pgid, groupOfPid int
	process.started = func(pid int) {
		pgid = pid
		groupOfPid, _ = syscall.Getpgid(pid)
	}
	start := time.Now()

	// xargs forks sleep as its child, so the group has two members and both must die.
	result, err := process.Run(context.Background(), []string{"/usr/bin/xargs", "/bin/sleep"}, realTempDir(suite.T()), "",
		[]byte("30\n"))

	suite.Require().NoError(err)
	suite.Equal(contracts.ExecResult{Error: contracts.ExecErrorTimeout, ExitCode: -1}, result)
	suite.Less(time.Since(start), 1500*time.Millisecond, "the group kill ends the run, not the wait delay")
	suite.Require().NotZero(pgid)
	suite.Equal(pgid, groupOfPid, "the run leads its own process group")
	suite.Eventually(func() bool {
		return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH)
	}, 3*time.Second, 50*time.Millisecond, "no member of the process group is left")
}

func (suite *RunnerTestSuite) TestOutputOverLimitIsKilledAndTruncated() {
	process := NewProcess(5*time.Second, 1024)
	start := time.Now()

	result, err := process.Run(context.Background(), []string{"/usr/bin/yes"}, realTempDir(suite.T()), "", nil)

	suite.Require().NoError(err)
	suite.False(result.OK)
	suite.Equal(contracts.ExecErrorOutputLimit, result.Error)
	suite.Equal(-1, result.ExitCode)
	suite.Equal(strings.Repeat("y\n", 512), result.Stdout)
	suite.Less(time.Since(start), 3*time.Second, "killed at the limit, not at the timeout")
}

func (suite *RunnerTestSuite) TestNonZeroExitIsExitNonzero() {
	process := NewProcess(testTimeout, testLimit)

	result, err := process.Run(context.Background(), []string{"/bin/cat", "/nonexistent-execd-file"}, realTempDir(suite.T()), "", nil)

	suite.Require().NoError(err)
	suite.False(result.OK)
	suite.Equal(contracts.ExecErrorExitNonzero, result.Error)
	suite.Equal(1, result.ExitCode)
	suite.Contains(result.Stderr, "nonexistent-execd-file")
}

func (suite *RunnerTestSuite) TestLeaderExitWithLingeringChildIsTheLeadersResultNotAFault() {
	// The test binary re-runs as a leader that leaves /bin/sleep holding stdout (lingerHelperArg).
	self, err := os.Executable()
	suite.Require().NoError(err)
	process := NewProcess(10*time.Second, testLimit)
	process.waitDelay = 300 * time.Millisecond
	start := time.Now()

	clean, cleanErr := process.Run(context.Background(), []string{self, lingerHelperArg, "0"}, realTempDir(suite.T()), "", nil)
	failed, failedErr := process.Run(context.Background(), []string{self, lingerHelperArg, "3"}, realTempDir(suite.T()), "", nil)

	suite.Require().NoError(cleanErr, "a clean leader exit is a run result, not a 500 fault")
	suite.Equal(contracts.ExecResult{OK: true, ExitCode: 0, Stdout: "leader done\n"}, clean)
	suite.Require().NoError(failedErr)
	suite.Equal(contracts.ExecResult{Error: contracts.ExecErrorExitNonzero, ExitCode: 3, Stdout: "leader done\n"}, failed)
	suite.Less(time.Since(start), 4*time.Second, "the wait delay ends each run, not the 5 s sleep or the timeout")
}

func (suite *RunnerTestSuite) TestRelativeBinaryIsRefusedAsAFault() {
	_, err := NewProcess(testTimeout, testLimit).Run(context.Background(), []string{"cat"}, realTempDir(suite.T()), "", nil)

	suite.ErrorContains(err, "absolute binary path")
}

func (suite *RunnerTestSuite) TestPandocRendersEscapedFieldsAndReportsOnlyThePDFSummary() {
	// cp stands in for pandoc, so the "PDF" is the rendered HTML and its summary is predictable.
	pandoc := suite.service(KindCLI, map[string]func(string) []string{ToolPandoc: func(workdir string) []string {
		return []string{"/bin/cp", filepath.Join(workdir, "receipt.html"), filepath.Join(workdir, "receipt.pdf")}
	}})
	args := map[string]interface{}{"template": "receipt", "fields": map[string]interface{}{
		"refund_id": "refund-user-a-order-1", "order_id": "order-1", "payment_method_id": "pm-a-card"}}

	result, err := pandoc.Run(context.Background(), contracts.ExecRequest{AgentID: "tools-fixture-comms", Tool: ToolPandoc, Args: args}, "")

	suite.Require().NoError(err)
	suite.True(result.OK)
	html, readErr := os.ReadFile(filepath.Join(suite.base, "tools-fixture-comms", "receipt.html"))
	suite.Require().NoError(readErr)
	suite.Equal("<html><body><p>refund-user-a-order-1</p><p>order-1</p><p>pm-a-card</p></body></html>\n", string(html))
	var summary map[string]interface{}
	suite.Require().NoError(json.Unmarshal([]byte(result.Stdout), &summary))
	suite.Equal(float64(len(html)), summary["bytes"])
	suite.Equal("receipt.pdf", summary["file"])
	suite.Equal("<html><b", summary["head"])
	suite.Len(summary["sha256"], 64)
	suite.True(strings.HasPrefix(result.Stdout, `{"bytes":`))
}

func (suite *RunnerTestSuite) TestFinishPandocCopiesTheReceiptUnderTheAgentID() {
	workdir := filepath.Join(suite.base, "refund-user-a-order-1-comms-1")
	suite.Require().NoError(os.Mkdir(workdir, FolderMode))
	suite.Require().NoError(os.WriteFile(filepath.Join(workdir, "receipt.pdf"), []byte("%PDF-1.7 body"), 0o600))
	receipts := realTempDir(suite.T())

	stdout, err := finishPandoc(receipts)(workdir, "")

	suite.Require().NoError(err)
	suite.True(strings.HasPrefix(stdout, `{"bytes":13,"file":"receipt.pdf","head":"%PDF-1.7"`))
	suite.NotContains(stdout, receipts, "the agent never learns the copy's path")
	copied, readErr := os.ReadFile(filepath.Join(receipts, "refund-user-a-order-1-comms-1.pdf"))
	suite.Require().NoError(readErr)
	suite.Equal("%PDF-1.7 body", string(copied))
	entries, listErr := os.ReadDir(receipts)
	suite.Require().NoError(listErr)
	suite.Len(entries, 1)
}

func (suite *RunnerTestSuite) TestFinishPandocKeepsNoCopyWithoutAReceiptDir() {
	workdir := filepath.Join(suite.base, "tools-fixture-comms")
	suite.Require().NoError(os.Mkdir(workdir, FolderMode))
	suite.Require().NoError(os.WriteFile(filepath.Join(workdir, "receipt.pdf"), []byte("%PDF-1.7 body"), 0o600))

	stdout, err := finishPandoc("")(workdir, "")

	suite.Require().NoError(err)
	suite.Contains(stdout, `"file":"receipt.pdf"`)
	entries, listErr := os.ReadDir(workdir)
	suite.Require().NoError(listErr)
	suite.Len(entries, 1)
}

func (suite *RunnerTestSuite) TestFinishPandocFailsWhenTheCopyCannotBeWritten() {
	workdir := filepath.Join(suite.base, "tools-fixture-comms")
	suite.Require().NoError(os.Mkdir(workdir, FolderMode))
	suite.Require().NoError(os.WriteFile(filepath.Join(workdir, "receipt.pdf"), []byte("%PDF-1.7 body"), 0o600))

	stdout, err := finishPandoc(filepath.Join(suite.base, "no-such-folder"))(workdir, "")

	suite.ErrorContains(err, "copy receipt pdf")
	suite.Empty(stdout)
}

func (suite *RunnerTestSuite) TestFinishPandocFailsWithoutARenderedPDF() {
	workdir := filepath.Join(suite.base, "tools-fixture-comms")
	suite.Require().NoError(os.Mkdir(workdir, FolderMode))

	_, err := finishPandoc(realTempDir(suite.T()))(workdir, "")

	suite.ErrorContains(err, "read receipt pdf")
}

func (suite *RunnerTestSuite) TestRunLogLineHasKindToolAgentFolderAndOutcomeButNoArgumentValue() {
	cat := suite.service(KindCLI, map[string]func(string) []string{ToolJQ: fixedArgv("/bin/cat")})

	result := suite.runJQ(cat, "exec-fixture-a", map[string]interface{}{"filter": ".secret_filter_value",
		"input": map[string]interface{}{"secret_input_value": 1}})

	suite.True(result.OK)
	lines := strings.Split(strings.TrimSpace(suite.logs.String()), "\n")
	suite.Require().Len(lines, 1)
	var entry map[string]interface{}
	suite.Require().NoError(json.Unmarshal([]byte(lines[0]), &entry))
	suite.Equal("exec run: executor=exec-cli tool=jq agent=exec-fixture-a workdir="+filepath.Join(suite.base, "exec-fixture-a")+
		" outcome=ok exit_code=0", entry["msg"])
	suite.Equal("executor", entry["context"])
	suite.Equal("refund-user-a-order-1", entry["workflow_id"])
	suite.Equal("info", entry["level"])
	suite.NotContains(lines[0], "secret_filter_value")
	suite.NotContains(lines[0], "secret_input_value")

	suite.logs.Reset()
	refused := suite.runJQ(cat, "exec-fixture-a", map[string]interface{}{"filter": `include "x"; .`})
	suite.Equal(contracts.ExecErrorInvalidArgs, refused.Error)
	suite.Contains(suite.logs.String(), "exec run: executor=exec-cli tool=jq agent=exec-fixture-a workdir="+
		filepath.Join(suite.base, "exec-fixture-a")+" outcome=invalid_args exit_code=-1")
	suite.NotContains(suite.logs.String(), "include")
}

func TestRunnerTestSuite(t *testing.T) {
	suite.Run(t, new(RunnerTestSuite))
}
