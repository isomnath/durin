package gateway

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// Steps is the in-memory StepStore, keyed by agent ID, so a respawned pod with the same agent
// ID resumes. A durin restart loses it (known gap).
type Steps struct {
	mu     sync.Mutex
	agents map[string]*agentSteps
}

type agentSteps struct {
	last    int
	results map[int]map[string]interface{}
}

var _ StepStore = (*Steps)(nil)

// NewSteps builds an empty step store.
func NewSteps() *Steps {
	return &Steps{agents: map[string]*agentSteps{}}
}

// State returns the agent's last completed step and its results ordered by step. A fresh agent gets
// step 0 and an empty list.
func (s *Steps) State(_ context.Context, agentID string) (contracts.SelfStateResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := contracts.SelfStateResponse{Results: []contracts.StepResult{}}
	agent, ok := s.agents[agentID]
	if !ok {
		return state, nil
	}
	state.LastCompletedStep = agent.last
	for step, result := range agent.results {
		state.Results = append(state.Results, contracts.StepResult{Step: step, Result: copyMap(result)})
	}
	sort.Slice(state.Results, func(i, j int) bool { return state.Results[i].Step < state.Results[j].Step })
	return state, nil
}

// Record stores the result of step k and sets the last completed step to max(current, k). Recording a
// step again replaces its result. A step below 1 wraps errs.ErrInvalidRequest.
func (s *Steps) Record(_ context.Context, agentID string, req contracts.RecordStepRequest) error {
	if req.Step < 1 {
		return fmt.Errorf("%w: step %d is below 1", errs.ErrInvalidRequest, req.Step)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	agent, ok := s.agents[agentID]
	if !ok {
		agent = &agentSteps{results: map[int]map[string]interface{}{}}
		s.agents[agentID] = agent
	}
	agent.results[req.Step] = copyMap(req.Result)
	if req.Step > agent.last {
		agent.last = req.Step
	}
	return nil
}

// Forget drops the steps of the agent IDs.
func (s *Steps) Forget(_ context.Context, agentIDs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, agentID := range agentIDs {
		delete(s.agents, agentID)
	}
}

func copyMap(in map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
