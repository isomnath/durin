package k8s

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const launcherTestToken = "durin-own-sa-token-launcher"

type apiCall struct {
	line string
	body map[string]interface{}
}

type LauncherTestSuite struct {
	suite.Suite
	server   *httptest.Server
	launcher *Launcher

	mu      sync.Mutex
	calls   []apiCall
	authz   []string
	answers map[string]answerFor
}

type answerFor struct {
	status int
	body   string
}

func (suite *LauncherTestSuite) SetupTest() {
	suite.calls = nil
	suite.authz = nil
	suite.answers = map[string]answerFor{}
	suite.server = httptest.NewTLSServer(http.HandlerFunc(suite.handle))

	dir := suite.T().TempDir()
	tokenPath := filepath.Join(dir, "token")
	caPath := filepath.Join(dir, "ca.crt")
	suite.Require().NoError(os.WriteFile(tokenPath, []byte(launcherTestToken+"\n"), 0o600))
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: suite.server.Certificate().Raw})
	suite.Require().NoError(os.WriteFile(caPath, caPEM, 0o600))

	client, err := NewClient(suite.server.URL, tokenPath, caPath, 2*time.Second)
	suite.Require().NoError(err)
	suite.launcher = NewLauncher(client, testLauncherConfig())
}

func (suite *LauncherTestSuite) TearDownTest() {
	suite.server.Close()
}

