package orchestrator

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/activities"
)

// lockedBuffer is a log sink the worker's goroutine and the suite can share.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type WorkerTestSuite struct {
	suite.Suite
	logs   *lockedBuffer
	worker *Worker
}

// SetupTest loads the base config, points log.Log at a buffer and builds the worker over a lazy client
// to a closed port, retrying every 10 ms with a 200 ms health check.
func (suite *WorkerTestSuite) SetupTest() {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		suite.T().Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	suite.logs = &lockedBuffer{}
	log.Log.SetOutput(suite.logs)
	c, err := NewLazyClient("127.0.0.1:1", "durin")
	suite.Require().NoError(err)
	suite.worker = NewWorker(c, "durin-refunds", 20,
		activities.NewActivities(&activities.MockPodLauncher{}, &activities.MockAgentGateway{}, obs.NewMetrics()), nil)
	suite.worker.retryInterval = 10 * time.Millisecond
	suite.worker.healthTimeout = 200 * time.Millisecond
}

func (suite *WorkerTestSuite) TearDownTest() {
	viper.Reset()
}

func (suite *WorkerTestSuite) TestWorkerWaitsWhileTemporalIsDownAndStopsCleanly() {
	suite.worker.Start()
	suite.Eventually(func() bool {
		return strings.Count(suite.logs.String(), "temporal worker not started, retrying in 10ms") >= 2
	}, 5*time.Second, 10*time.Millisecond, "the worker keeps retrying while Temporal is down")

	stopped := make(chan struct{})
	go func() {
		suite.worker.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		suite.Fail("Stop did not return")
	}
	suite.Contains(suite.logs.String(), "temporal worker stopped")
	suite.NotContains(suite.logs.String(), "temporal worker started")
	suite.worker.Stop()
}

func (suite *WorkerTestSuite) TestStopWithoutStartReturns() {
	done := make(chan struct{})
	go func() {
		suite.worker.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		suite.Fail("Stop without Start blocked")
	}
}

func TestWorkerTestSuite(t *testing.T) {
	suite.Run(t, new(WorkerTestSuite))
}
