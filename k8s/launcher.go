package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// The fixed shape of every agent pod.
const (
	agentAppLabel        = "agent"
	agentContainerName   = "agent"
	tokenVolumeName      = "gateway-token"
	tokenMountPath       = "/var/run/durin/gateway-token"
	tokenFileName        = "token"
	tokenExpirySeconds   = 600
	terminationGraceSecs = 5
	nonRootID            = 65532
	maxPodNameLength     = 63

	// agentAppName is APP_NAME of every agent. The agent has no listener: the health path and the
	// three ports are set only because config.LoadBaseConfig requires them (as for the executors).
	agentAppName        = "durin-agent"
	agentHealthPath     = "/ping"
	agentAPIPort        = "8080"
	agentGatewayPort    = "8081"
	agentMetricsPort    = "9090"
	agentTokenFileValue = tokenMountPath + "/" + tokenFileName
)

// Label keys of agent pods and service accounts. Values carry the agent ID, never the pod name.
const (
	LabelApp      = "app"
	LabelAgent    = "durin-agent"
	LabelRole     = "durin-role"
	LabelWorkflow = "durin-workflow"
	LabelUser     = "durin-user"
	LabelTenant   = "durin-tenant"
	LabelAttempt  = "durin-attempt"
)

var (
	agentIDPattern = regexp.MustCompile(contracts.AgentIDPattern)
	// podNamePattern is a DNS label, the only pod name Status and Delete put into a path.
	podNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// LauncherConfig holds the values the launcher puts into every agent pod. Namespace and TokenAudience
// are the gateway's GATEWAY_AGENT_NAMESPACE and GATEWAY_TOKEN_AUDIENCE, so the two sides cannot drift.
// ImageTag and GatewayURL are ORCHESTRATION_AGENT_IMAGE_TAG and ORCHESTRATION_AGENT_GATEWAY_URL. The
// App values are durin's own APP_VERSION, APP_ENVIRONMENT and APP_LOG_LEVEL.
type LauncherConfig struct {
	Namespace      string
	TokenAudience  string
	ImageTag       string
	GatewayURL     string
	AppVersion     string
	AppEnvironment string
	AppLogLevel    string
}

// Launcher starts, watches and deletes agent pods on the Kubernetes API with durin's own service
// account. It implements activities.PodLauncher. It uses only the verbs of the durin-agent-launcher
// Role: pods create, get, list, delete and serviceaccounts create, delete.
type Launcher struct {
	client *Client
	cfg    LauncherConfig
}

// NewLauncher builds the launcher.
func NewLauncher(client *Client, cfg LauncherConfig) *Launcher {
	return &Launcher{client: client, cfg: cfg}
}

// Client is the Kubernetes API client the launcher calls.
func (l *Launcher) Client() *Client {
	return l.client
}

// Launch creates the agent's service account (an existing one is fine), then the pod of this attempt
// (an existing pod of the same name returns its name, so a retried attempt is idempotent).
func (l *Launcher) Launch(ctx context.Context, spec contracts.AgentPodSpec) (string, error) {
	pod, err := l.podManifest(spec)
	if err != nil {
		return "", err
	}
	if err := l.create(ctx, l.namespacePath("serviceaccounts"), l.serviceAccountManifest(spec)); err != nil {
		return "", err
	}
	if err := l.create(ctx, l.namespacePath("pods"), pod); err != nil {
		return "", err
	}
	return contracts.AgentPodName(spec.AgentID, spec.Attempt), nil
}

// Status maps the pod phase to a PodState. A pod that does not exist is gone.
func (l *Launcher) Status(ctx context.Context, podName string) (contracts.PodState, error) {
	if !podNamePattern.MatchString(podName) {
		return "", fmt.Errorf("%w: pod name is not a DNS label", errs.ErrInvalidPodSpec)
	}
	path := l.namespacePath("pods") + "/" + podName
	status, answer, err := l.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	if status == http.StatusNotFound {
		return contracts.PodGone, nil
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("k8s: API server answered %d for %s", status, path)
	}
	pod := struct {
		Status struct {
			Phase string `json:"phase"`
		} `json:"status"`
	}{}
	if err := json.Unmarshal(answer, &pod); err != nil {
		return "", fmt.Errorf("k8s: decode answer for %s", path)
	}
	switch pod.Status.Phase {
	case "Running", "Unknown":
		// Unknown is a lost node. RunAgent's heartbeat and start-to-close timeouts bound the wait.
		return contracts.PodRunning, nil
	case "Succeeded":
		return contracts.PodSucceeded, nil
	case "Failed":
		return contracts.PodFailed, nil
	default:
		return contracts.PodPending, nil
	}
}

// Delete deletes one pod. A pod that does not exist is fine.
func (l *Launcher) Delete(ctx context.Context, podName string) error {
	if !podNamePattern.MatchString(podName) {
		return fmt.Errorf("%w: pod name is not a DNS label", errs.ErrInvalidPodSpec)
	}
	return l.delete(ctx, l.namespacePath("pods")+"/"+podName)
}

// Release deletes every pod labelled durin-agent=<agent_id>, one by name (the Role has no
// deletecollection), then the agent's service account. Missing ones are fine.
func (l *Launcher) Release(ctx context.Context, agentID string) error {
	if !agentIDPattern.MatchString(agentID) {
		return fmt.Errorf("%w: agent ID outside the pattern", errs.ErrInvalidPodSpec)
	}
	path := l.namespacePath("pods") + "?labelSelector=" + url.QueryEscape(LabelAgent+"="+agentID)
	status, answer, err := l.client.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("k8s: API server answered %d for %s", status, l.namespacePath("pods"))
	}
	list := struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}{}
	if err := json.Unmarshal(answer, &list); err != nil {
		return fmt.Errorf("k8s: decode answer for %s", l.namespacePath("pods"))
	}
	for _, item := range list.Items {
		if err := l.Delete(ctx, item.Metadata.Name); err != nil {
			return err
		}
	}
	return l.delete(ctx, l.namespacePath("serviceaccounts")+"/"+contracts.AgentServiceAccount(agentID))
}

