package k8s

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/temporal/activities"
)

var _ activities.PodLauncher = (*Launcher)(nil)

func testLauncherConfig() LauncherConfig {
	return LauncherConfig{
		Namespace:      "durin-agents",
		TokenAudience:  "durin-gateway",
		ImageTag:       "dev",
		GatewayURL:     "http://durin.durin-system.svc.cluster.local:8081",
		AppVersion:     "0.0.1",
		AppEnvironment: "local",
		AppLogLevel:    "info",
	}
}

func testSpec() contracts.AgentPodSpec {
	return contracts.AgentPodSpec{
		WorkflowID: "refund-user-a-order-1",
		AgentID:    "refund-user-a-order-1-validator-1",
		Role:       contracts.RoleValidator,
		UserID:     "user-a",
		Tenant:     "acme",
		Attempt:    2,
		Context:    map[string]interface{}{"order_id": "order-1"},
	}
}

type LauncherPodSpecTestSuite struct {
	suite.Suite
	launcher *Launcher
	pod      map[string]interface{}
	podJSON  string
}

func (suite *LauncherPodSpecTestSuite) SetupTest() {
	suite.launcher = NewLauncher(nil, testLauncherConfig())
	manifest, err := suite.launcher.podManifest(testSpec())
	suite.Require().NoError(err)
	raw, err := json.Marshal(manifest)
	suite.Require().NoError(err)
	suite.podJSON = string(raw)
	suite.pod = map[string]interface{}{}
	suite.Require().NoError(json.Unmarshal(raw, &suite.pod))
}

func (suite *LauncherPodSpecTestSuite) podSpec() map[string]interface{} {
	return suite.pod["spec"].(map[string]interface{})
}

func (suite *LauncherPodSpecTestSuite) container() map[string]interface{} {
	containers := suite.podSpec()["containers"].([]interface{})
	suite.Require().Len(containers, 1)
	return containers[0].(map[string]interface{})
}

func (suite *LauncherPodSpecTestSuite) TestPodSpecHasNoSecretVolumeAndNoSecretEnv() {
	for _, forbidden := range []string{`"secret"`, "secretKeyRef", "secretRef", "valueFrom", "envFrom", "hostNetwork",
		"hostPath", "configMap"} {
		suite.NotContains(suite.podJSON, forbidden)
	}
	names := []string{}
	for _, item := range suite.container()["env"].([]interface{}) {
		entry := item.(map[string]interface{})
		suite.Len(entry, 2, "env entry has only name and a literal value")
		_, isString := entry["value"].(string)
		suite.True(isString)
		names = append(names, entry["name"].(string))
	}
	suite.Equal([]string{"APP_NAME", "APP_VERSION", "APP_ENVIRONMENT", "APP_LOG_LEVEL", "APP_HEALTH_CHECK_API_PATH",
		"APP_API_PORT", "APP_GATEWAY_PORT", "APP_METRICS_PORT", "AGENT_ID", "AGENT_GATEWAY_URL", "AGENT_TOKEN_FILE",
		"AGENT_CONTEXT"}, names)
	suite.JSONEq(`[
		{"name":"APP_NAME","value":"durin-agent"},
		{"name":"APP_VERSION","value":"0.0.1"},
		{"name":"APP_ENVIRONMENT","value":"local"},
		{"name":"APP_LOG_LEVEL","value":"info"},
		{"name":"APP_HEALTH_CHECK_API_PATH","value":"/ping"},
		{"name":"APP_API_PORT","value":"8080"},
		{"name":"APP_GATEWAY_PORT","value":"8081"},
		{"name":"APP_METRICS_PORT","value":"9090"},
		{"name":"AGENT_ID","value":"refund-user-a-order-1-validator-1"},
		{"name":"AGENT_GATEWAY_URL","value":"http://durin.durin-system.svc.cluster.local:8081"},
		{"name":"AGENT_TOKEN_FILE","value":"/var/run/durin/gateway-token/token"},
		{"name":"AGENT_CONTEXT","value":"{\"order_id\":\"order-1\"}"}
	]`, mustJSON(suite.container()["env"]))
}

func (suite *LauncherPodSpecTestSuite) TestPodSpecUsesThePerAgentServiceAccountWithoutAutomount() {
	suite.Equal("agent-refund-user-a-order-1-validator-1", suite.podSpec()["serviceAccountName"])
	suite.Equal(false, suite.podSpec()["automountServiceAccountToken"])
	sa := suite.launcher.serviceAccountManifest(testSpec())
	suite.JSONEq(`{"apiVersion":"v1","kind":"ServiceAccount","automountServiceAccountToken":false,
		"metadata":{"name":"agent-refund-user-a-order-1-validator-1","namespace":"durin-agents",
		"labels":{"app":"agent","durin-agent":"refund-user-a-order-1-validator-1","durin-role":"validator",
		"durin-workflow":"refund-user-a-order-1","durin-user":"user-a","durin-tenant":"acme"}}}`, mustJSON(sa))
}

