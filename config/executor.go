package config

import (
	"log"
	"strconv"
	"strings"
	"time"
)

// Executor keys, flat UPPER_SNAKE so an env var of the same name
// overrides config.yaml. In the cluster execd gets each of them as literal env from
// deploy/k8s/executors.yaml.
const (
	executorKind             = "EXECUTOR_KIND"
	executorWorkDir          = "EXECUTOR_WORK_DIR"
	executorRunTimeoutMS     = "EXECUTOR_RUN_TIMEOUT_MS"
	executorOutputLimitBytes = "EXECUTOR_OUTPUT_LIMIT_BYTES"
	executorMockProviderURL  = "EXECUTOR_MOCKPROVIDER_URL"
	executorReceiptDir       = "EXECUTOR_RECEIPT_DIR"
)

// ExecutorConfig holds the execd keys. Every key is required except EXECUTOR_RECEIPT_DIR. The kind is
// checked against the allowlists when execd builds its dependencies, not here.
type ExecutorConfig struct {
	kind             string
	workDir          string
	runTimeout       time.Duration
	outputLimitBytes int
	mockProviderURL  string
	receiptDir       string
}

var executorConfig *ExecutorConfig

// LoadExecutorConfig loads the execd keys. Call after LoadBaseConfig, which sets up viper. A missing
// required key, a run timeout that is not a positive whole number of milliseconds, or an output limit that is
// not a positive whole number of bytes, panics, so execd fails fast at boot.
func LoadExecutorConfig() {
	executorConfig = &ExecutorConfig{
		kind:             getString(executorKind, true),
		workDir:          getString(executorWorkDir, true),
		runTimeout:       getTimeoutMS(executorRunTimeoutMS),
		outputLimitBytes: getPositiveInt(executorOutputLimitBytes),
		mockProviderURL:  getString(executorMockProviderURL, true),
		receiptDir:       getString(executorReceiptDir, false),
	}
}

// getPositiveInt reads a required positive whole number. viper would read a bad integer as 0, so the
// value is parsed here and anything else panics.
func getPositiveInt(key string) int {
	raw := strings.TrimSpace(getString(key, true))
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		log.Panicf("Invalid value for key %s: want a positive whole number", key)
	}
	return value
}

// Executor returns the loaded execd config, for constructor injection in cmd/execd.
func Executor() *ExecutorConfig {
	return executorConfig
}

// Kind returns EXECUTOR_KIND: exec-scripts, exec-cli or exec-egress.
func (c *ExecutorConfig) Kind() string {
	return c.kind
}

// WorkDir returns EXECUTOR_WORK_DIR, the parent of every agent folder.
func (c *ExecutorConfig) WorkDir() string {
	return c.workDir
}

// RunTimeout returns EXECUTOR_RUN_TIMEOUT_MS, the timeout of one run, as a duration.
func (c *ExecutorConfig) RunTimeout() time.Duration {
	return c.runTimeout
}

// OutputLimitBytes returns EXECUTOR_OUTPUT_LIMIT_BYTES, the cap on each of stdout and stderr.
func (c *ExecutorConfig) OutputLimitBytes() int {
	return c.outputLimitBytes
}

// MockProviderURL returns EXECUTOR_MOCKPROVIDER_URL, the base URL exec-egress sends curl to.
func (c *ExecutorConfig) MockProviderURL() string {
	return c.mockProviderURL
}

// ReceiptDir returns EXECUTOR_RECEIPT_DIR, the folder that gets a copy of every rendered receipt PDF.
// The key is optional. Empty means no copy is kept outside the agent's folder.
func (c *ExecutorConfig) ReceiptDir() string {
	return c.receiptDir
}
