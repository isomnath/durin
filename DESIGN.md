# Durin design

Durin is a refund system in which AI agents run as Kubernetes pods. Every model call, tool call and spawn passes one authorization gateway. This document describes what runs today and where it stops short of the brief.

Legend: **built** runs in this repository, **faked** is a stand-in, and **design only** is described but not built. Anything without a label is built.

**Contents:** [Architecture](#architecture) · [Sandbox](#sandbox-design) · [Model router](#model-router) · [Scaling and cost](#scaling-and-cost) · [Failure modes](#failure-modes) · [Decisions](#hardest-decisions-and-trade-offs) · [Cut](#what-was-cut) · [Slice](#why-this-slice-and-where-it-stops)

## Architecture

### A. System diagram, trust boundaries and tenant isolation

Each group is a Kubernetes namespace, and the dark blue gateway is the only door out of the agent namespace.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"fontSize": "14px", "textColor": "#111827", "primaryTextColor": "#111827", "lineColor": "#6b7280", "edgeLabelBackground": "#e5e7eb"}}}%%
flowchart TB
  client["Client"]:::ext
  subgraph sys["durin-system: trusted, holds the secrets"]
    api["Refund API :8080"]:::trusted
    temporal[("Temporal dev server")]:::store
    worker["Workflow worker<br/>and pod launcher"]:::trusted
    gw["Gateway :8081<br/>tenant and user isolation<br/>identity, grant, budget,<br/>inject, scrub, audit"]:::gate
    router["Model router"]:::trusted
  end
  subgraph agents["durin-agents: untrusted, no secret"]
    pod["Agent pods<br/>one per agent"]:::untrusted
  end
  subgraph exec["durin-exec: sandbox"]
    ex["Executors<br/>scripts, cli, egress"]:::sandbox
    mock["Mock payment provider<br/>(faked)"]:::sandbox
  end
  subgraph obs["durin-obs"]
    vm[("VictoriaMetrics<br/>and Grafana")]:::store
  end
  lm["LM Studio on the host"]:::ext
  anth["Anthropic API"]:::ext

  client --> api --> temporal --> worker
  worker -->|"creates"| pod
  pod -->|"mTLS, 8081 only"| gw
  gw --> router
  gw --> ex
  gw -->|"payout, injected key"| mock
  ex -->|"egress only"| mock
  router --> lm
  router --> anth
  vm -->|"scrape"| gw

  classDef trusted fill:#dbeafe,stroke:#2563eb,color:#0b2545
  classDef gate fill:#1d4ed8,stroke:#93c5fd,color:#ffffff,stroke-width:3px
  classDef untrusted fill:#fee2e2,stroke:#dc2626,color:#5f0f0f
  classDef sandbox fill:#fef3c7,stroke:#d97706,color:#4a2c00
  classDef ext fill:#ede9fe,stroke:#7c3aed,color:#2e1065
  classDef store fill:#dcfce7,stroke:#16a34a,color:#0b3d1c
  style sys fill:#eff6ff,stroke:#2563eb,color:#0b2545
  style agents fill:#fef2f2,stroke:#dc2626,color:#5f0f0f
  style exec fill:#fffbeb,stroke:#d97706,color:#4a2c00
  style obs fill:#f0fdf4,stroke:#16a34a,color:#0b3d1c
  linkStyle default stroke:#6b7280,stroke-width:2px
```

Colours: blue is the trusted control plane, dark blue is the isolation point, red is untrusted agents, amber is the sandbox, green is a data store, and violet is outside the cluster.

One Go binary, `durin` ([cmd/durin](cmd/durin)), serves the refund API, the gateway and the metrics with `/audit`. An agent pod holds its own projected service account token and nothing else. Istio strict mTLS with AuthorizationPolicies ([deploy/istio](deploy/istio)) and default-deny NetworkPolicies ([deploy/k8s/networkpolicies.yaml](deploy/k8s/networkpolicies.yaml)) let it reach only gateway port 8081. A grant names one user and one tenant, a call that names another user is denied as `cross_user`, and every JSON tool result passes the drop scrub, which removes records of another user.

### B. Tool call path

The agent sees only the first and the last arrow.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"fontSize": "14px", "actorBkg": "#dbeafe", "actorBorder": "#2563eb", "actorTextColor": "#0b2545", "actorLineColor": "#6b7280", "signalColor": "#374151", "signalTextColor": "#111827", "noteBkgColor": "#fef3c7", "noteBorderColor": "#d97706", "noteTextColor": "#4a2c00"}}}%%
sequenceDiagram
  participant A as Agent pod
  participant G as Gateway
  participant K as Kubernetes API
  participant X as Executor or payout
  rect rgb(241, 245, 249)
    A->>G: tool call with projected token
    G->>K: TokenReview
    K-->>G: service account
    Note over G: check Istio peer identity
    Note over G: cap, expiry, grant, user scope
    Note over G: scope args, inject credential
    G->>X: run with key as a header
    X-->>G: raw result
    Note over G: redact, drop other users
    Note over G: audit line, step signal
    G-->>A: scrubbed result
  end
```

