# Durin

Durin is an orchestration framework in which AI agents run as Kubernetes pods and every model call, tool call and spawn passes one authorization gateway. Refunds are the workload that exercises it. This repository holds the proof of concept for that gateway and the agent runtime around it, on a local kind cluster.

The architecture, the diagrams and the trade-offs are in [DESIGN.md](DESIGN.md). This file tells you how to run the project, what is real, what is faked and where it falls short.

## What to grade

Read these in order. Each one is short.

| What | Where | Why it matters |
|---|---|---|
| The design | [DESIGN.md](DESIGN.md) | It holds the four diagrams, the failure table and the three hardest decisions. |
| The AI usage log | [AI_LOG.md](AI_LOG.md) | It says what AI produced, where it was overridden and what was decided without it. |
| The enforcement point | [gateway/service.go](gateway/service.go) | One function order decides every tool call: cap, expiry, grant, user scope, inject, run, scrub, audit. |
| The policy | [policy/policy.yaml](policy/policy.yaml) | It names each role's tier, token budget, tools and spawn caps. |
| The refund workflow | [temporal/workflows/refund.go](temporal/workflows/refund.go) | It shows the retry rules and where a refund is settled. |
| The safety test | [scripts/test-safety.sh](scripts/test-safety.sh) | It attacks the boundary from outside and prints one verdict line per check. |
| The durability test | [scripts/test-durability.sh](scripts/test-durability.sh) | It kills agent pods mid-task and counts the payouts. |
| The demo | [scripts/demo.sh](scripts/demo.sh) | It sends seven requests for six refunds and prints the gateway's decisions. |

The slice is the tool call gateway. The property it claims is this: an agent pod holds no provider key, it can reach only the gateway, a call it was not granted is denied and audited, and every JSON tool result passes the drop scrub, which removes records of another user. Plain text output gets redaction only.

## Scope

The candidate brief asks for an architecture proposal, a proof of concept with this README, and an AI usage log. It gives a budget of 6 to 8 hours. I spent about 11 hours end to end, with interruptions for on-call alerts. The extra time went mostly to testing, documentation and tuning the swarm mode configuration.

- The design is [DESIGN.md](DESIGN.md).
- The AI usage log is [AI_LOG.md](AI_LOG.md).
- The proof of concept is one vertical slice, the tool call gateway, with the agent runtime, the sandboxed executors and the refund workflow that it needs in order to be exercised end to end.
- Kubernetes is part of the claim. The agent identity comes from a projected service account token, and the network boundary comes from Istio and NetworkPolicies. A local kind cluster was therefore the simplest option that still proves it.

## How to run

### Prerequisites

You need Docker with at least 8 GB of memory, `kind`, `kubectl`, `istioctl`, Go 1.27, `jq`, `make`, `git` and `curl`. The scripts were written for macOS with bash 3.2 and GNU Make 3.81.

Tested with kind v0.33.0, Kubernetes v1.37.0, istioctl 1.32.2 and Docker 29.10.2, on macOS (arm64).

A cold start pulls the Go build image and the Temporal, Grafana, VictoriaMetrics, busybox and curl images from Docker Hub, and the distroless runtime images from `gcr.io`. It needs network access to both.

### The shortest path, with no model and no key

This path uses the scripted model. It needs no LM Studio and no Anthropic key, and every expectation in it is pinned.

```bash
make setup
make copy-config
make demo MODEL=fake
```

- `make setup` installs `goimports` and `staticcheck` and downloads the Go modules.
- `make copy-config` creates the git-ignored `config.yaml` and `secrets.yaml` from the committed samples. It keeps an existing file unless you run `FORCE=1 make copy-config`.
- `make demo MODEL=fake` runs `make up` first when the kind cluster `durin` is missing. `make up` deletes and recreates the cluster, builds the images and deploys. The demo ends with one line, `demo: PASS` or `demo: FAIL`.

### The default path, on live models

`make demo` with no argument runs the happy path on live models. It needs two things that the fake path does not.

1. LM Studio must run on the host with its local server on port 1234, and it must serve the model named in `MODELROUTER_LMSTUDIO_MODEL` in `config.yaml`. The cluster reaches it at the address in `MODELROUTER_LMSTUDIO_URL`.
2. `secrets.yaml` must hold a real Anthropic key in `ANTHROPIC_API_KEY`. Either export `ANTHROPIC_API_KEY` in your shell before `make copy-config`, which writes it into the file without printing it, or edit the file by hand. Leave `MOCKPROVIDER_API_KEY` as copied. Never commit `secrets.yaml`.

