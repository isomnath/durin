package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

// observedActivity is one ObserveActivity call.
type observedActivity struct {
	name   string
	failed bool
}

// activityLog is a hand-written activityObserver that keeps every call.
type activityLog struct {
	seen []observedActivity
}

func (l *activityLog) ObserveActivity(name string, failed bool, _ time.Duration) {
	l.seen = append(l.seen, observedActivity{name, failed})
}

type ActivityMetricsTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env *testsuite.TestActivityEnvironment
	log *activityLog
}

func TestActivityMetricsTestSuite(t *testing.T) {
	suite.Run(t, new(ActivityMetricsTestSuite))
}

func (suite *ActivityMetricsTestSuite) SetupTest() {
	suite.log = &activityLog{}
	suite.env = suite.NewTestActivityEnvironment()
	suite.env.SetWorkerOptions(worker.Options{
		Interceptors: []interceptor.WorkerInterceptor{newActivityMetrics(suite.log)},
	})
}

func (suite *ActivityMetricsTestSuite) TestEveryAttemptIsRecordedUnderItsTypeAsOKOrError() {
	passes := func(context.Context) error { return nil }
	fails := func(context.Context) error { return errors.New("pod lost") }
	suite.env.RegisterActivityWithOptions(passes, activity.RegisterOptions{Name: "Passes"})
	suite.env.RegisterActivityWithOptions(fails, activity.RegisterOptions{Name: "Fails"})

	_, passErr := suite.env.ExecuteActivity("Passes")
	_, failErr := suite.env.ExecuteActivity("Fails")

	suite.NoError(passErr)
	suite.Error(failErr)
	suite.Equal([]observedActivity{{"Passes", false}, {"Fails", true}}, suite.log.seen)
}
