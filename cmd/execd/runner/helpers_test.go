package runner

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/log"
)

// Shared setup for the runner suites. No suite needs python, jq, pandoc or curl on the host: test
// tables point each tool at /bin/cat, /bin/echo, /bin/pwd, /usr/bin/env, /usr/bin/yes, /bin/sleep or
// /usr/bin/xargs, which exist on macOS and Linux. The one real-jq test skips when the host has no jq.

// lingerHelperArg makes the test binary, re-run as a tool, act as a leader that starts /bin/sleep with
// its stdout and exits at once with the code in the next argument. The sleep keeps the stdout pipe
// open after the leader is gone, which is how a tool's lingering grandchild looks to execd.
const lingerHelperArg = "execd-linger-helper"

func init() {
	if len(os.Args) != 3 || os.Args[1] != lingerHelperArg {
		return
	}
	code, err := strconv.Atoi(os.Args[2])
	if err != nil {
		os.Exit(99)
	}
	child := exec.Command("/bin/sleep", "5")
	child.Stdout = os.Stdout
	if err := child.Start(); err != nil {
		os.Exit(98)
	}
	fmt.Println("leader done")
	os.Exit(code)
}

const (
	testTimeout = 2 * time.Second
	testLimit   = 4096
	testBaseURL = "http://mockprovider.durin-exec.svc.cluster.local:8080"
	testKey     = "canary-mockprovider-key-0001"
)

// loadTestLog loads the base config from env and points log.Log at a buffer.
func loadTestLog(t *testing.T) *bytes.Buffer {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME":                  "exec-cli",
		"APP_VERSION":               "0.0.1",
		"APP_ENVIRONMENT":           "test",
		"APP_LOG_LEVEL":             "info",
		"APP_HEALTH_CHECK_API_PATH": "/ping",
		"APP_API_PORT":              "8080",
		"APP_GATEWAY_PORT":          "8081",
		"APP_METRICS_PORT":          "9090",
	} {
		t.Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	logs := &bytes.Buffer{}
	log.Log.SetOutput(logs)
	return logs
}

// realTempDir returns a temp dir with symlinks resolved, so /bin/pwd output compares equal on macOS.
func realTempDir(t *testing.T) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	return dir
}

// tableWithArgv returns the real tool table with the argv of some tools replaced. Each replacement
// gets the run's folder.
func tableWithArgv(template string, argv map[string]func(workdir string) []string) map[string]Tool {
	table := Tools(ToolOptions{MockProviderURL: testBaseURL, MaxTimeSeconds: 2, ReceiptTemplate: template})
	for name, fn := range argv {
		tool := table[name]
		tool.Argv = fn
		table[name] = tool
	}
	return table
}

func fixedArgv(argv ...string) func(string) []string {
	return func(string) []string { return argv }
}
