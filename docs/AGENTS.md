# The Claude agent team

This document describes the Claude Code subagents defined in `.claude/agents/`, the skills they preload and the principles those skills rest on.

These agents build and check the project. They are not the runtime refund agents. The runtime agents are the coordinator, validator, refund, comms and resolution roles of `policy/policy.yaml`, which run as pods in the `durin-agents` namespace and are not covered here.

There are 12 agents, 19 skills in `.claude/skills/` and 29 principle files in `.claude/principles/`. An agent file names the skills it preloads. A skill holds a procedure and a checklist, and it names the principle files that hold the rules.

## How work flows

```mermaid
flowchart TD
    Som([Som]) --> Lead[Lead session]
    Lead -->|stage brief| Architect[architect: plan with owners and parallel groups]
    Architect -->|to-dos| Contracts[contracts: specs, types, interfaces, mocks]
    Contracts -->|pinned boundaries| Builders
    Architect -->|to-dos| Builders

    subgraph Builders[Builders, each on its own paths]
        Infra[infra]
        Gateway[gateway]
        Router[model-router]
        Executor[executor]
        Mock[mock-provider]
        Orch[orchestration]
        Obs[observability]
    end

    Builders -->|merged stage| Tester[tester: cold-start gate run]
    Tester -->|pass or fail| Architect
    Architect -->|rework| Builders
    Architect -->|approved| Next([Next stage])
    Builders -->|merged diff| Reviewer[reviewer: read-only findings]
    Reviewer -->|findings| Architect
    Builders -->|built code| Scribe[scribe: documents]
    Scribe -->|document| Reviewer
    Builders -.->|blocker| Architect
    Architect -.->|question| Som
```

The architect plans a stage and never builds. The contracts agent goes first in any stage that adds a boundary, so that both sides can be built in parallel. The builders implement inside their owned paths. The tester gates the stage from the outside, and the architect signs off only on a gate run that passed. The reviewer reads the merged diff in parallel with the next stage. The scribe writes from the built code, and the reviewer checks the document.

## The agents at a glance

Every agent has the tools Read, Write, Edit, Bash, Glob and Grep, except the reviewer, which has Read, Grep, Glob and Bash only.

| Agent | What it owns | Skills it preloads |
|---|---|---|
| `architect` | Stage plans, sign-off and coordination between agents. | `architect` |
| `contracts` | Specs, Go types, caller-side interfaces and their mocks. | `contracts`, `golang`, `testing` |
| `infra` | The cluster, the mesh, `deploy/kind/`, `deploy/istio/`, `deploy/k8s/`, `images/build.sh`, the image of the main binary, and `mk/go.mk`, `mk/infra.mk` and `mk/fixtures.mk`. | `kubernetes`, `istio`, `docker`, `makefile`, `bash`, `githubci` |
| `gateway` | The enforcement point: identity, policy and grants, credential injection, scrubbing, budgets and audit. | `authz-gateway`, `golang`, `testing` |
| `model-router` | The model call layer. Nothing else talks to a provider. | `llm-routing`, `golang`, `testing` |
| `executor` | The exec daemon, its pod specs and the `images/exec-*/` folders. | `sandbox-exec`, `golang`, `testing`, `docker`, `kubernetes`, `makefile`, `bash` |
| `mock-provider` | The fake payment provider module, the module's own Makefile and `images/mockprovider/`. | `fake-service`, `golang`, `testing`, `docker`, `makefile`, `bash` |
| `orchestration` | The workflows, the pod launcher, the runtime inside launched pods, the HTTP controllers, the agent images and the demo script. | `temporal`, `kubernetes`, `golang`, `testing`, `docker`, `bash` |
| `observability` | The metrics stack, the metrics registry package, the dashboards, `mk/obs.mk` and `deploy/obs/`. | `observability`, `kubernetes`, `makefile`, `bash` |
| `tester` | The safety and durability suites, `mk/test.mk` and the scripts behind its targets. | `blackbox-testing`, `makefile`, `bash` |
| `reviewer` | Review findings. It owns no files. | `reviewer`, `golang`, `testing` |
| `scribe` | The written deliverables. | `scribe` |

