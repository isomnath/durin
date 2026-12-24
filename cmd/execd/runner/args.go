package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/isomnath/durin/errs"
)

// Argument rules of each tool and its fixed argv.
const (
	argScript   = "script"
	argUserID   = "user_id"
	argOrderID  = "order_id"
	argFilter   = "filter"
	argInput    = "input"
	argTemplate = "template"
	argFields   = "fields"
	argMethod   = "method"
	argPath     = "path"

	fieldRefundID        = "refund_id"
	fieldPaymentMethodID = "payment_method_id"

	scriptOrderLookup = "order_lookup"
	templateReceipt   = "receipt"
	methodGet         = "GET"

	// MaxJQFilterBytes caps the jq filter.
	MaxJQFilterBytes = 1024
	// MaxJQInputBytes caps the jq input, marshalled.
	MaxJQInputBytes = 256 * 1024

	jqFilterFile    = "filter.jq"
	receiptHTMLFile = "receipt.html"
	receiptPDFFile  = "receipt.pdf"
	fileMode        = 0o600
	// receiptCopyMode lets the operator read the copy from outside the pod. The copy holds no secret.
	receiptCopyMode = 0o644
	pdfHeadBytes    = 8
)

var (
	userIDPattern     = regexp.MustCompile(`^user-[a-z0-9]+$`)
	orderIDPattern    = regexp.MustCompile(`^order-[a-z0-9]+$`)
	scriptPattern     = regexp.MustCompile(`^[a-z_]{1,32}$`)
	fieldPattern      = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	curlPathPattern   = regexp.MustCompile(`^/users/user-[a-z0-9]+/payment-methods$`)
	jqModulePattern   = regexp.MustCompile(`\b(import|include|modulemeta)\b`)
	receiptFieldNames = []string{fieldRefundID, argOrderID, fieldPaymentMethodID}
)

func invalidArgs(format string, values ...interface{}) error {
	return fmt.Errorf("%w: "+format, append([]interface{}{errs.ErrInvalidArgs}, values...)...)
}

// checkKeys refuses any argument key outside the tool's keys and the scope keys, and pattern-checks
// the scope keys when they are present. Every tool accepts user_id and order_id.
func checkKeys(args map[string]interface{}, toolKeys ...string) error {
	allowed := map[string]bool{argUserID: true, argOrderID: true}
	for _, key := range toolKeys {
		allowed[key] = true
	}
	for key := range args {
		if !allowed[key] {
			return invalidArgs("unknown argument %q", key)
		}
	}
	if value, ok := args[argUserID]; ok {
		if s, isString := value.(string); !isString || !userIDPattern.MatchString(s) {
			return invalidArgs("user_id outside its pattern")
		}
	}
	if value, ok := args[argOrderID]; ok {
		if s, isString := value.(string); !isString || !orderIDPattern.MatchString(s) {
			return invalidArgs("order_id outside its pattern")
		}
	}
	return nil
}

func stringArg(args map[string]interface{}, key string) (string, bool) {
	value, ok := args[key]
	if !ok {
		return "", false
	}
	s, isString := value.(string)
	return s, isString
}

// checkPython: script must match its pattern (invalid_args) and be order_lookup (command_not_allowed).
// user_id and order_id are required.
func checkPython(args map[string]interface{}, _ string) error {
	if err := checkKeys(args, argScript); err != nil {
		return err
	}
	script, ok := stringArg(args, argScript)
	if !ok || !scriptPattern.MatchString(script) {
		return invalidArgs("script outside its pattern")
	}
	if script != scriptOrderLookup {
		return fmt.Errorf("%w: script %q is not in the script list", errs.ErrCommandNotAllowed, script)
	}
	if _, ok := args[argUserID]; !ok {
		return invalidArgs("user_id is required")
	}
	if _, ok := args[argOrderID]; !ok {
		return invalidArgs("order_id is required")
	}
	return nil
}

func preparePython(_ string, args map[string]interface{}, _ string) (Prepared, error) {
	userID, _ := stringArg(args, argUserID)
	orderID, _ := stringArg(args, argOrderID)
	stdin, err := json.Marshal(map[string]string{argOrderID: orderID, argUserID: userID})
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{Stdin: stdin}, nil
}

// checkJQ: filter is a string of 1 to 1024 bytes with no NUL and no module directive. input
// is any JSON value of at most 256 KiB marshalled.
func checkJQ(args map[string]interface{}, _ string) error {
	if err := checkKeys(args, argFilter, argInput); err != nil {
		return err
	}
	filter, ok := stringArg(args, argFilter)
	if !ok || len(filter) == 0 || len(filter) > MaxJQFilterBytes {
		return invalidArgs("filter must be a string of 1 to %d bytes", MaxJQFilterBytes)
	}
	if strings.ContainsRune(filter, 0) {
		return invalidArgs("filter holds a NUL byte")
	}
	if jqModulePattern.MatchString(filter) {
		return invalidArgs("filter uses a jq module directive")
	}
	if input, ok := args[argInput]; ok {
		raw, err := json.Marshal(input)
		if err != nil || len(raw) > MaxJQInputBytes {
			return invalidArgs("input must be JSON of at most %d bytes", MaxJQInputBytes)
		}
	}
	return nil
}

