package contracts

// Executor error codes, the ExecResult error enum in api/execd-api.yaml. execd sets exactly one of
// them on every ok false result.
const (
	ExecErrorCommandNotAllowed = "command_not_allowed"
	ExecErrorInvalidArgs       = "invalid_args"
	ExecErrorTimeout           = "timeout"
	ExecErrorOutputLimit       = "output_limit"
	ExecErrorExitNonzero       = "exit_nonzero"
)

// ExecErrorCodes lists every executor error code, in a fixed order.
// ExecErrorExecFailed is not in it on purpose: the gateway keeps an ExecResult error only when it is in
// this list and writes ExecErrorExecFailed for any other value of a failed result.
var ExecErrorCodes = []string{
	ExecErrorCommandNotAllowed,
	ExecErrorInvalidArgs,
	ExecErrorTimeout,
	ExecErrorOutputLimit,
	ExecErrorExitNonzero,
}

// ExecErrorExecFailed is the gateway-side code for an executor error outside ExecErrorCodes.
const ExecErrorExecFailed = "exec_failed"

// HeaderAPIKey is the one credential header on the tool path. The gateway injects the provider key
// into it, execd reads it, and the mock provider checks it.
const HeaderAPIKey = "X-API-Key"

// ExecExitNotRun is the ExecResult exit code when nothing ran or the process group was killed.
const ExecExitNotRun = -1

// ExecAgentIDPattern is the agent_id pattern of the ExecRequest schema. execd answers 400 invalid agent_id
// for any other value and builds the agent's folder only from a matching one.
const ExecAgentIDPattern = `^[a-z0-9][a-z0-9-]{0,62}$`

// IsExecErrorCode reports whether code is one of ExecErrorCodes.
func IsExecErrorCode(code string) bool {
	for _, known := range ExecErrorCodes {
		if code == known {
			return true
		}
	}
	return false
}