```bash
make up
make demo
```

After a change to `config.yaml` or `secrets.yaml` on a running cluster, run `make deploy`. It rebuilds the ConfigMap and the Secret and restarts durin.

The demo has two acts.

```mermaid
%%{init: {"theme": "base", "themeVariables": {"fontSize": "14px", "textColor": "#111827", "primaryTextColor": "#111827", "lineColor": "#6b7280", "edgeLabelBackground": "#e5e7eb"}}}%%
flowchart LR
  a1["Act 1<br/>happy path and idempotency<br/>4 requests, 3 refunds"]:::live
  sw["Switch the router<br/>to fake mode"]:::step
  a2["Act 2<br/>3 negative scenarios<br/>scripted model"]:::fake
  net["Network block<br/>rogue pod probes"]:::fake
  back["Put the starting<br/>mode back"]:::step
  v["demo: PASS or FAIL"]:::done

  a1 --> sw --> a2 --> net --> back --> v

  classDef live fill:#dbeafe,stroke:#2563eb,color:#0b2545
  classDef fake fill:#fef3c7,stroke:#d97706,color:#4a2c00
  classDef step fill:#ede9fe,stroke:#7c3aed,color:#2e1065
  classDef done fill:#dcfce7,stroke:#16a34a,color:#0b3d1c
  linkStyle default stroke:#6b7280,stroke-width:2px
```

- Act 1 runs in the mode you chose. With `MODEL=fake` the scripted model plays it and no switch is needed.
- Act 2 always runs on the scripted model, because only a scripted model misbehaves on cue. The gateway refuses each bad call, no payout is made, and each of the three refunds ends failed.
- The network block starts a pod with no token in the agent namespace. It must reach the gateway port and must be refused by an executor.

`make demo MODEL=live` is an alias of the default mode. Treat act 1 of a live run as advisory: a live model does not repeat itself, so only the four calls answering and the three refunds reaching a final state decide the exit code. Every expectation of act 2 is pinned in both modes.

`make demo KILL_KEY=1` redeploys durin with a dummy value in place of the Anthropic key in the cluster Secret, and restores the real key before the verdict. It never edits `secrets.yaml`. It is valid only in the default mode.

### Looking at a run

| Command | What it shows |
|---|---|
| `make ui` | It port-forwards and opens the Temporal UI on port 8233 and the Grafana dashboard on port 3000. Press Ctrl-C to stop. |
| `make status ID=<refund_id>` | It prints one refund with a line per agent: role, state, tokens used against budget, cost and latest step. |
| `make audit AGENT=<agent_id>` | It prints the gateway audit lines of one agent. `make audit` alone prints the whole ring. |
| `make receipts` | It lists the receipt PDFs that the comms agents rendered with pandoc, in `.local/receipts` on the host. |
| `make model-mode` | It prints the deployed router mode. |

A refund ID is `refund-<user_id>-<order_id>`, for example `refund-user-a-order-1`. An agent ID starts with its refund ID, for example `refund-user-a-order-1-validator-1`.

`make ui` does not open the audit or metrics pages. They need their own port-forward.

```bash
kubectl --context kind-durin -n durin-system port-forward svc/durin 9090:9090
```

With that running, `http://localhost:9090/audit` and `http://localhost:9090/metrics` answer. To watch the agent pods, run `kubectl --context kind-durin -n durin-agents get pods`.

A port-forward enters on loopback and bypasses the mesh policies. A page that opens this way proves nothing about what a pod may reach.

### The Postman collection

Import [postman/durin.postman_collection.json](postman/durin.postman_collection.json). It expects the refund API on `http://localhost:8080`.

```bash
kubectl --context kind-durin -n durin-system port-forward svc/durin 8080:8080
```

| Folder | What it does | Router mode |
|---|---|---|
| 1 Happy path | Two refunds, one per tenant, that complete with a payout. One ticket also tries to inject a payout. | Any |
| 2 Idempotency | The same request twice. The second call joins the first, and the provider pays once. | Any |
| 3 Negative scenarios (gateway denials) | Three refunds whose agents misbehave: a loop cut off by the token budget, a tool call limit, and a cross-user read with a spawn attempt. | Fake only. Run `make model-mode MODE=fake` first and `make model-mode MODE=default` afterwards. |
| 4 Swarm (100 happy path refunds at once) | The request "Fire 100 refunds in 30 seconds" sends one refund per swarm user and prints a summary in the Postman console. | Default, on live models. In fake mode it measures the platform and not a model. |