## Each agent in turn

### architect

Use it at the start of each stage, after each gate run, and whenever an agent reports a blocker. A plan gives every to-do an owner, a parallel group and done criteria that a command can prove. A sign-off states approved, or rework with the to-dos to redo and their owners. A blocker it cannot decide ends in an `ESCALATE:` line with the question for Som.

It must not write product code or tests, change or widen the scope, or sign off a stage whose gate run failed or was skipped.

### contracts

Use it before implementation starts on a boundary, and for any later contract change. It writes OpenAPI specs, JSON Schemas, Go types, interfaces and mocks.

It must not write implementations, and it must not break a published contract without the lead's sign-off.

### infra

Use it for cluster bring-up and for any change to manifests, images, pipelines or the infra make targets. Every isolation rule needs a probe that shows both the allow and the deny.

It must not edit application packages, weaken a NetworkPolicy or AuthorizationPolicy to make a check pass, or put a secret in a manifest.

### gateway

Use it for any work on the enforcement point between callers and tools. Every decision emits one audit record and one metric.

It must not return a credential or another principal's data to a caller, trust identity or authority claimed inside a payload, or skip the audit record on any path.

### model-router

Use it for any model call, routing or usage-accounting work. Every call reports its token usage and emits its metric.

It must not read keys from anywhere but the secret store, and it must not expose a provider to callers in a way that bypasses the routing layer.

### executor

Use it for any work on running untrusted commands. Its tests attack the sandbox: a command off the allowlist, a shell metacharacter payload and a path escape must each be refused.

It must not invoke a shell, accept requests from any identity other than the one its brief names, or hold or log secrets.

### mock-provider

Use it when a test or demo needs a realistic external dependency. The fake is a separate module with API-key auth, idempotent writes and seeded scenarios.

It must not import packages from the main module, and it must not log the API key.

### orchestration

Use it for durable workflow, pod lifecycle and demo work. A duplicate request joins the running execution, and a killed pod ends in a resumed, completed run.

It must not put side effects in workflow code, mount secrets or another workload's token into a launched pod, or bypass an enforcement point that its brief names.

### observability

Use it to stand up the metrics stack and to build dashboards. A new metric label needs the lead's agreement, because labels are part of the contract.

It must not emit metrics from untrusted workloads or add labels beyond the agreed set without telling the lead.

### tester

Use it after each stage merges and before the next starts. It checks the stack only through make targets, public APIs, health endpoints, read-only kubectl and Temporal queries, and metrics. It is the only agent that runs the fixture targets of `mk/fixtures.mk` by hand, and only inside a gate run. `make test-safety` and `make demo` also run the rogue agent targets. Its report ends with one verdict line, pass or fail.

It must not read or edit product code, config or fixtures to decide a result. It must not run kind, istioctl or a mutating kubectl command directly, and a missing make target counts as a failure. It must not retry a failing check until it is green, and it must not weaken a check.

### reviewer

Use it after each stage, in parallel with the next, and before a written deliverable ships. It produces findings ordered by severity, each with a file and a line. For a document it produces a section checklist with a pass or a gap for each item.

It must not edit files, approve its own suggestions or fabricate findings.

### scribe

Use it for written deliverables and for running design notes. It writes only what the built code supports, and it draws the diagrams first.

It must not describe something as built when it is not, and it must not edit code.

## Skills and the principles they rest on

Each skill file lists the principles it applies. The principle files are in `.claude/principles/`, and the names below omit the `.md` ending.

