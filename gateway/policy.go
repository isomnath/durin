package gateway

import (
	"bytes"
	"fmt"
	"os"

	"go.yaml.in/yaml/v3"

	"github.com/isomnath/durin/contracts"
)

// Tool names of the policy catalog (api/policy.schema.json).
const (
	ToolPython = "python"
	ToolJQ     = "jq"
	ToolPandoc = "pandoc"
	ToolCurl   = "curl"
	ToolPayout = "payout"
	ToolBash   = "bash"
	ToolNode   = "node"
)

// neverGranted lists the tools no role may hold. The loader refuses a policy that grants one,
// and CheckTool denies them whatever the grant says.
var neverGranted = map[string]bool{ToolBash: true, ToolNode: true}

// Policy is the parsed policy/policy.yaml.
type Policy struct {
	Version             int                     `yaml:"version"`
	DefaultMaxToolCalls int                     `yaml:"default_max_tool_calls"`
	Tools               map[string]PolicyTool   `yaml:"tools"`
	Roles               map[string]PolicyRole   `yaml:"roles"`
	Tenants             map[string]PolicyTenant `yaml:"tenants"`
}

// PolicyTool is one tool kind and the executor that runs it.
type PolicyTool struct {
	Executor string `yaml:"executor"`
}

// PolicyRole is the grant template of one role. Zero MaxToolCalls means the policy default applies.
// Zero GrantTTLSeconds means no TTL. MaxSpawns caps how many children of this role one workflow may
// spawn. Zero, an absent max_spawns, means no cap: the file sets it on every role a role may spawn.
type PolicyRole struct {
	Tier            string   `yaml:"tier"`
	TokenBudget     int      `yaml:"token_budget"`
	Tools           []string `yaml:"tools"`
	MaySpawn        []string `yaml:"may_spawn"`
	MaxToolCalls    int      `yaml:"max_tool_calls"`
	GrantTTLSeconds int      `yaml:"grant_ttl_seconds"`
	MaxSpawns       int      `yaml:"max_spawns"`
	EndsOn          string   `yaml:"ends_on"`
}

// PolicyTenant is one tenant and its users.
type PolicyTenant struct {
	Users []string `yaml:"users"`
}

// LoadPolicy reads and checks the policy file. Unknown keys are an error. The schema itself lives in api/,
// which is not in the image, so PolicyTestSuite validates the file against it and the loader checks the
// rules the gateway relies on.
func LoadPolicy(path string) (Policy, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Policy{}, fmt.Errorf("gateway: read policy %s: %w", path, err)
	}
	return ParsePolicy(raw)
}

// ParsePolicy decodes and checks one policy document.
func ParsePolicy(raw []byte) (Policy, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	var policy Policy
	if err := decoder.Decode(&policy); err != nil {
		return Policy{}, fmt.Errorf("gateway: parse policy: %w", err)
	}
	if err := policy.check(); err != nil {
		return Policy{}, err
	}
	return policy, nil
}

func (policy Policy) check() error {
	if policy.Version != 1 {
		return fmt.Errorf("gateway: policy version %d, want 1", policy.Version)
	}
	if policy.DefaultMaxToolCalls < 1 {
		return fmt.Errorf("gateway: policy default_max_tool_calls must be at least 1")
	}
	if len(policy.Roles) == 0 || len(policy.Tenants) == 0 {
		return fmt.Errorf("gateway: policy needs roles and tenants")
	}
	for name, role := range policy.Roles {
		if role.Tier != contracts.TierLarge && role.Tier != contracts.TierSmall {
			return fmt.Errorf("gateway: role %s has unknown tier %q", name, role.Tier)
		}
		if role.TokenBudget < 1 || role.MaxToolCalls < 0 || role.GrantTTLSeconds < 0 || role.MaxSpawns < 0 {
			return fmt.Errorf("gateway: role %s has a negative or zero limit", name)
		}
		for _, tool := range role.Tools {
			if _, ok := policy.Tools[tool]; !ok {
				return fmt.Errorf("gateway: role %s grants unknown tool %s", name, tool)
			}
			if neverGranted[tool] {
				return fmt.Errorf("gateway: role %s grants %s, which no role may hold", name, tool)
			}
		}
		for _, child := range role.MaySpawn {
			if _, ok := policy.Roles[child]; !ok {
				return fmt.Errorf("gateway: role %s may spawn unknown role %s", name, child)
			}
		}
	}
	seen := map[string]string{}
	for tenant, entry := range policy.Tenants {
		for _, user := range entry.Users {
			if other, ok := seen[user]; ok {
				return fmt.Errorf("gateway: user %s is in tenants %s and %s", user, other, tenant)
			}
			seen[user] = tenant
		}
	}
	return nil
}

// tenantOf returns the tenant a user belongs to.
func (policy Policy) tenantOf(user string) (string, bool) {
	for tenant, entry := range policy.Tenants {
		for _, member := range entry.Users {
			if member == user {
				return tenant, true
			}
		}
	}
	return "", false
}