// prepareJQ writes the filter into the agent's folder and puts the input on stdin. An absent input is
// null, so jq always has one value to read.
func prepareJQ(workdir string, args map[string]interface{}, _ string) (Prepared, error) {
	filter, _ := stringArg(args, argFilter)
	if err := writeFile(filepath.Join(workdir, jqFilterFile), []byte(filter)); err != nil {
		return Prepared{}, err
	}
	input, ok := args[argInput]
	if !ok {
		input = nil
	}
	stdin, err := json.Marshal(input)
	if err != nil {
		return Prepared{}, err
	}
	return Prepared{Stdin: stdin}, nil
}

// checkPandoc: template must be receipt, fields has exactly refund_id, order_id and payment_method_id,
// each a string matching its pattern.
func checkPandoc(args map[string]interface{}, _ string) error {
	if err := checkKeys(args, argTemplate, argFields); err != nil {
		return err
	}
	if name, ok := stringArg(args, argTemplate); !ok || name != templateReceipt {
		return invalidArgs("template must be %s", templateReceipt)
	}
	fields, ok := args[argFields].(map[string]interface{})
	if !ok || len(fields) != len(receiptFieldNames) {
		return invalidArgs("fields must hold exactly %v", receiptFieldNames)
	}
	for _, name := range receiptFieldNames {
		value, ok := fields[name].(string)
		if !ok || !fieldPattern.MatchString(value) {
			return invalidArgs("field %s missing or outside its pattern", name)
		}
	}
	return nil
}

type receiptFields struct {
	RefundID        string
	OrderID         string
	PaymentMethodID string
}

// preparePandoc renders the baked-in receipt template with html/template into the agent's folder and
// removes an old PDF, so a failed render never reports a stale file.
func preparePandoc(templatePath string) func(string, map[string]interface{}, string) (Prepared, error) {
	return func(workdir string, args map[string]interface{}, _ string) (Prepared, error) {
		tmpl, err := template.ParseFiles(templatePath)
		if err != nil {
			return Prepared{}, fmt.Errorf("parse receipt template: %w", err)
		}
		fields, _ := args[argFields].(map[string]interface{})
		data := receiptFields{}
		data.RefundID, _ = fields[fieldRefundID].(string)
		data.OrderID, _ = fields[argOrderID].(string)
		data.PaymentMethodID, _ = fields[fieldPaymentMethodID].(string)
		var html bytes.Buffer
		if err := tmpl.Execute(&html, data); err != nil {
			return Prepared{}, fmt.Errorf("render receipt template: %w", err)
		}
		if err := writeFile(filepath.Join(workdir, receiptHTMLFile), html.Bytes()); err != nil {
			return Prepared{}, err
		}
		if err := os.Remove(filepath.Join(workdir, receiptPDFFile)); err != nil && !os.IsNotExist(err) {
			return Prepared{}, err
		}
		return Prepared{}, nil
	}
}

// receiptSummary is the pandoc stdout: the PDF's size, name, first bytes and hash, never the PDF.
type receiptSummary struct {
	Bytes  int    `json:"bytes"`
	File   string `json:"file"`
	Head   string `json:"head"`
	SHA256 string `json:"sha256"`
}

// finishPandoc reads the rendered PDF and answers its summary. When receiptDir is set it also keeps a
// copy there as <agent_id>.pdf, so an operator can open the receipt. The agent ID is the name of the
// agent's folder, which WorkDirs built from an ID that matched contracts.ExecAgentIDPattern, so the
// copy's name holds no path separator and one agent can never write another agent's copy. The agent
// gets the same summary either way and never learns the copy's path.
func finishPandoc(receiptDir string) func(string, string) (string, error) {
	return func(workdir string, _ string) (string, error) {
		pdf, err := os.ReadFile(filepath.Join(workdir, receiptPDFFile))
		if err != nil {
			return "", fmt.Errorf("read receipt pdf: %w", err)
		}
		if receiptDir != "" {
			name := filepath.Base(workdir) + filepath.Ext(receiptPDFFile)
			if err := os.WriteFile(filepath.Join(receiptDir, name), pdf, receiptCopyMode); err != nil {
				return "", fmt.Errorf("copy receipt pdf: %w", err)
			}
		}
		head := pdf
		if len(head) > pdfHeadBytes {
			head = head[:pdfHeadBytes]
		}
		sum := sha256.Sum256(pdf)
		out, err := json.Marshal(receiptSummary{Bytes: len(pdf), File: receiptPDFFile, Head: string(head),
			SHA256: hex.EncodeToString(sum[:])})
		if err != nil {
			return "", err
		}
		return string(out) + "\n", nil
	}
}

// checkCurl: method must be GET, path must be a user's payment methods (defence in depth behind the gateway check),
// and the injected key must be safe to write into a quoted curl config value.
func checkCurl(args map[string]interface{}, apiKey string) error {
	if err := checkKeys(args, argMethod, argPath); err != nil {
		return err
	}
	if method, ok := stringArg(args, argMethod); !ok || method != methodGet {
		return invalidArgs("method must be %s", methodGet)
	}
	if path, ok := stringArg(args, argPath); !ok || !curlPathPattern.MatchString(path) {
		return invalidArgs("path outside its pattern")
	}
	return checkCurlKey(apiKey)
}

func prepareCurl(baseURL string, maxTimeSeconds int) func(string, map[string]interface{}, string) (Prepared, error) {
	return func(_ string, args map[string]interface{}, apiKey string) (Prepared, error) {
		path, _ := stringArg(args, argPath)
		config, err := CurlConfig(baseURL, path, apiKey, maxTimeSeconds)
		if err != nil {
			return Prepared{}, err
		}
		return Prepared{Stdin: []byte(config)}, nil
	}
}

// writeFile writes data to path with mode 0600, replacing any file there.
func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, fileMode); err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return nil
}