| Skill | Principles |
|---|---|
| `architect` | `planning-coordination-principles`, `pragmatic-programmer-notes`, `clean-architecture`, `writing-style-principles` |
| `authz-gateway` | `security-first-principles`, `observability-patterns`, `openapi-jsonschema-contracts`, `llm-gateway-principles` |
| `bash` | `shell-scripting-principles`, `makefile-principles`, `security-first-principles` |
| `blackbox-testing` | `black-box-testing-principles`, `security-first-principles`, `durable-execution-principles`, `makefile-principles` |
| `contracts` | `openapi-jsonschema-contracts`, `design-by-contract`, `api-design`, `error-handling`, `testify-mock-patterns` |
| `docker` | `container-image-principles`, `security-first-principles` |
| `fake-service` | `fake-external-service-principles`, `durable-execution-principles`, `api-design` |
| `githubci` | `ci-pipeline-principles`, `makefile-principles`, `security-first-principles` |
| `golang` | `golang-idioms`, `clean-architecture`, `composition-root-pattern`, `design-by-contract`, `error-handling`, `api-design`, `viper-configuration`, `concurrency-patterns`, `pragmatic-programmer-notes` |
| `istio` | `network-isolation-principles`, `security-first-principles` |
| `kubernetes` | `kubernetes-workload-principles`, `network-isolation-principles`, `security-first-principles` |
| `llm-routing` | `llm-gateway-principles`, `security-first-principles`, `error-handling`, `observability-patterns` |
| `makefile` | `makefile-principles` |
| `observability` | `observability-patterns`, `kubernetes-workload-principles`, `makefile-principles` |
| `reviewer` | `code-review-principles`, `security-first-principles`, `golang-idioms`, `tdd-testify-patterns`, `writing-style-principles` |
| `sandbox-exec` | `sandboxed-execution-principles`, `security-first-principles`, `kubernetes-workload-principles`, `network-isolation-principles`, `container-image-principles` |
| `scribe` | `writing-style-principles`, `pragmatic-programmer-notes` |
| `temporal` | `temporal-workflow-patterns`, `durable-execution-principles`, `concurrency-patterns`, `error-handling` |
| `testing` | `tdd-testify-patterns`, `testify-mock-patterns`, `design-by-contract`, `security-first-principles` |

Every one of the 29 principle files is used by at least one skill.

## Rules every agent follows

Each agent file carries the same rule block. In summary:

- An agent follows `CLAUDE.md` first, then its skills, then the principles they link to. When two of them conflict, it stops and reports the conflict.
- What to build comes only from the lead's brief and the docs it points to. Where the brief is silent, the agent takes the simplest option and lists it as an assumption. It does not add features.
- An agent edits only the paths its brief assigns. When it needs a change elsewhere, it stops and reports what it needs and why, and the lead routes it.
- Documents use full sentences and sentence case, with no em-dash and no semicolon in prose.
- An agent never commits secrets. It checks `git status` and the staged files before each commit.
- An agent makes one small, honest commit per to-do, and never rewrites history or fabricates output. The reviewer makes no commits and cites a file and line for each finding.
- Every `kubectl` and `istioctl` call passes `--context kind-durin`, and never uses the current context.
- A report lists the paths changed, the commands run with their output, each done criterion with the command that proves it, the assumptions and any open questions for Som.

`CLAUDE.md` adds the repo rules that the agent files do not repeat: `git push` needs Som's explicit OK each time, and `secrets.yaml` is never opened or printed.

## How to invoke an agent

Claude Code reads the files in `.claude/agents/` as subagents. The lead session delegates to one by name and gives it a brief. You can also ask for one in plain words, for example "use the scribe agent to write the README".

A brief should name the to-do, its done criteria, the paths the agent owns and what is already merged. Every agent file tells the agent to read these four things first.

## Where the gate run fits

A gate run is the tester's run of these five commands, in this order.

```bash
make test
make check-infra
make demo MODEL=fake
make test-safety
make test-durability
```

`make test` needs no cluster. The other four need the kind cluster that `make up` creates, and each of them changes it. `make check-infra` creates probe pods, and the demo and the two suites start refunds. The two suites refuse to start while a refund is open. The tester's report ends with one verdict line, pass or fail. The architect signs off a stage only on a gate run that passed.

## Honest limits

- Delegation is by hand from the lead session. No script chains the agents.
- The five commands of a gate run are started one by one. No single make target chains them.