The gateway ([gateway/service.go](gateway/service.go)) denies by default. The deny reasons are `unauthenticated`, `not_granted`, `cross_user`, `grant_expired`, `spawn_not_allowed`, `budget_exhausted`, `tool_call_limit` and `spawn_limit`. The credential comes from a secrets file that only the durin pod mounts, so no agent pod and no model context holds a provider key. A payout uses the verified workflow ID as its idempotency key, never a value from the agent. Plain text output gets redaction only. Each audit line names the agent, tenant, user, target and decision.

### C. Agent lifecycle

Each state belongs to the agent ID, not to a pod. A pod loss moves the agent to a new pod.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"fontSize": "14px", "textColor": "#111827", "primaryTextColor": "#111827", "lineColor": "#6b7280", "edgeLabelBackground": "#e5e7eb"}}}%%
stateDiagram-v2
  [*] --> Granted: admit or spawn
  Granted --> PodStarting: RunAgent launches pod
  PodStarting --> Running: first gateway call
  Running --> Running: step recorded
  Running --> PodLost: pod killed or gone
  PodLost --> PodStarting: retry, up to 3 attempts
  Running --> CutOff: budget_exhausted
  Running --> Completed: final step done
  PodLost --> Failed: attempts spent
  CutOff --> Released
  Completed --> Released
  Failed --> Released
  Released --> [*]: pods and account deleted

  classDef trusted fill:#dbeafe,stroke:#2563eb,color:#0b2545
  classDef untrusted fill:#fee2e2,stroke:#dc2626,color:#5f0f0f
  classDef warn fill:#fef3c7,stroke:#d97706,color:#4a2c00
  classDef good fill:#dcfce7,stroke:#16a34a,color:#0b3d1c
  class Granted,Released trusted
  class PodStarting,Running untrusted
  class PodLost,CutOff,Failed warn
  class Completed good
```

An agent definition is a role in [policy/policy.yaml](policy/policy.yaml). At runtime an agent is one disposable pod driven by one Temporal activity ([temporal/activities](temporal/activities)). The gateway holds its identity, grant, budget and recorded steps, so a respawned pod reads its steps and resumes. A child may run 15 minutes and a coordinator 60.

| Role | Tier | Token budget | Tools | Caps |
|---|---|---|---|---|
| coordinator | large | 90000, the refund's pool | spawn only | none |
| validator | small | 4000 | python | 2 spawns, 25 tool calls |
| refund | small | 4000 | payout | 2 spawns, 25 tool calls |
| comms | small | 4000 | pandoc | 2 spawns, 25 tool calls |
| resolution | large | 8000 | jq, curl | 1 spawn, 10 tool calls |

> [!NOTE]
> Pause for human input and cancellation are design only. The design is a Temporal signal that the workflow awaits with no pod alive, and a cancel request that deletes the pods and ends the grants. The API has no endpoint for either.

### D. Refund workflow with idempotency

Two layers stop a double payment: the workflow ID and the payout key.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"fontSize": "14px", "textColor": "#111827", "primaryTextColor": "#111827", "lineColor": "#6b7280", "edgeLabelBackground": "#e5e7eb"}}}%%
flowchart TD
  req["POST /refunds<br/>ID refund-user-order"]:::ext
  wfid{"ID already<br/>running?"}:::trusted
  join["Join the running refund"]:::trusted
  coord["Coordinator<br/>pool of 90000 tokens"]:::untrusted
  val["Validator<br/>python"]:::untrusted
  ref["Refund agent<br/>payout"]:::untrusted
  comms["Comms<br/>pandoc receipt"]:::untrusted
  pay["Gateway payout<br/>key is the workflow ID"]:::gate
  mock[("Mock provider<br/>pays a key once")]:::sandbox
  done["Settled: completed"]:::store
  fail["Failed, may be rerun"]:::warn

  req --> wfid
  wfid -->|"yes"| join
  wfid -->|"no, start"| coord
  coord -->|"spawn 1"| val
  coord -->|"spawn 2"| ref
  coord -->|"spawn 3"| comms
  ref --> pay --> mock
  mock -->|"paid or duplicate"| done
  coord -->|"cut off or no payout"| fail

  classDef trusted fill:#dbeafe,stroke:#2563eb,color:#0b2545
  classDef gate fill:#1d4ed8,stroke:#93c5fd,color:#ffffff,stroke-width:3px
  classDef untrusted fill:#fee2e2,stroke:#dc2626,color:#5f0f0f
  classDef sandbox fill:#fef3c7,stroke:#d97706,color:#4a2c00
  classDef ext fill:#ede9fe,stroke:#7c3aed,color:#2e1065
  classDef store fill:#dcfce7,stroke:#16a34a,color:#0b3d1c
  classDef warn fill:#ffedd5,stroke:#ea580c,color:#4a1d00
  linkStyle default stroke:#6b7280,stroke-width:2px
```