func (suite *LauncherPodSpecTestSuite) TestPodSpecMountsOnlyTheProjectedTokenWithGatewayAudience() {
	suite.JSONEq(`[{"name":"gateway-token","projected":{"sources":[{"serviceAccountToken":
		{"audience":"durin-gateway","expirationSeconds":600,"path":"token"}}]}}]`, mustJSON(suite.podSpec()["volumes"]))
	suite.JSONEq(`[{"name":"gateway-token","mountPath":"/var/run/durin/gateway-token","readOnly":true}]`,
		mustJSON(suite.container()["volumeMounts"]))
}

func (suite *LauncherPodSpecTestSuite) TestPodSpecIsNonRootReadOnlyWithLimits() {
	suite.JSONEq(`{"runAsNonRoot":true,"runAsUser":65532,"runAsGroup":65532,"seccompProfile":{"type":"RuntimeDefault"}}`,
		mustJSON(suite.podSpec()["securityContext"]))
	suite.JSONEq(`{"readOnlyRootFilesystem":true,"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}}`,
		mustJSON(suite.container()["securityContext"]))
	suite.JSONEq(`{"requests":{"cpu":"50m","memory":"32Mi"},"limits":{"cpu":"200m","memory":"64Mi"}}`,
		mustJSON(suite.container()["resources"]))
	suite.Equal("agent", suite.container()["name"])
	suite.Equal("agent-validator:dev", suite.container()["image"])
	suite.Equal("Never", suite.container()["imagePullPolicy"])
}

func (suite *LauncherPodSpecTestSuite) TestPodSpecHasRestartPolicyNeverAndAgentLabels() {
	suite.Equal("Never", suite.podSpec()["restartPolicy"])
	suite.Equal(float64(5), suite.podSpec()["terminationGracePeriodSeconds"])
	suite.NotContains(suite.podSpec(), "hostNetwork")
	metadata := suite.pod["metadata"].(map[string]interface{})
	suite.Equal("durin-agents", metadata["namespace"])
	suite.JSONEq(`{"app":"agent","durin-agent":"refund-user-a-order-1-validator-1","durin-role":"validator",
		"durin-workflow":"refund-user-a-order-1","durin-user":"user-a","durin-tenant":"acme","durin-attempt":"2"}`,
		mustJSON(metadata["labels"]))
}

func (suite *LauncherPodSpecTestSuite) TestPodNameIsAgentIDAndAttempt() {
	metadata := suite.pod["metadata"].(map[string]interface{})
	suite.Equal("agent-refund-user-a-order-1-validator-1-2", metadata["name"])
	longest := testSpec()
	longest.AgentID = "refund-user-" + strings.Repeat("a", 10) + "-order-" + strings.Repeat("b", 10) + "-resolution-10"
	longest.Role = contracts.RoleResolution
	longest.Attempt = 9
	suite.Len(longest.AgentID, 53)
	manifest, err := suite.launcher.podManifest(longest)
	suite.Require().NoError(err)
	name := manifest["metadata"].(map[string]interface{})["name"].(string)
	suite.Equal("agent-"+longest.AgentID+"-9", name)
	suite.LessOrEqual(len(name), 63)
	// AgentIDPattern allows 54 characters, so only a three-digit attempt passes 63.
	longest.AgentID += "x"
	longest.Attempt = 100
	_, err = suite.launcher.podManifest(longest)
	suite.ErrorIs(err, errs.ErrInvalidPodSpec)
}

func (suite *LauncherPodSpecTestSuite) TestRefusesAnAgentIDOutsideThePattern() {
	for _, bad := range []string{"", "Refund-user-a", "-refund", "refund_user", "refund/../x", strings.Repeat("a", 55)} {
		spec := testSpec()
		spec.AgentID = bad
		_, err := suite.launcher.podManifest(spec)
		suite.ErrorIs(err, errs.ErrInvalidPodSpec, bad)
	}
	spec := testSpec()
	spec.Role = "admin"
	_, err := suite.launcher.podManifest(spec)
	suite.ErrorIs(err, errs.ErrInvalidPodSpec)
	spec = testSpec()
	spec.Image = "evil:latest"
	_, err = suite.launcher.podManifest(spec)
	suite.ErrorIs(err, errs.ErrInvalidPodSpec)
	spec = testSpec()
	spec.Attempt = 0
	_, err = suite.launcher.podManifest(spec)
	suite.ErrorIs(err, errs.ErrInvalidPodSpec)
}

func mustJSON(value interface{}) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestLauncherPodSpecTestSuite(t *testing.T) {
	suite.Run(t, new(LauncherPodSpecTestSuite))
}
