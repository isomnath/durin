package log

import (
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/isomnath/durin/config"
)

// Log contexts. Area contexts are used through Log.For.
const (
	ContextNA          = "na"
	ContextHTTPRequest = "http.request"
	ContextGateway     = "gateway"
	ContextTemporal    = "temporal"
	ContextAgent       = "agent"
	ContextModelRouter = "modelrouter"
)

// Logger wraps logrus with Durin's base fields on every entry.
type Logger struct {
	*logrus.Logger
}

// Log is the process-wide logger, set by Setup.
var Log *Logger

// IDs are the correlation fields carried into area log entries. Empty values are omitted.
type IDs struct {
	RequestID  string
	WorkflowID string
	AgentID    string
	User       string
	Tenant     string
}

// Setup builds the JSON logger at APP_LOG_LEVEL (info if unparsable). Call after config.LoadBaseConfig.
func Setup() {
	level, err := logrus.ParseLevel(config.GetAppLogLevel())
	if err != nil {
		level = logrus.InfoLevel
	}

	Log = &Logger{&logrus.Logger{
		Out:       os.Stderr,
		Hooks:     make(logrus.LevelHooks),
		Formatter: &logrus.JSONFormatter{},
		Level:     level,
		ExitFunc:  os.Exit,
	}}
}

func (logger *Logger) baseEntry(context string) *logrus.Entry {
	return logger.WithFields(logrus.Fields{
		"application": map[string]string{
			"name":        config.GetAppName(),
			"version":     config.GetAppVersion(),
			"environment": config.GetAppEnvironment(),
		},
		"context": context,
	})
}

// Fatalf logs at fatal level and exits the process with status 1.
func (logger *Logger) Fatalf(format string, args ...interface{}) {
	logger.baseEntry(ContextNA).WithFields(processFields(runtime.Caller(1))).Fatalf(format, args...)
}

// Errorf logs at error level with context "na".
func (logger *Logger) Errorf(format string, args ...interface{}) {
	logger.baseEntry(ContextNA).WithFields(processFields(runtime.Caller(1))).Errorf(format, args...)
}

// Infof logs at info level with context "na".
func (logger *Logger) Infof(format string, args ...interface{}) {
	logger.baseEntry(ContextNA).WithFields(processFields(runtime.Caller(1))).Infof(format, args...)
}

// For returns an entry for an area context (gateway, temporal, k8s, modelrouter) with the correlation IDs.
func (logger *Logger) For(context string, ids IDs) *logrus.Entry {
	fields := logrus.Fields{}
	addField(fields, "request_id", ids.RequestID)
	addField(fields, "workflow_id", ids.WorkflowID)
	addField(fields, "agent_id", ids.AgentID)
	addField(fields, "user", ids.User)
	addField(fields, "tenant", ids.Tenant)
	return logger.baseEntry(context).WithFields(fields).WithFields(processFields(runtime.Caller(1)))
}

func (logger *Logger) httpRequestEntry(r *http.Request) *logrus.Entry {
	return logger.baseEntry(ContextHTTPRequest).WithField("request", map[string]interface{}{
		"path":           r.URL.Path,
		"method":         r.Method,
		"host":           r.Host,
		"remote_address": r.RemoteAddr,
	})
}

// HTTPStatInfo logs one served request with its latency and status.
func (logger *Logger) HTTPStatInfo(r *http.Request, startTime, responseTime time.Time, statusCode int) {
	latency := responseTime.Sub(startTime)
	logger.httpRequestEntry(r).
		WithFields(logrus.Fields{
			"request": map[string]interface{}{
				"host":           r.Host,
				"method":         r.Method,
				"path":           r.URL.Path,
				"start_time":     startTime.Format(time.RFC3339),
				"remote_address": r.RemoteAddr,
			},
			"response": map[string]interface{}{
				"end_time": responseTime.Format(time.RFC3339),
				"latency":  fmt.Sprintf("%d ms", latency.Milliseconds()),
				"status":   statusCode,
			},
			"forwarded_headers": r.Header.Get("X-Forwarded-For"),
		}).
		WithFields(processFields(runtime.Caller(1))).
		Infof("http log")
}

// HTTPErrorf logs an error tied to an HTTP request.
func (logger *Logger) HTTPErrorf(r *http.Request, format string, args ...interface{}) {
	logger.httpRequestEntry(r).WithFields(processFields(runtime.Caller(1))).Errorf(format, args...)
}

func addField(fields logrus.Fields, key, value string) {
	if value != "" {
		fields[key] = value
	}
}

func processFields(pc uintptr, file string, line int, ok bool) logrus.Fields {
	fileName, fn := "unknown", "unknown"
	if ok {
		fileName = file[strings.LastIndex(file, "/")+1:] + ":" + strconv.Itoa(line)
		if f := runtime.FuncForPC(pc); f != nil {
			name := f.Name()
			fn = name[strings.LastIndex(name, ".")+1:]
		}
	}
	return logrus.Fields{
		"file":     fileName,
		"function": fn,
	}
}
