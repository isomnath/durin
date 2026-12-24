package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

type CurlConfigTestSuite struct {
	suite.Suite
	base string
}

func (suite *CurlConfigTestSuite) SetupTest() {
	loadTestLog(suite.T())
	suite.base = realTempDir(suite.T())
}

func (suite *CurlConfigTestSuite) egress(argv func(string) []string) *Service {
	allowlist, err := NewAllowlist(KindEgress, tableWithArgv("", map[string]func(string) []string{ToolCurl: argv}))
	suite.Require().NoError(err)
	return NewService(allowlist, NewWorkDirs(suite.base), NewProcess(testTimeout, testLimit))
}

func curlRequest() contracts.ExecRequest {
	return contracts.ExecRequest{AgentID: "tools-fixture-resolution", Tool: ToolCurl,
		Args: map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods", "user_id": "user-a"}}
}

func (suite *CurlConfigTestSuite) TestKeyGoesOnStdinNeverArgv() {
	var seenArgv []string
	recordArgv := func(workdir string) []string {
		seenArgv = Tools(ToolOptions{MockProviderURL: testBaseURL, MaxTimeSeconds: 8})[ToolCurl].Argv(workdir)
		return []string{"/bin/cat"}
	}

	result, err := suite.egress(recordArgv).Run(context.Background(), curlRequest(), testKey)

	suite.Require().NoError(err)
	suite.Equal([]string{"/usr/local/bin/curl", "-q", "--config", "-"}, seenArgv)
	suite.Equal("-q", seenArgv[1], "curl honours -q, which skips .curlrc, only as the first argument")
	suite.NotContains(strings.Join(seenArgv, " "), testKey)
	suite.Contains(result.Stdout, "header = \"X-API-Key: "+testKey+"\"\n", "cat echoes stdin, so the key was on stdin")
	files, err := os.ReadDir(filepath.Join(suite.base, "tools-fixture-resolution"))
	suite.Require().NoError(err)
	suite.Empty(files, "the key is in no file")
}

func (suite *CurlConfigTestSuite) TestMissingKeyWritesNoHeaderLine() {
	result, err := suite.egress(fixedArgv("/bin/cat")).Run(context.Background(), curlRequest(), "")

	suite.Require().NoError(err)
	suite.True(result.OK)
	suite.NotContains(result.Stdout, "header")
	suite.NotContains(result.Stdout, "X-API-Key")
}

func (suite *CurlConfigTestSuite) TestKeyWithQuoteOrNewlineIsRefused() {
	for _, key := range []string{`canary"key`, "canary\nkey", "canary\rkey", `canary\key`, "canary-key\n"} {
		config, buildErr := CurlConfig(testBaseURL, "/users/user-a/payment-methods", key, 8)
		result, err := suite.egress(fixedArgv("/bin/cat")).Run(context.Background(), curlRequest(), key)

		suite.Empty(config)
		suite.ErrorIs(buildErr, errs.ErrInvalidArgs)
		suite.NotContains(buildErr.Error(), key)
		suite.Require().NoError(err)
		suite.Equal(contracts.ExecResult{Error: contracts.ExecErrorInvalidArgs, ExitCode: -1}, result)
	}
	_, err := os.Stat(filepath.Join(suite.base, "tools-fixture-resolution"))
	suite.True(os.IsNotExist(err), "a refused key never reaches a folder")
}

func (suite *CurlConfigTestSuite) TestURLIsBaseAndPathOnly() {
	withKey, errKey := CurlConfig(testBaseURL+"/", "/users/user-a/payment-methods", testKey, 8)
	withoutKey, errNoKey := CurlConfig(testBaseURL, "/users/user-b/payment-methods", "", 0)

	suite.Require().NoError(errKey)
	suite.Require().NoError(errNoKey)
	suite.Equal("url = \"http://mockprovider.durin-exec.svc.cluster.local:8080/users/user-a/payment-methods\"\n"+
		"header = \"X-API-Key: canary-mockprovider-key-0001\"\n"+
		"silent\nshow-error\nfail-with-body\ngloboff\nproto = \"=http\"\nmax-redirs = 0\nmax-time = 8\n", withKey)
	suite.Equal("url = \"http://mockprovider.durin-exec.svc.cluster.local:8080/users/user-b/payment-methods\"\n"+
		"silent\nshow-error\nfail-with-body\ngloboff\nproto = \"=http\"\nmax-redirs = 0\nmax-time = 1\n", withoutKey)
}

func (suite *CurlConfigTestSuite) TestMaxTimeIsRunTimeoutMinusOneSecondAndAtLeastOne() {
	cases := map[time.Duration]int{
		8000 * time.Millisecond: 7,
		8999 * time.Millisecond: 7,
		2 * time.Second:         1,
		1500 * time.Millisecond: 1,
		500 * time.Millisecond:  1,
		0:                       1,
	}
	for timeout, want := range cases {
		suite.Equal(want, CurlMaxTimeSeconds(timeout), timeout.String())
	}
	config, err := CurlConfig(testBaseURL, "/users/user-a/payment-methods", "", CurlMaxTimeSeconds(8*time.Second))
	suite.Require().NoError(err)
	suite.True(strings.HasSuffix(config, "max-time = 7\n"), "the sample 8000 ms run timeout gives curl 7 s")
}

func TestCurlConfigTestSuite(t *testing.T) {
	suite.Run(t, new(CurlConfigTestSuite))
}