The workflow ID is `refund-<user>-<order>` ([temporal/workflows/refund.go](temporal/workflows/refund.go)). A duplicate request joins the running refund, and only a failed refund may run again. The refund is settled only when the gateway signalled an allowed payout, because the agent's own result is untrusted. A replayed spawn gets the same child.

## Sandbox design

The sandbox is a shared, warm executor pool of three hardened deployments ([deploy/k8s/executors.yaml](deploy/k8s/executors.yaml)): `exec-scripts` for python, `exec-cli` for jq and pandoc, and `exec-egress` for curl. The daemon ([cmd/execd](cmd/execd)) runs a direct argv with no shell from an allowlist of absolute paths. Each caller gets a private folder with mode 0700. Each run has an 8 second timeout and a 64 KiB output cap. The pods run as non-root with a read-only root, no capabilities, the default seccomp profile, no service account token and resource limits. Only `exec-egress` may send traffic, and only to the mock provider.

> [!WARNING]
> This is narrower than the brief. Every argv is fixed, so an agent supplies data and never code. `bash` and `node` are listed but granted to no role, and the gateway refuses to load a policy that grants them. The isolation is a hardened container on a shared kernel, shared across tenants. gVisor and a sandbox per tenant are design only.

The `gh` token case is answered by the same injection: the gateway attaches the key per request. A warm pool pays no cold start per call, and that cost was not measured. A compromised executor holds no secret and reaches only the mock provider, but it can read other callers' folders on that pod.

## Model router

The router ([modelrouter](modelrouter)) sends a call to the primary until the primary has served `MODELROUTER_PRIMARY_TOKENS_PER_MINUTE` tokens in a rolling minute, then to the secondary. A primary that fails with a rate limit or an outage fails over. A call sent to the secondary never goes back. The sample config uses LM Studio as primary, Anthropic as secondary and 60000 tokens per minute. A fake mode plays a scripted model for the safety and durability suites, because it makes an agent misbehave on cue. It is refused outside local and test.

## Scaling and cost

Per agent, the cluster holds one pod with a 64 Mi limit and one service account. The gateway, the router and the executors are shared. `TEMPORAL_MAX_CONCURRENT_REFUNDS` caps how many refunds run agents, and later refunds wait in Temporal with no pod. The token budget is reserved before a model call and settled with real usage after it. Every agent of a refund draws on the coordinator's pool, so more children never mean more tokens.

These were measured in the build session on one laptop, on a swarm of 300 refunds.

| Run | Result |
|---|---|
| Swarm on the scripted model, cap 20 | 300 completed, with a peak of 40 agent pods. |
| Swarm on live models, cap 20, pool 90000, primary limit 30000 | When sampled, 251 had completed, 1 had failed and 48 were running. LM Studio served 25 percent of calls and about 11 percent of tokens. |
| Same swarm with a pool of 20000 | 59 of 300 failed at the pool cut-off after the payout. A live refund used a median of about 17000 tokens. |
| LM Studio load test | About 60000 tokens per minute, with little gain past 4 parallel calls. |
| Anthropic cost | About 4.33 USD for 133 live refunds, nearly all on the large tier. |