func (l *Launcher) namespacePath(resource string) string {
	return "/api/v1/namespaces/" + l.cfg.Namespace + "/" + resource
}

// create posts an object. 201, 200, 202 and 409 (it exists) are fine.
func (l *Launcher) create(ctx context.Context, path string, object interface{}) error {
	status, _, err := l.client.do(ctx, http.MethodPost, path, object)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusCreated, http.StatusOK, http.StatusAccepted, http.StatusConflict:
		return nil
	default:
		return fmt.Errorf("k8s: API server answered %d for %s", status, path)
	}
}

// delete deletes an object. 200, 202 and 404 are fine.
func (l *Launcher) delete(ctx context.Context, path string) error {
	status, _, err := l.client.do(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK, http.StatusAccepted, http.StatusNotFound:
		return nil
	default:
		return fmt.Errorf("k8s: API server answered %d for %s", status, path)
	}
}

// validate refuses a spec the launcher must not start: an agent ID outside contracts.AgentIDPattern, a
// role outside the catalog (the image name comes from it), an attempt below 1, a pod name longer than
// 63, or an Image other than agent-<role>:<tag> (the launcher sets the image itself).
func (l *Launcher) validate(spec contracts.AgentPodSpec) error {
	if !agentIDPattern.MatchString(spec.AgentID) {
		return fmt.Errorf("%w: agent ID outside the pattern", errs.ErrInvalidPodSpec)
	}
	if !inCatalog(spec.Role) {
		return fmt.Errorf("%w: role outside the catalog", errs.ErrInvalidPodSpec)
	}
	if spec.Attempt < 1 {
		return fmt.Errorf("%w: attempt below 1", errs.ErrInvalidPodSpec)
	}
	if len(contracts.AgentPodName(spec.AgentID, spec.Attempt)) > maxPodNameLength {
		return fmt.Errorf("%w: pod name longer than %d", errs.ErrInvalidPodSpec, maxPodNameLength)
	}
	if spec.Image != "" && spec.Image != l.image(spec.Role) {
		return fmt.Errorf("%w: image is not the role image", errs.ErrInvalidPodSpec)
	}
	return nil
}

func inCatalog(role string) bool {
	for _, known := range contracts.Roles {
		if role == known {
			return true
		}
	}
	return false
}

func (l *Launcher) image(role string) string {
	return "agent-" + role + ":" + l.cfg.ImageTag
}