// handle answers from suite.answers keyed by "METHOD path?query", else 201 for POST and 200 otherwise.
func (suite *LauncherTestSuite) handle(rw http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := map[string]interface{}{}
	_ = json.Unmarshal(raw, &body)
	line := r.Method + " " + r.URL.RequestURI()
	suite.mu.Lock()
	suite.calls = append(suite.calls, apiCall{line: line, body: body})
	suite.authz = append(suite.authz, r.Header.Get("Authorization"))
	reply, ok := suite.answers[line]
	suite.mu.Unlock()
	if !ok {
		reply = answerFor{status: http.StatusOK, body: `{}`}
		if r.Method == http.MethodPost {
			reply.status = http.StatusCreated
		}
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(reply.status)
	_, _ = rw.Write([]byte(reply.body))
}

func (suite *LauncherTestSuite) lines() []string {
	out := []string{}
	for _, call := range suite.calls {
		out = append(out, call.line)
	}
	return out
}

const (
	saPath  = "/api/v1/namespaces/durin-agents/serviceaccounts"
	podPath = "/api/v1/namespaces/durin-agents/pods"
)

func (suite *LauncherTestSuite) TestLaunchCreatesServiceAccountThenPod() {
	name, err := suite.launcher.Launch(context.Background(), testSpec())

	suite.Require().NoError(err)
	suite.Equal("agent-refund-user-a-order-1-validator-1-2", name)
	suite.Equal([]string{"POST " + saPath, "POST " + podPath}, suite.lines())
	suite.Equal("ServiceAccount", suite.calls[0].body["kind"])
	suite.Equal("agent-refund-user-a-order-1-validator-1", suite.calls[0].body["metadata"].(map[string]interface{})["name"])
	suite.Equal("Pod", suite.calls[1].body["kind"])
	suite.Equal(name, suite.calls[1].body["metadata"].(map[string]interface{})["name"])
	for _, header := range suite.authz {
		suite.Equal("Bearer "+launcherTestToken, header)
	}
}

func (suite *LauncherTestSuite) TestLaunchToleratesExistingServiceAccountAndPod() {
	suite.answers["POST "+saPath] = answerFor{status: http.StatusConflict, body: `{"kind":"Status","reason":"AlreadyExists"}`}
	suite.answers["POST "+podPath] = answerFor{status: http.StatusConflict, body: `{"kind":"Status","reason":"AlreadyExists"}`}

	name, err := suite.launcher.Launch(context.Background(), testSpec())

	suite.Require().NoError(err)
	suite.Equal("agent-refund-user-a-order-1-validator-1-2", name)

	suite.answers["POST "+podPath] = answerFor{status: http.StatusForbidden, body: `{"kind":"Status"}`}
	_, err = suite.launcher.Launch(context.Background(), testSpec())
	suite.Error(err)

	suite.calls = nil
	spec := testSpec()
	spec.AgentID = "Bad_ID"
	_, err = suite.launcher.Launch(context.Background(), spec)
	suite.ErrorIs(err, errs.ErrInvalidPodSpec)
	suite.Empty(suite.calls)
}

func (suite *LauncherTestSuite) TestStatusMapsPhasesAndNotFoundToGone() {
	pod := podPath + "/agent-x-1"
	cases := map[string]contracts.PodState{
		"Pending": contracts.PodPending, "Running": contracts.PodRunning, "Succeeded": contracts.PodSucceeded,
		"Failed": contracts.PodFailed, "Unknown": contracts.PodRunning, "": contracts.PodPending,
	}
	for phase, want := range cases {
		suite.answers["GET "+pod] = answerFor{status: http.StatusOK, body: `{"status":{"phase":"` + phase + `"}}`}

		state, err := suite.launcher.Status(context.Background(), "agent-x-1")

		suite.Require().NoError(err)
		suite.Equal(want, state, phase)
	}
	suite.answers["GET "+pod] = answerFor{status: http.StatusNotFound, body: `{"kind":"Status","reason":"NotFound"}`}
	state, err := suite.launcher.Status(context.Background(), "agent-x-1")
	suite.Require().NoError(err)
	suite.Equal(contracts.PodGone, state)

	suite.answers["GET "+pod] = answerFor{status: http.StatusInternalServerError, body: `{}`}
	_, err = suite.launcher.Status(context.Background(), "agent-x-1")
	suite.Error(err)
	_, err = suite.launcher.Status(context.Background(), "../secrets")
	suite.ErrorIs(err, errs.ErrInvalidPodSpec)
}

func (suite *LauncherTestSuite) TestDeleteToleratesNotFound() {
	suite.answers["DELETE "+podPath+"/agent-x-1"] = answerFor{status: http.StatusNotFound, body: `{}`}

	suite.NoError(suite.launcher.Delete(context.Background(), "agent-x-1"))
	suite.NoError(suite.launcher.Delete(context.Background(), "agent-x-2"))
	suite.Equal([]string{"DELETE " + podPath + "/agent-x-1", "DELETE " + podPath + "/agent-x-2"}, suite.lines())

	suite.answers["DELETE "+podPath+"/agent-x-3"] = answerFor{status: http.StatusForbidden, body: `{}`}
	suite.Error(suite.launcher.Delete(context.Background(), "agent-x-3"))
}

func (suite *LauncherTestSuite) TestReleaseDeletesPodsThenServiceAccount() {
	agentID := "refund-user-a-order-1-refund-1"
	list := "GET " + podPath + "?labelSelector=durin-agent%3D" + agentID
	suite.answers[list] = answerFor{status: http.StatusOK, body: `{"items":[
		{"metadata":{"name":"agent-refund-user-a-order-1-refund-1-1"}},
		{"metadata":{"name":"agent-refund-user-a-order-1-refund-1-2"}}]}`}
	suite.answers["DELETE "+podPath+"/agent-refund-user-a-order-1-refund-1-1"] = answerFor{status: http.StatusNotFound, body: `{}`}
	suite.answers["DELETE "+saPath+"/agent-"+agentID] = answerFor{status: http.StatusNotFound, body: `{}`}

	suite.Require().NoError(suite.launcher.Release(context.Background(), agentID))

	suite.Equal([]string{
		list,
		"DELETE " + podPath + "/agent-refund-user-a-order-1-refund-1-1",
		"DELETE " + podPath + "/agent-refund-user-a-order-1-refund-1-2",
		"DELETE " + saPath + "/agent-" + agentID,
	}, suite.lines())

	suite.calls = nil
	suite.ErrorIs(suite.launcher.Release(context.Background(), "x,app!=agent"), errs.ErrInvalidPodSpec)
	suite.Empty(suite.calls)
}

func (suite *LauncherTestSuite) TestNoTokenOrBodyInErrors() {
	canary := "canary-body-value-0042"
	suite.answers["POST "+saPath] = answerFor{status: http.StatusUnprocessableEntity, body: `{"message":"` + canary + `"}`}
	spec := testSpec()
	spec.Context = map[string]interface{}{"ticket_text": "context-canary-0099"}

	_, launchErr := suite.launcher.Launch(context.Background(), spec)
	suite.answers["GET "+podPath+"/agent-x-1"] = answerFor{status: http.StatusOK, body: `not json ` + canary}
	_, statusErr := suite.launcher.Status(context.Background(), "agent-x-1")
	suite.server.Close()
	unreachableErr := suite.launcher.Delete(context.Background(), "agent-x-1")

	for _, err := range []error{launchErr, statusErr, unreachableErr} {
		suite.Require().Error(err)
		for _, secret := range []string{launcherTestToken, canary, "context-canary-0099", "durin-gateway"} {
			suite.NotContains(err.Error(), secret)
		}
	}
}

func TestLauncherTestSuite(t *testing.T) {
	suite.Run(t, new(LauncherTestSuite))
}
