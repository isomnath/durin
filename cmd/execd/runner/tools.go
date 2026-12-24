// Package runner is execd's run path: the per-kind allowlist, the fixed argv and argument rules of each
// tool, the per-agent folder, the process runner with its limits, and the run log line.
// Nothing here runs a shell, and no agent value becomes an argv element.
package runner

import (
	"fmt"
	"path/filepath"
	"sort"
)

// Executor kinds, the values of EXECUTOR_KIND.
const (
	KindScripts = "exec-scripts"
	KindCLI     = "exec-cli"
	KindEgress  = "exec-egress"
)

// Tool names execd knows. bash and node are in no allowlist.
const (
	ToolPython = "python"
	ToolJQ     = "jq"
	ToolPandoc = "pandoc"
	ToolCurl   = "curl"
)

// Fixed paths inside the executor images.
const (
	PythonBinary      = "/usr/bin/python3"
	OrderLookupScript = "/opt/durin/scripts/order_lookup.py"
	JQBinary          = "/usr/local/bin/jq"
	PandocBinary      = "/usr/local/bin/pandoc"
	PDFEngineBinary   = "/usr/local/bin/typst"
	CurlBinary        = "/usr/local/bin/curl"
	ReceiptTemplate   = "/opt/durin/templates/receipt.html"
	// EmptyDir is an empty, read-only folder baked into the exec-cli image. It is jq's HOME and
	// pandoc's data dir, so neither loads a file from the agent's folder as config (no ~/.jq and no
	// ~/.local/share/pandoc templates). pandoc --sandbox alone does not stop the data dir lookup.
	EmptyDir = "/opt/durin/empty"
)

// kindTools is the allowlist of each executor kind.
var kindTools = map[string][]string{
	KindScripts: {ToolPython},
	KindCLI:     {ToolJQ, ToolPandoc},
	KindEgress:  {ToolCurl},
}

// Kinds returns every known executor kind, sorted.
func Kinds() []string {
	kinds := make([]string, 0, len(kindTools))
	for kind := range kindTools {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds
}

// KindTools returns the tool names an executor kind allows, or an error for an unknown kind, which
// fails execd's boot.
func KindTools(kind string) ([]string, error) {
	tools, ok := kindTools[kind]
	if !ok {
		return nil, fmt.Errorf("unknown executor kind %q: want one of %v", kind, Kinds())
	}
	return append([]string(nil), tools...), nil
}

// Prepared is what a tool needs for one run after its arguments passed: the data for stdin. Files it
// needs are already written in the agent's folder.
type Prepared struct {
	Stdin []byte
}

// Tool is one allowlisted tool: its fixed argv, its argument rules, how its data reaches the process,
// and how its stdout is summarised. Argv takes only the agent's folder, which execd builds from the
// validated agent ID, never an agent value.
type Tool struct {
	Name string
	// Argv returns the fixed argv for a run in workdir. Element 0 is an absolute binary path.
	Argv func(workdir string) []string
	// Home is the run's HOME. Empty means the agent's folder. jq has EmptyDir, because jq loads
	// $HOME/.jq on start and has no option to turn that off.
	Home string
	// Check validates the arguments and the credential header. It returns an error that wraps
	// errs.ErrInvalidArgs or errs.ErrCommandNotAllowed, and writes nothing.
	Check func(args map[string]interface{}, apiKey string) error
	// Prepare writes the tool's files into workdir and builds its stdin. It runs only after Check.
	Prepare func(workdir string, args map[string]interface{}, apiKey string) (Prepared, error)
	// Finish turns a zero-exit stdout into the result stdout. Nil keeps stdout as is.
	Finish func(workdir string, stdout string) (string, error)
}

// ToolOptions are the values the real tool table needs from config.
type ToolOptions struct {
	MockProviderURL string
	MaxTimeSeconds  int
	ReceiptTemplate string
	// ReceiptDir is the folder that gets a copy of every rendered receipt PDF. Empty means no copy.
	ReceiptDir string
}

// Tools returns the real tool table, the one execd serves. Tests build their own table with argv that
// points at harmless binaries.
func Tools(opts ToolOptions) map[string]Tool {
	template := opts.ReceiptTemplate
	if template == "" {
		template = ReceiptTemplate
	}
	return map[string]Tool{
		ToolPython: {
			Name: ToolPython,
			Argv: func(string) []string {
				return []string{PythonBinary, "-I", OrderLookupScript}
			},
			Check:   checkPython,
			Prepare: preparePython,
		},
		ToolJQ: {
			Name: ToolJQ,
			Argv: func(workdir string) []string {
				return []string{JQBinary, "-c", "--from-file", filepath.Join(workdir, jqFilterFile)}
			},
			Home:    EmptyDir,
			Check:   checkJQ,
			Prepare: prepareJQ,
		},
		ToolPandoc: {
			Name: ToolPandoc,
			Argv: func(workdir string) []string {
				return []string{PandocBinary, filepath.Join(workdir, receiptHTMLFile), "-f", "html",
					"-o", filepath.Join(workdir, receiptPDFFile), "--pdf-engine=" + PDFEngineBinary,
					"--sandbox", "--data-dir=" + EmptyDir}
			},
			Check:   checkPandoc,
			Prepare: preparePandoc(template),
			Finish:  finishPandoc(opts.ReceiptDir),
		},
		ToolCurl: {
			Name: ToolCurl,
			Argv: func(string) []string {
				// -q must be the first argument: it stops curl reading .curlrc from HOME, the agent's folder.
				return []string{CurlBinary, "-q", "--config", "-"}
			},
			Check:   checkCurl,
			Prepare: prepareCurl(opts.MockProviderURL, opts.MaxTimeSeconds),
		},
	}
}

// Allowlist is the set of tools one executor kind runs.
type Allowlist struct {
	kind  string
	tools map[string]Tool
}

// NewAllowlist builds the allowlist of kind from a tool table. An unknown kind, or a table that lacks
// one of the kind's tools, is an error that fails boot.
func NewAllowlist(kind string, table map[string]Tool) (*Allowlist, error) {
	names, err := KindTools(kind)
	if err != nil {
		return nil, err
	}
	tools := make(map[string]Tool, len(names))
	for _, name := range names {
		tool, ok := table[name]
		if !ok {
			return nil, fmt.Errorf("tool table has no %q for executor kind %q", name, kind)
		}
		tools[name] = tool
	}
	return &Allowlist{kind: kind, tools: tools}, nil
}

// Kind returns the executor kind.
func (a *Allowlist) Kind() string {
	return a.kind
}

// Lookup returns the tool when this kind allows it.
func (a *Allowlist) Lookup(name string) (Tool, bool) {
	tool, ok := a.tools[name]
	return tool, ok
}

// Names returns the allowed tool names, sorted.
func (a *Allowlist) Names() []string {
	names := make([]string, 0, len(a.tools))
	for name := range a.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
