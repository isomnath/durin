package runner

import (
	"fmt"
	"strings"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// APIKeyHeader is the one credential header execd reads, and only for curl on exec-egress.
const APIKeyHeader = contracts.HeaderAPIKey

// checkCurlKey refuses a key that cannot be written into a quoted curl config value as is: a quote, a
// backslash, a CR or an LF. Such a key is never written anywhere.
func checkCurlKey(apiKey string) error {
	if strings.ContainsAny(apiKey, "\"\\\r\n") {
		return fmt.Errorf("%w: the %s header holds a character a curl config cannot carry", errs.ErrInvalidArgs,
			APIKeyHeader)
	}
	return nil
}

// CurlMaxTimeSeconds is curl's max-time for a run timeout: one second less than the run timeout,
// rounded down, at least 1. curl then gives up on a slow provider before execd's own timeout kills
// it, so a slow provider shows as curl's exit 28 with its error text, not as a bare timeout.
func CurlMaxTimeSeconds(runTimeout time.Duration) int {
	seconds := int((runTimeout - time.Second) / time.Second)
	if seconds < 1 {
		return 1
	}
	return seconds
}

// CurlConfig builds the curl config execd writes on curl's stdin, one option per
// line. The URL is the base URL and the validated path only. The header line is written only when a
// key is present, so a key-less call still runs and shows the provider's 401. globoff keeps curl from
// reading [] or {} in the URL as a glob. The key is on no argv and in no file.
func CurlConfig(baseURL, path, apiKey string, maxTimeSeconds int) (string, error) {
	if err := checkCurlKey(apiKey); err != nil {
		return "", err
	}
	if maxTimeSeconds < 1 {
		maxTimeSeconds = 1
	}
	var b strings.Builder
	fmt.Fprintf(&b, "url = \"%s%s\"\n", strings.TrimRight(baseURL, "/"), path)
	if apiKey != "" {
		fmt.Fprintf(&b, "header = \"%s: %s\"\n", APIKeyHeader, apiKey)
	}
	b.WriteString("silent\n")
	b.WriteString("show-error\n")
	b.WriteString("fail-with-body\n")
	b.WriteString("globoff\n")
	b.WriteString("proto = \"=http\"\n")
	b.WriteString("max-redirs = 0\n")
	fmt.Fprintf(&b, "max-time = %d\n", maxTimeSeconds)
	return b.String(), nil
}
