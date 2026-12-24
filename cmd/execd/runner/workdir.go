package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// FolderMode is the mode of every agent folder.
const FolderMode = 0o700

var agentIDPattern = regexp.MustCompile(contracts.ExecAgentIDPattern)

// WorkDirs hands out one folder per agent under a base directory. The folder path is built only
// from an agent ID that matched contracts.ExecAgentIDPattern.
type WorkDirs struct {
	base string
}

// NewWorkDirs returns the folder manager for base (EXECUTOR_WORK_DIR).
func NewWorkDirs(base string) *WorkDirs {
	return &WorkDirs{base: base}
}

// ValidAgentID reports whether agentID matches contracts.ExecAgentIDPattern.
func ValidAgentID(agentID string) bool {
	return agentIDPattern.MatchString(agentID)
}

// Path returns the folder path of a valid agent ID without creating it.
func (w *WorkDirs) Path(agentID string) string {
	return filepath.Join(w.base, agentID)
}

// Ensure returns the agent's folder, creating it with mode 0700 on first use. An agent ID outside the
// pattern wraps errs.ErrInvalidAgentID and creates nothing. A path that exists and is not a plain
// folder, a symlink included, is an error.
func (w *WorkDirs) Ensure(agentID string) (string, error) {
	if !ValidAgentID(agentID) {
		return "", fmt.Errorf("%w: agent_id outside %s", errs.ErrInvalidAgentID, contracts.ExecAgentIDPattern)
	}
	dir := w.Path(agentID)
	if err := os.Mkdir(dir, FolderMode); err != nil && !os.IsExist(err) {
		return "", fmt.Errorf("create agent folder: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("stat agent folder: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("agent folder %s is not a folder", dir)
	}
	// The umask may have cleared bits, and an older folder may have other bits set.
	if info.Mode().Perm() != FolderMode {
		if err := os.Chmod(dir, FolderMode); err != nil {
			return "", fmt.Errorf("chmod agent folder: %w", err)
		}
	}
	return dir, nil
}
