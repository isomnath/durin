package k8s

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type TokenReviewTestSuite struct {
	suite.Suite
	server    *httptest.Server
	tokenPath string
	caPath    string
	reviewer  *TokenReviewer

	mu       sync.Mutex
	requests []map[string]interface{}
	authz    []string
	status   int
	answer   string
}

func (suite *TokenReviewTestSuite) SetupTest() {
	suite.requests = nil
	suite.authz = nil
	suite.status = http.StatusCreated
	suite.answer = `{"status":{"authenticated":true,"user":{"username":"system:serviceaccount:durin-agents:agent-x"},` +
		`"audiences":["durin-gateway"]}}`
	suite.server = httptest.NewTLSServer(http.HandlerFunc(suite.handle))

	dir := suite.T().TempDir()
	suite.tokenPath = filepath.Join(dir, "token")
	suite.caPath = filepath.Join(dir, "ca.crt")
	suite.Require().NoError(os.WriteFile(suite.tokenPath, []byte("durin-own-sa-token\n"), 0o600))
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: suite.server.Certificate().Raw})
	suite.Require().NoError(os.WriteFile(suite.caPath, caPEM, 0o600))

	client, err := NewClient(suite.server.URL, suite.tokenPath, suite.caPath, 2*time.Second)
	suite.Require().NoError(err)
	suite.reviewer = NewTokenReviewer(client, "durin-gateway")
}

func (suite *TokenReviewTestSuite) TearDownTest() {
	suite.server.Close()
}

func (suite *TokenReviewTestSuite) handle(rw http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := map[string]interface{}{}
	_ = json.Unmarshal(raw, &body)
	suite.mu.Lock()
	suite.requests = append(suite.requests, body)
	suite.authz = append(suite.authz, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
	status, answer := suite.status, suite.answer
	suite.mu.Unlock()
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_, _ = rw.Write([]byte(answer))
}

func (suite *TokenReviewTestSuite) TestReviewSendsDurinGatewayAudience() {
	username, err := suite.reviewer.Review(context.Background(), "agent-token")

	suite.Require().NoError(err)
	suite.Equal("system:serviceaccount:durin-agents:agent-x", username)
	suite.Require().Len(suite.requests, 1)
	suite.Equal(map[string]interface{}{
		"apiVersion": "authentication.k8s.io/v1",
		"kind":       "TokenReview",
		"spec": map[string]interface{}{
			"token":     "agent-token",
			"audiences": []interface{}{"durin-gateway"},
		},
	}, suite.requests[0])
	suite.Equal([]string{"POST /apis/authentication.k8s.io/v1/tokenreviews Bearer durin-own-sa-token"}, suite.authz)
}

func (suite *TokenReviewTestSuite) TestReviewRejectsUnauthenticated() {
	suite.answer = `{"status":{"authenticated":false,"error":"invalid bearer token"}}`

	username, err := suite.reviewer.Review(context.Background(), "garbage")

	suite.Error(err)
	suite.Equal("", username)
	suite.NotContains(err.Error(), "garbage")
}

func (suite *TokenReviewTestSuite) TestReviewRejectsWrongAudience() {
	suite.answer = `{"status":{"authenticated":true,"user":{"username":"system:serviceaccount:durin-agents:agent-x"},` +
		`"audiences":["not-durin-gateway"]}}`

	username, err := suite.reviewer.Review(context.Background(), "agent-token")

	suite.Error(err)
	suite.Equal("", username)
}

func (suite *TokenReviewTestSuite) TestReviewRejectsAnswerWithoutAudiences() {
	suite.answer = `{"status":{"authenticated":true,"user":{"username":"system:serviceaccount:durin-agents:agent-x"}}}`

	_, err := suite.reviewer.Review(context.Background(), "agent-token")

	suite.Error(err)
}

func (suite *TokenReviewTestSuite) TestReviewFailsClosedWhenAPIUnreachable() {
	suite.server.Close()

	username, err := suite.reviewer.Review(context.Background(), "agent-token")

	suite.Error(err)
	suite.Equal("", username)
	suite.NotContains(err.Error(), "agent-token")
}

func (suite *TokenReviewTestSuite) TestReviewFailsClosedOnErrorStatus() {
	suite.status = http.StatusForbidden
	suite.answer = `{"kind":"Status","status":"Failure"}`

	_, err := suite.reviewer.Review(context.Background(), "agent-token")

	suite.Error(err)
}

func (suite *TokenReviewTestSuite) TestReviewFailsClosedWithoutClusterCA() {
	client, err := NewClient(suite.server.URL, suite.tokenPath, filepath.Join(suite.T().TempDir(), "absent"), time.Second)
	suite.Require().NoError(err)

	_, err = NewTokenReviewer(client, "durin-gateway").Review(context.Background(), "agent-token")

	suite.Error(err)
	suite.Empty(suite.requests)
}

func (suite *TokenReviewTestSuite) TestReviewFailsClosedWithoutOwnToken() {
	client, err := NewClient(suite.server.URL, filepath.Join(suite.T().TempDir(), "absent"), suite.caPath, time.Second)
	suite.Require().NoError(err)

	_, err = NewTokenReviewer(client, "durin-gateway").Review(context.Background(), "agent-token")

	suite.Error(err)
	suite.Empty(suite.requests)
}

func (suite *TokenReviewTestSuite) TestReviewRejectsEmptyTokenWithoutCallingAPI() {
	_, err := suite.reviewer.Review(context.Background(), "")

	suite.Error(err)
	suite.Empty(suite.requests)
}

func (suite *TokenReviewTestSuite) TestNewClientRefusesURLThatIsNotHTTPS() {
	for _, baseURL := range []string{"http://kubernetes.default.svc", "kubernetes.default.svc", "HTTP://10.96.0.1:443",
		"https://", "ftp://kubernetes.default.svc", "", "https://%zz"} {
		client, err := NewClient(baseURL, suite.tokenPath, suite.caPath, time.Second)

		suite.EqualError(err, fmt.Sprintf("k8s: GATEWAY_KUBERNETES_URL %q is not an https URL with a host", baseURL), baseURL)
		suite.Nil(client, baseURL)
	}
	client, err := NewClient("https://kubernetes.default.svc", suite.tokenPath, suite.caPath, time.Second)
	suite.NoError(err)
	suite.NotNil(client)
}

func TestTokenReviewTestSuite(t *testing.T) {
	suite.Run(t, new(TokenReviewTestSuite))
}
