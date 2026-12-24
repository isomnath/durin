package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// ToolPath is the PATH of every run. Nothing else of execd's own env is passed on.
const ToolPath = "/usr/local/bin:/usr/bin:/bin"

// waitDelay bounds how long Wait waits for the pipes after the process group was killed, or after the
// leader exited while a child it left behind still holds stdout or stderr.
const waitDelay = 2 * time.Second

var errOutputOverLimit = errors.New("output over the limit")

// Process runs one fixed argv with the run limits: its own process group, a timeout and an
// output cap per stream. On timeout or output limit the whole group is killed and reaped.
type Process struct {
	timeout   time.Duration
	limit     int
	waitDelay time.Duration
	// started is a test hook that sees the pid, which is also the process group ID.
	started func(pid int)
}

// NewProcess returns a process runner with the run timeout and the per-stream output limit.
func NewProcess(timeout time.Duration, limit int) *Process {
	return &Process{timeout: timeout, limit: limit, waitDelay: waitDelay}
}

// ToolEnv is the exact environment of a run in workdir. HOME is home, or workdir when home is empty.
func ToolEnv(workdir, home string) []string {
	if home == "" {
		home = workdir
	}
	return []string{"PATH=" + ToolPath, "HOME=" + home, "TMPDIR=" + workdir, "LANG=C.UTF-8"}
}

// cappedBuffer keeps at most limit bytes and calls over once when more arrive. Write never fails, so
// the process is stopped by the kill, not by a broken pipe.
type cappedBuffer struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	limit    int
	exceeded bool
	over     func()
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := c.limit - c.buf.Len()
	if len(p) > room {
		if room > 0 {
			c.buf.Write(p[:room])
		}
		if !c.exceeded {
			c.exceeded = true
			c.over()
		}
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *cappedBuffer) result() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String(), c.exceeded
}

// Run runs argv in workdir with stdin and returns the result. home is the run's HOME, empty for
// workdir. argv[0] must be an absolute path. An error is returned only when the process could not be
// started or waited for, which is a fault, not a run result.
func (p *Process) Run(ctx context.Context, argv []string, workdir, home string, stdin []byte) (contracts.ExecResult, error) {
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return contracts.ExecResult{}, fmt.Errorf("argv must start with an absolute binary path")
	}
	runCtx, cancelTimeout := context.WithTimeout(ctx, p.timeout)
	defer cancelTimeout()
	runCtx, cancel := context.WithCancelCause(runCtx)
	defer cancel(nil)

	stdout := &cappedBuffer{limit: p.limit, over: func() { cancel(errOutputOverLimit) }}
	stderr := &cappedBuffer{limit: p.limit, over: func() { cancel(errOutputOverLimit) }}

	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	cmd.Dir = workdir
	cmd.Env = ToolEnv(workdir, home)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return killGroup(cmd.Process.Pid)
	}
	cmd.WaitDelay = p.waitDelay

	if err := cmd.Start(); err != nil {
		return contracts.ExecResult{}, fmt.Errorf("start %s: %w", filepath.Base(argv[0]), err)
	}
	pid := cmd.Process.Pid
	if p.started != nil {
		p.started(pid)
	}
	waitErr := cmd.Wait()
	// A child the tool left behind dies with the group, and execd reaps what was handed to it.
	_ = killGroup(pid)
	reapGroup(pid)

	out, outOver := stdout.result()
	errOut, errOver := stderr.result()
	result := contracts.ExecResult{ExitCode: contracts.ExecExitNotRun, Stdout: out, Stderr: errOut}
	switch {
	case outOver || errOver:
		result.Error = codeOf(errs.ErrOutputLimit)
	case runCtx.Err() != nil:
		// runCtx is also done when the parent ctx was cancelled (the gateway hung up, or execd is
		// shutting down). That is reported as timeout too: the run was killed before it finished,
		// and nobody may be left to read a more precise code.
		result.Error = codeOf(errs.ErrRunTimeout)
	case waitErr == nil || cleanExitWithOpenPipes(waitErr, cmd.ProcessState):
		result.OK = true
		result.ExitCode = 0
	default:
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			return contracts.ExecResult{}, fmt.Errorf("wait for %s: %w", filepath.Base(argv[0]), waitErr)
		}
		result.Error = codeOf(errs.ErrExitNonzero)
		result.ExitCode = exitErr.ExitCode()
		if result.ExitCode < 0 {
			// Killed by a signal from outside execd: nothing to report as an exit code.
			result.ExitCode = contracts.ExecExitNotRun
		}
	}
	return result, nil
}

// cleanExitWithOpenPipes reports whether Wait returned exec.ErrWaitDelay after the leader exited with
// status 0: a child the leader left behind kept stdout or stderr open past the wait delay. The run's
// result is then the leader's own exit, and the group kill above ends the child. A leader that exited
// non-zero in the same situation comes back as an *exec.ExitError instead.
func cleanExitWithOpenPipes(waitErr error, state *os.ProcessState) bool {
	return errors.Is(waitErr, exec.ErrWaitDelay) && state != nil && state.Success()
}

// killGroup sends SIGKILL to the whole process group. A group that is already gone is not an error.
func killGroup(pgid int) error {
	if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}

// reapGroup waits for every member of the killed group that was re-parented to execd, which is PID 1
// in its container, so no zombie is left behind. It returns when execd has no child left in the group
// (ECHILD). The group got SIGKILL just before, so the wait is short.
func reapGroup(pgid int) {
	for {
		var status syscall.WaitStatus
		_, err := syscall.Wait4(-pgid, &status, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return
		}
	}
}

// codeOf returns the ExecResult error code of an executor sentinel.
func codeOf(err error) string {
	code, _ := errs.ExecCode(err)
	return code
}
