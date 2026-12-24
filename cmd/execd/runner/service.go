package runner

import (
	"context"
	"fmt"
	"strconv"
	"sync"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
)

// LogContext is the log context of the run line. It is execd's own, so it is a constant here and not in
// log/.
const LogContext = "executor"

// outcomeOK is the outcome of a run line for an ok result.
const outcomeOK = "ok"

// Service runs one ExecRequest: allowlist, argument rules, the agent's folder, the process, and one
// run log line. A refusal or a failed run is a result. The only errors are an invalid agent ID
// (a 400) and faults (a 500).
type Service struct {
	allowlist *Allowlist
	workdirs  *WorkDirs
	process   *Process
	locks     sync.Map
}

// NewService builds the run service.
func NewService(allowlist *Allowlist, workdirs *WorkDirs, process *Process) *Service {
	return &Service{allowlist: allowlist, workdirs: workdirs, process: process}
}

// Run runs request.Tool for request.AgentID. apiKey is the X-API-Key header, empty when absent. It is
// used only by curl and never logged.
func (s *Service) Run(ctx context.Context, request contracts.ExecRequest, apiKey string) (contracts.ExecResult, error) {
	if !ValidAgentID(request.AgentID) {
		return contracts.ExecResult{}, fmt.Errorf("%w: agent_id outside %s", errs.ErrInvalidAgentID,
			contracts.ExecAgentIDPattern)
	}
	tool, ok := s.allowlist.Lookup(request.Tool)
	if !ok {
		result := refusal(errs.ErrCommandNotAllowed)
		s.logRun(request, s.workdirs.Path(request.AgentID), result)
		return result, nil
	}
	args := request.Args
	if args == nil {
		args = map[string]interface{}{}
	}
	if err := tool.Check(args, apiKey); err != nil {
		code, known := errs.ExecCode(err)
		if !known {
			return contracts.ExecResult{}, err
		}
		result := contracts.ExecResult{Error: code, ExitCode: contracts.ExecExitNotRun}
		s.logRun(request, s.workdirs.Path(request.AgentID), result)
		return result, nil
	}

	unlock := s.lockAgent(request.AgentID)
	defer unlock()
	workdir, err := s.workdirs.Ensure(request.AgentID)
	if err != nil {
		return contracts.ExecResult{}, err
	}
	prepared, err := tool.Prepare(workdir, args, apiKey)
	if err != nil {
		return contracts.ExecResult{}, fmt.Errorf("prepare %s: %w", tool.Name, err)
	}
	result, err := s.process.Run(ctx, tool.Argv(workdir), workdir, tool.Home, prepared.Stdin)
	if err != nil {
		return contracts.ExecResult{}, err
	}
	if result.OK && tool.Finish != nil {
		stdout, err := tool.Finish(workdir, result.Stdout)
		if err != nil {
			return contracts.ExecResult{}, fmt.Errorf("finish %s: %w", tool.Name, err)
		}
		result.Stdout = stdout
	}
	s.logRun(request, workdir, result)
	return result, nil
}

// lockAgent serialises the runs of one agent, so two runs never share the files in its folder.
func (s *Service) lockAgent(agentID string) func() {
	value, _ := s.locks.LoadOrStore(agentID, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func refusal(err error) contracts.ExecResult {
	return contracts.ExecResult{Error: codeOf(err), ExitCode: contracts.ExecExitNotRun}
}

// logRun writes the one run line: kind, tool, agent, folder, outcome and exit code,
// with the workflow ID as a field. No argument value, header, stdout or stderr is logged. A refusal
// logs the agent's folder path too, though nothing was created.
func (s *Service) logRun(request contracts.ExecRequest, workdir string, result contracts.ExecResult) {
	outcome := outcomeOK
	if !result.OK {
		outcome = result.Error
	}
	log.Log.For(LogContext, log.IDs{WorkflowID: request.WorkflowID, AgentID: request.AgentID}).Infof(
		"exec run: executor=%s tool=%s agent=%s workdir=%s outcome=%s exit_code=%s",
		s.allowlist.Kind(), request.Tool, request.AgentID, workdir, outcome, strconv.Itoa(result.ExitCode))
}