func (l *Launcher) labels(spec contracts.AgentPodSpec) map[string]string {
	return map[string]string{
		LabelApp:      agentAppLabel,
		LabelAgent:    spec.AgentID,
		LabelRole:     spec.Role,
		LabelWorkflow: spec.WorkflowID,
		LabelUser:     spec.UserID,
		LabelTenant:   spec.Tenant,
	}
}

func (l *Launcher) serviceAccountManifest(spec contracts.AgentPodSpec) map[string]interface{} {
	return map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ServiceAccount",
		"metadata": map[string]interface{}{
			"name":      contracts.AgentServiceAccount(spec.AgentID),
			"namespace": l.cfg.Namespace,
			"labels":    l.labels(spec),
		},
		"automountServiceAccountToken": false,
	}
}

// podManifest builds the exact agent pod. It holds no Secret, no valueFrom, no envFrom and no
// token but the agent's own projected one.
func (l *Launcher) podManifest(spec contracts.AgentPodSpec) (map[string]interface{}, error) {
	if err := l.validate(spec); err != nil {
		return nil, err
	}
	agentContext := spec.Context
	if agentContext == nil {
		agentContext = map[string]interface{}{}
	}
	rawContext, err := json.Marshal(agentContext)
	if err != nil {
		return nil, fmt.Errorf("%w: context is not JSON", errs.ErrInvalidPodSpec)
	}
	labels := l.labels(spec)
	labels[LabelAttempt] = strconv.Itoa(spec.Attempt)

	env := []map[string]string{
		{"name": "APP_NAME", "value": agentAppName},
		{"name": "APP_VERSION", "value": l.cfg.AppVersion},
		{"name": "APP_ENVIRONMENT", "value": l.cfg.AppEnvironment},
		{"name": "APP_LOG_LEVEL", "value": l.cfg.AppLogLevel},
		{"name": "APP_HEALTH_CHECK_API_PATH", "value": agentHealthPath},
		{"name": "APP_API_PORT", "value": agentAPIPort},
		{"name": "APP_GATEWAY_PORT", "value": agentGatewayPort},
		{"name": "APP_METRICS_PORT", "value": agentMetricsPort},
		{"name": "AGENT_ID", "value": spec.AgentID},
		{"name": "AGENT_GATEWAY_URL", "value": l.cfg.GatewayURL},
		{"name": "AGENT_TOKEN_FILE", "value": agentTokenFileValue},
		{"name": "AGENT_CONTEXT", "value": string(rawContext)},
	}

	return map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata": map[string]interface{}{
			"name":      contracts.AgentPodName(spec.AgentID, spec.Attempt),
			"namespace": l.cfg.Namespace,
			"labels":    labels,
		},
		"spec": map[string]interface{}{
			"serviceAccountName":            contracts.AgentServiceAccount(spec.AgentID),
			"automountServiceAccountToken":  false,
			"restartPolicy":                 "Never",
			"terminationGracePeriodSeconds": terminationGraceSecs,
			"securityContext": map[string]interface{}{
				"runAsNonRoot":   true,
				"runAsUser":      nonRootID,
				"runAsGroup":     nonRootID,
				"seccompProfile": map[string]interface{}{"type": "RuntimeDefault"},
			},
			"containers": []interface{}{
				map[string]interface{}{
					"name":            agentContainerName,
					"image":           l.image(spec.Role),
					"imagePullPolicy": "Never",
					"env":             env,
					"securityContext": map[string]interface{}{
						"readOnlyRootFilesystem":   true,
						"allowPrivilegeEscalation": false,
						"capabilities":             map[string]interface{}{"drop": []string{"ALL"}},
					},
					"resources": map[string]interface{}{
						"requests": map[string]string{"cpu": "50m", "memory": "32Mi"},
						"limits":   map[string]string{"cpu": "200m", "memory": "64Mi"},
					},
					"volumeMounts": []interface{}{
						map[string]interface{}{"name": tokenVolumeName, "mountPath": tokenMountPath, "readOnly": true},
					},
				},
			},
			"volumes": []interface{}{
				map[string]interface{}{
					"name": tokenVolumeName,
					"projected": map[string]interface{}{
						"sources": []interface{}{
							map[string]interface{}{
								"serviceAccountToken": map[string]interface{}{
									"audience":          l.cfg.TokenAudience,
									"expirationSeconds": tokenExpirySeconds,
									"path":              tokenFileName,
								},
							},
						},
					},
				},
			},
		},
	}, nil
}
