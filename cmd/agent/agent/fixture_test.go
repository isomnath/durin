package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/viper"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/log"
)

// setupTestLog loads the base config from env and points log.Log at a buffer.
func setupTestLog(t *testing.T) *bytes.Buffer {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin-agent", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		t.Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	logs := &bytes.Buffer{}
	log.Log.SetOutput(logs)
	return logs
}

// answer is one scripted gateway answer.
type answer struct {
	status int
	body   string
}

func okData(data interface{}) answer {
	raw, _ := json.Marshal(contracts.BaseResponse{Success: true, Data: data})
	return answer{status: http.StatusOK, body: string(raw)}
}

func denyAnswer(status int, reason string) answer {
	raw, _ := json.Marshal(contracts.DenyResponse{
		Success: false, Error: &contracts.Err{Message: "refused"}, Reason: reason, AuditID: "aud-000001",
	})
	return answer{status: status, body: string(raw)}
}

func errorAnswer(status int) answer {
	return answer{status: status, body: `{"success":false,"error":{"message":"failed"}}`}
}

func modelTurn(content string, calls ...contracts.ToolCall) answer {
	return okData(contracts.ModelCompleteResponse{
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: content},
		ToolCalls: calls,
		Usage:     contracts.Usage{TokensIn: 120, TokensOut: 130},
	})
}

type toolCall struct {
	name string
	req  contracts.ToolCallRequest
}

// fakeGateway is an httptest gateway with scripted answers. It records every request.
type fakeGateway struct {
	mu            sync.Mutex
	state         contracts.SelfStateResponse
	stateAnswer   *answer
	modelAnswers  []answer
	toolAnswers   map[string]answer
	spawnAnswer   answer
	stepAnswer    *answer
	modelRequests []contracts.ModelCompleteRequest
	toolCalls     []toolCall
	spawns        []contracts.SpawnRequest
	steps         []contracts.RecordStepRequest
	paths         []string
	authz         []string
}

func newFakeGateway() *fakeGateway {
	return &fakeGateway{
		state:       contracts.SelfStateResponse{Results: []contracts.StepResult{}},
		toolAnswers: map[string]answer{},
	}
}

func (g *fakeGateway) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.paths = append(g.paths, r.Method+" "+r.URL.Path)
	g.authz = append(g.authz, r.Header.Get("Authorization"))

	reply := errorAnswer(http.StatusNotFound)
	switch {
	case r.URL.Path == pathSelfState:
		reply = okData(g.state)
		if g.stateAnswer != nil {
			reply = *g.stateAnswer
		}
	case r.URL.Path == pathModelComplete:
		req := contracts.ModelCompleteRequest{}
		_ = json.Unmarshal(raw, &req)
		g.modelRequests = append(g.modelRequests, req)
		reply = errorAnswer(http.StatusInternalServerError)
		if len(g.modelAnswers) > 0 {
			reply = g.modelAnswers[0]
			g.modelAnswers = g.modelAnswers[1:]
		}
	case r.URL.Path == pathSpawn:
		req := contracts.SpawnRequest{}
		_ = json.Unmarshal(raw, &req)
		g.spawns = append(g.spawns, req)
		reply = g.spawnAnswer
	case r.URL.Path == pathSelfSteps:
		req := contracts.RecordStepRequest{}
		_ = json.Unmarshal(raw, &req)
		g.steps = append(g.steps, req)
		reply = answer{status: http.StatusOK, body: `{"success":true}`}
		if g.stepAnswer != nil {
			reply = *g.stepAnswer
		}
	case strings.HasPrefix(r.URL.Path, pathToolPrefix) && strings.HasSuffix(r.URL.Path, pathToolSuffix):
		name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, pathToolPrefix), pathToolSuffix)
		req := contracts.ToolCallRequest{}
		_ = json.Unmarshal(raw, &req)
		g.toolCalls = append(g.toolCalls, toolCall{name: name, req: req})
		if scripted, ok := g.toolAnswers[name]; ok {
			reply = scripted
		}
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(reply.status)
	_, _ = rw.Write([]byte(reply.body))
}