The sample config caps refunds at 8 and the primary at 60000. The swarm is 100 users and 200 orders, a configuration not measured end to end.

The brief's 1000 agents and 10k tool calls per minute are design only. The plan is more nodes, gateway replicas over a shared store for grants, budgets and the limiter, and executor autoscaling. Idle agents cost near zero only in the design, where a waiting workflow holds no pod. The limiter is global, so fair sharing across tenants is not built.

## Failure modes

| Failure | Detection | Recovery | Evidence |
|---|---|---|---|
| Agent pod or node loss mid tool call | The activity sees the pod gone, or its 15 second heartbeat lapses. | A new pod resumes from recorded steps. The payout key stops a second payment. | [The durability suite](scripts/test-durability.sh) passed 5 of 5 by killing pods. The cluster has one node, so a real node loss is untested. |
| Poison agent that loops on tool calls | The gateway counts tool calls and tokens per agent. | A tool call past the cap is denied with `tool_call_limit`. A model call past the budget is denied with `budget_exhausted` and ends the agent. | [The safety suite](scripts/test-safety.sh) covers the budget, and [unit tests](gateway/cap_test.go) cover the cap. |
| Coordinator killed during a spawn | The same as a lost pod. | The replayed spawn gets the same child, so money moves once. | The durability suite kills at two points. |
| Primary model rate limit or outage | The router classifies the provider error. | The call fails over to the secondary. | [Unit tests](modelrouter/router_test.go) cover it. |
| Duplicate refund request | The workflow ID already runs. | The request joins the running refund. | The safety suite shows one payout. |
| Restart or deploy of durin | Agents get 401, because the in-memory agent registry starts empty. | None is built. | Read from the code, not tested. |

The safety suite passed 9 of 10 checks in fake mode. The cloud metadata refusal was inconclusive because it lacked a positive control. Both suites run the scripted model, so neither exercises the role prompts.

## Hardest decisions and trade-offs

**Authorization at one gateway.** We chose a gateway over checks in each tool or in the tool schema because one place can attribute, meter and audit every effect. It breaks when the gateway is down, since every agent stops. We would reverse it if tools were owned by teams that must enforce their own policy.

**A workflow engine over a Kubernetes operator.** We chose Temporal with a pod per agent over a CRD and operator because retries, deduplication by workflow ID and replay came built in. A long-lived process per agent was rejected because it loses state with the pod. It breaks when Temporal has no durable store, as here. We would reverse it if agent runs had to be managed with kubectl alone.

**A shared executor pool with fixed argv.** We chose it over a sandbox per call because it has no cold start and a small attack surface. It breaks when an agent needs arbitrary code, or when tenants need kernel isolation. We would move to gVisor sandboxes per call for either need.

## What was cut

> [!WARNING]
> Gateway grants, budgets, recorded steps, the audit ring of 1000 lines and metric counters live in memory in one process. Temporal runs as a dev server and the payment provider is faked. Nothing here is production persistence, and limits do not hold across replicas.

- A refund cut off by its budget after the payout reports `failed` with `paid: true`. That status is wrong.
- A rate limit on the secondary is final for that call. `RunAgent` retries after 1 and 2 seconds.
- The agent waits 120 seconds per call and the router allows 60 per provider, so a hung primary and a slow secondary can reach the agent's limit.
- In 5 of 252 live refunds the refund agent answered in text and never called `payout`. The coordinator recovered 4. Those runs lacked the role prompts ([cmd/agent/agent/tools.go](cmd/agent/agent/tools.go)), whose effect is not measured. Live results vary, and only fake mode gives pinned results.
- CI is not built.

These were omitted to prove the boundary first.

## Why this slice and where it stops

The slice is the tool call gateway with the agent runtime around it, on a real kind cluster. Every other property depends on it: if an agent can skip the gateway, budgets, audit and tenant scope mean nothing. Building it showed that pod identity through TokenReview and mesh policy is enough to keep an agent pod free of secrets, and that durability needs the agent's state outside the pod. Observability is one metrics registry ([obs](obs)), VictoriaMetrics, a Grafana dashboard of 83 panels in 9 rows and `/audit`. The next step is a durable store for grants, budgets and steps, since a restart of durin is the failure the slice does not survive.