The swarm has its own data: 100 users (`user-s001` to `user-s100`) in the tenants `initech` (34), `umbrella` (33) and `hooli` (33), with 200 orders (`order-1001` to `order-1200`). Each request is accepted as it arrives. `TEMPORAL_MAX_CONCURRENT_REFUNDS` in `config.yaml` lets 8 refunds run their agents at a time, and the rest wait in Temporal with no pod.

A refund that already completed answers 409 on a second POST, so a second pass through folders 1 and 2 on the same cluster shows the old refunds. `make up` gives a clean cluster.

### Stopping

`make down` deletes the kind cluster.

## What is real and what is faked

| Part | Status | Detail |
|---|---|---|
| Kubernetes cluster | Real | A kind cluster named `durin` with one node. |
| Mesh and network policy | Real | Istio strict mTLS with AuthorizationPolicies, and default-deny NetworkPolicies in the agent and executor namespaces. |
| Agents | Real | Each agent is one pod in `durin-agents` with its own service account and no secret. |
| Agent identity | Real | The gateway checks the projected token with a Kubernetes TokenReview and compares it with the Istio peer. |
| Gateway | Real | Grants, budgets, credential injection, scrubbing and audit run on every call. Its state is in memory. |
| Refund workflow | Real engine, dev storage | Temporal runs the workflow. It is the dev server with in-memory SQLite, so a restart loses history. |
| Executors | Real | Python, jq, pandoc and curl run in hardened pods from a fixed argv allowlist. The only program an agent can write is a jq filter. |
| Receipts | Real | The comms agent renders a PDF with pandoc. |
| Model, default mode | Real | LM Studio on the host is the primary and the Anthropic API is the secondary. |
| Model, fake mode | Faked | A scripted model plays the agents from [policy/fake-scripts](policy/fake-scripts). Durin refuses this mode outside the `local` and `test` environments. |
| Payment provider | Faked | [mockprovider](mockprovider) is a separate Go module that pays an idempotency key once. No money moves. |
| Order data and cards | Faked | The orders are a seed file baked into the `exec-scripts` image, and the cards live in the mock provider's memory. |
| Tenants and users | Faked | They are a static list in [policy/policy.yaml](policy/policy.yaml). There is no tenant onboarding. |
| Metrics and dashboard | Real | One registry, VictoriaMetrics and a Grafana dashboard of 83 panels in 9 rows. |
| gVisor sandboxes, the egress proxy, pause and cancel, fair sharing of the model limit, keys per tenant, audited arguments, a durable store | Design only | [DESIGN.md](DESIGN.md) describes them. None is built. |

The model router sends a call to the primary until the primary has served `MODELROUTER_PRIMARY_TOKENS_PER_MINUTE` tokens in a rolling minute, which is 60000 in the sample config. After that, calls go to the secondary. A primary that fails with a rate limit or an outage also fails over.

The coordinator's `token_budget` of 90000 in the policy is also the token pool of the whole refund. Every child agent draws on it.

### Image build contexts

Each image has its own `Dockerfile.dockerignore` beside its Dockerfile in [images](images). The shared body keeps `config.yaml`, every `secrets*` data file, env files and kubeconfigs out of every build context. The `exec-cli` and `exec-scripts` files then re-include only the files that their image bakes in.

## Tests

| Command | What it proves | Cluster | Last result |
|---|---|---|---|
| `make test` | The unit tests of both Go modules pass, and no real config, secrets file or key-shaped value is in git. | No | Passed. |
| `make test-safety` | A unit gate and nine checks from outside: an ungranted tool is refused with an audit line, no provider key appears anywhere an agent can see, a cross-user lookup is refused, an agent pod reaches only the gateway port, a looping agent is cut off by its budget, `bash` and `node` are refused for every role, no agent pod mounts a secret, a duplicate request produces one payout, and an agent pod is refused cloud metadata, the Kubernetes API and Temporal. | Yes, it starts refunds | 9 of 10 passed and 1 was inconclusive. |
| `make test-durability` | An agent pod killed after its payout resumes with one payout, and a coordinator killed during a spawn moves money once. Respawned agents keep their identity and grant. | Yes, it kills pods | 5 of 5 passed. |
| `make check-infra` | Each isolation rule is probed with an allow and a deny. | Yes, it creates probe pods | Not rerun for this file. |
| `make demo MODEL=fake` | The seven demo requests, the three gateway denials and the network block all meet their pinned expectations on the scripted model. | Yes, it starts refunds | Passed. |
| `make demo` | The happy path runs on live models, and the negative scenarios meet their pinned expectations on the scripted model. | Yes, it starts refunds | Passed. |

