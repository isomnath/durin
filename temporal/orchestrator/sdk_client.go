package orchestrator

import (
	"context"
	"fmt"

	"github.com/sirupsen/logrus"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	sdklog "go.temporal.io/sdk/log"

	"github.com/isomnath/durin/log"
)

// SDKClient implements temporalClient over the Temporal Go SDK. It is the thin seam the suites replace
// with MockTemporalClient, so it holds no logic of its own.
type SDKClient struct {
	client client.Client
}

var _ temporalClient = (*SDKClient)(nil)

// NewLazyClient builds a Temporal client that connects on first use, so durin boots and answers /ping
// with Temporal down. The SDK logs through log.Log with the temporal context, never to stdout, where
// the audit lines go.
func NewLazyClient(address, namespace string) (client.Client, error) {
	c, err := client.NewLazyClient(client.Options{
		HostPort:  address,
		Namespace: namespace,
		Logger:    sdkLogger{},
		Identity:  startIdentity,
	})
	if err != nil {
		return nil, fmt.Errorf("orchestrator: temporal client for %s: %w", address, err)
	}
	return c, nil
}

// NewSDKClient wraps a Temporal client.
func NewSDKClient(c client.Client) *SDKClient {
	return &SDKClient{client: c}
}

// StartWorkflow sends the raw start request, whose answer carries the started flag.
func (s *SDKClient) StartWorkflow(ctx context.Context, req *workflowservice.StartWorkflowExecutionRequest) (
	*workflowservice.StartWorkflowExecutionResponse, error) {
	return s.client.WorkflowService().StartWorkflowExecution(ctx, req)
}

// UpdateWorkflow sends the Update and decodes its result once it completed.
func (s *SDKClient) UpdateWorkflow(ctx context.Context, opts client.UpdateWorkflowOptions, result interface{}) error {
	handle, err := s.client.UpdateWorkflow(ctx, opts)
	if err != nil {
		return err
	}
	return handle.Get(ctx, result)
}

// SignalWorkflow signals the current run of the workflow.
func (s *SDKClient) SignalWorkflow(ctx context.Context, workflowID, signalName string, arg interface{}) error {
	return s.client.SignalWorkflow(ctx, workflowID, "", signalName, arg)
}

// QueryWorkflow queries the current or last run of the workflow.
func (s *SDKClient) QueryWorkflow(ctx context.Context, workflowID, queryType string, result interface{}) error {
	value, err := s.client.QueryWorkflow(ctx, workflowID, "", queryType)
	if err != nil {
		return err
	}
	return value.Get(result)
}

// sdkLogger sends the SDK's log lines to log.Log with the temporal context. The key and value pairs go
// into one temporal field, so they never replace a base field.
type sdkLogger struct{}

var _ sdklog.Logger = sdkLogger{}

func (sdkLogger) Debug(msg string, keyvals ...interface{}) { sdkEntry(keyvals).Debug(msg) }
func (sdkLogger) Info(msg string, keyvals ...interface{})  { sdkEntry(keyvals).Info(msg) }
func (sdkLogger) Warn(msg string, keyvals ...interface{})  { sdkEntry(keyvals).Warn(msg) }
func (sdkLogger) Error(msg string, keyvals ...interface{}) { sdkEntry(keyvals).Error(msg) }

func sdkEntry(keyvals []interface{}) *logrus.Entry {
	fields := map[string]string{}
	for i := 0; i+1 < len(keyvals); i += 2 {
		fields[fmt.Sprint(keyvals[i])] = fmt.Sprint(keyvals[i+1])
	}
	return log.Log.For(log.ContextTemporal, log.IDs{}).WithField("temporal", fields)
}