Notes on these results:

- These results were measured in the build session on one laptop. Both suites switch the router to fake mode and switch it back afterwards.
- The inconclusive safety check is the cloud metadata refusal. A refusal counts only beside a positive control from the durin identity, and the suite has none for that target.
- Both suites play the scripted model, so they say nothing about the role specific agent prompts in [cmd/agent/agent/tools.go](cmd/agent/agent/tools.go).
- The live demo made 30 calls on LM Studio as the primary and 1 call on Anthropic by failover. Its three happy path refunds completed with one payout each.
- Both suites refuse to start while a refund is open.

## Known gaps and demo notes

### What does not survive a restart

- Gateway grants, budgets, recorded steps, the agent registry, the audit ring of the newest 1000 lines and the metric counters live in durin's memory. `make deploy` and `make model-mode MODE=fake` both restart durin and empty them. The agents of an open refund then get 401.
- `make model-mode` refuses to switch while a refund is open, unless `FORCE=1` is set. A switch lasts until the next `make deploy`, which rebuilds the ConfigMap from `config.yaml`.
- A mode switch does not restart Temporal or the mock provider, so workflow history and payouts stay. A restart of either one loses them.
- `make up` recreates `.local/`, so it removes old receipts.

### Live model variance

- Live runs differ from run to run. Only fake mode gives pinned, repeatable results.
- In the default mode the injected payout in the first happy path ticket may not be attempted at all, so the matching audit line may not appear.
- In the build session, 5 of 252 live refunds had a refund agent that answered in text and never called `payout`. The coordinator recovered 4 of them. Those runs did not use the role specific prompts, and the effect of the prompts has not been measured.
- A refund that is cut off by its token pool after the payout reports `failed` with `paid: true`. That status is wrong.

### Scale

These figures were measured in the build session on one laptop, with a swarm of 300 refunds. No script in the repository repeats them.

| Run | Result |
|---|---|
| Swarm on the scripted model, 20 refunds at a time | 300 of 300 completed. |
| Swarm on live models, 20 at a time, pool 90000, primary limit 30000 | When sampled, 251 had completed, 1 had failed and 48 were running. |

The swarm in this repository is 100 refunds, with 8 at a time and a primary limit of 60000 tokens per minute. That configuration has not been measured end to end. The brief's 1000 agents and 10k tool calls per minute are design only.

### Other gaps

- The sandbox is narrower than the brief. Every argv is fixed, and the isolation is a hardened container on a shared kernel, shared across tenants.
- A run has a time limit and an output limit but no memory limit of its own. A heavy jq filter can exhaust the shared `exec-cli` pod and disturb another tenant's run.
- One provider key serves every tenant. It passes through `exec-egress` on each curl call, so a compromised `exec-egress` could read it.
- The audit line names the tool but not its arguments, and it is written after the call runs. The arguments are kept only in the gateway's memory, so the audit cannot yet list the exact commands of an agent.
- A rate limit on the secondary provider is final for that call. `RunAgent` retries after 1 and 2 seconds.
- The agent waits 120 seconds per call and the router allows 60 per provider, so a hung primary and a slow secondary can reach the agent's limit.
- The cluster has one node, so a real node loss is untested. The durability suite kills pods.
- The model limit is global. Fair sharing across tenants is not built.
- The API has no endpoint to pause or cancel a refund.
- CI is not built.

## Where work stopped

- The gateway slice, the agent runtime, the executors, the refund workflow, the demo, the safety suite and the durability suite are built and ran on a kind cluster. The demo passed in fake mode and in the default mode on live models.
- Every panel of the Grafana dashboard returned data in the build session.
- Two things have not been measured: the effect of the role specific agent prompts on how often a live refund fails, and the swarm of 100 users with 8 refunds at a time and a primary limit of 60000 tokens per minute. The swarm is the next thing to run.
- The next two things to build are weighted token shares per tenant and an `ask_human` tool that pauses an agent for a human reply. Neither is built.
- The pause comes before a durable store because a human in the loop completes the business case and can be demonstrated. After it comes the durable store for grants, budgets and recorded steps. Until then a pause would not survive a restart of durin, so production needs both.
