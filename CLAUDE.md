# Durin: guidance for Claude Code sessions

This file is the working guide for any Claude Code session in this repository. Read it before you change anything.

## What this repo is

Durin is a take-home project written in Go 1.27. It is a refund system in which AI agents run as Kubernetes pods, and every model call, tool call and spawn goes through an authorization gateway.

- One binary, `durin` (`cmd/durin`), serves the refund API on port 8080, the gateway on 8081, and `/metrics` plus `/audit` on 9090.
- Temporal (namespace `durin`, task queue `durin-refunds`) runs the refund workflow. Its activities launch agent pods in the Kubernetes namespace `durin-agents`.
- The agent roles are coordinator, validator, refund, comms and resolution. `policy/policy.yaml` defines their tiers, token budgets, tools and spawn caps. The coordinator's `token_budget` (90000) is also the token pool of the whole refund.
- `cmd/agent` is the runtime inside each agent pod. `cmd/execd` is the sandboxed exec daemon behind the tools.
- `mockprovider/` is a separate Go module that fakes the payment provider.
- The stack is a kind cluster named `durin` with Istio strict mTLS, default-deny NetworkPolicies, VictoriaMetrics and Grafana. The Kubernetes namespaces are `durin-system`, `durin-agents`, `durin-exec` and `durin-obs`.
- `README.md` tells how to run the project and what is real or faked. `DESIGN.md` holds the architecture and its limits.

### Model router

`MODELROUTER_MODE` is `default` or `fake` (`modelrouter/`, `config/modelrouter.go`).

- In `default` mode, calls go to `MODELROUTER_PRIMARY` until it has served `MODELROUTER_PRIMARY_TOKENS_PER_MINUTE` tokens in a rolling minute. After that they go to `MODELROUTER_SECONDARY`. A primary that fails also fails over to the secondary. The route reasons are `primary`, `budget` and `failover`.
- In `fake` mode, a scripted model plays the agents from `policy/fake-scripts/`. Durin refuses to boot in this mode when `APP_ENVIRONMENT` is not `local` or `test`.
- The sample config sets LM Studio on the host as the primary and Anthropic as the secondary, with a limit of 60000 tokens per minute.

### Demo data

- `policy/policy.yaml` holds the tenants `acme` and `globex` for the happy path, idempotency and negative scenarios.
- The swarm scenario has its own data: 100 users (`user-s001` to `user-s100`) in the tenants `initech`, `umbrella` and `hooli`, with 200 orders (`order-1001` to `order-1200`).
- `TEMPORAL_MAX_CONCURRENT_REFUNDS` is 8 in the sample config. Later refunds wait in Temporal with no pod.
- The Postman collection in `postman/` has four folders: happy path, idempotency, negative scenarios and swarm. `scripts/demo.sh` reads its request bodies from the first three.

## Layout

| Path | What it holds |
|---|---|
| `api/` | The published contracts: OpenAPI specs, JSON Schemas and examples. |
| `cmd/` | The three binaries of the main module: `durin`, `agent` and `execd`. |
| `config/` | The one viper config package, with a loader per area. |
| `contracts/` | The shared Go types, IDs, the response envelope and the audit reasons. |
| `controllers/` | The HTTP controllers of the refund API and the gateway. |
| `dependencies/` | The constructor chain that wires clients, repositories, services and controllers. |
| `deploy/` | The manifests: `kind/`, `istio/`, `k8s/` and `obs/`. |
| `docs/` | `AGENTS.md`, which describes the Claude agent team, and the candidate brief. |
| `errs/` | The typed error sentinels. |
| `gateway/` | The gateway: identity, policy, grants, budget, credential injection, scrubbing and audit. |
| `images/` | One Dockerfile folder per image, and `build.sh`. |
| `k8s/` | The plain net/http clients for the Kubernetes API: the agent pod launcher and the TokenReview client. |
| `log/` | The logrus setup. |
| `mk/` | The make fragments. The root `Makefile` only includes `mk/*.mk`. |
| `mockprovider/` | The fake payment provider, a separate Go module with its own `Makefile`. |
| `modelrouter/` | The model call layer: providers, the limiter, the router and the scripted fake. |
| `obs/` | The single metrics registry of the main module. |
| `policy/` | `policy.yaml` and the fake model scripts. |
| `postman/` | The Postman collection that the demo reads its request bodies from. |
| `scripts/` | The bash scripts behind the make targets. |
| `secrets/` | The Go package that reads the secrets file. |
| `server/` | The routers and the three listeners. |
| `temporal/` | The refund workflow, its activities and the orchestrator. |
| `.claude/` | The agents, skills and principles for Claude Code. |

## Commands

There is no `make help` target. Read `mk/*.mk` for the full list.

```bash
make setup                 # install goimports and staticcheck, download modules
make copy-config           # create config.yaml and secrets.yaml from the samples (FORCE=1 overwrites)
make up                    # delete and recreate the kind cluster, build images, deploy
make deploy                # rebuild durin-config and the Secret, redeploy durin
make down                  # delete the kind cluster
make build                 # imports, lint, vet, compile into out/
make test                  # unit tests of both modules, then a secrets scan of git
make test-cover-report     # tests with coverage and the total
make test-cover-html       # coverage report in out/coverage.html
make demo                  # the demo. MODEL=default|fake, UI=0|1, KILL_KEY=1
make ui                    # port-forward and open the Temporal UI and Grafana (NO_OPEN=1 opens no tab)
make receipts              # list the receipt PDFs in .local/receipts (OPEN=1 opens the folder)
make status ID=<refund_id> # print the GET /refunds/<id> envelope
make audit                 # print the gateway audit lines (AGENT=<id> filters)
make model-mode            # print the deployed router mode
make model-mode MODE=fake  # switch the running cluster to fake or default (FORCE=1 skips the open-refund gate)
make test-safety           # the safety suite, in fake mode
make test-durability       # the durability suite, in fake mode
make check-infra           # the infra probes
```

Notes on these commands:

- There is no target named `coverage`. The coverage targets are `test-cover`, `test-cover-report` and `test-cover-html`.
- `make up` recreates the whole cluster and the `.local/` folder. It is not idempotent, and it removes old receipts.
- `make deploy` and `make model-mode MODE=...` restart durin. A restart empties the in-memory grants, the audit ring and the metric counters. A mode switch lasts until the next `make deploy`, which rebuilds `durin-config` from `config.yaml`.
- `make model-mode MODE=...` refuses while a refund is open, unless `FORCE=1` is set.
- `make demo` runs `make up` when the cluster is missing. With `MODEL=default` it runs the happy path on the live providers, then switches to fake mode for the negative scenarios, and puts the starting mode back at the end. That mode needs LM Studio running on the host and an Anthropic key in `secrets.yaml`. `MODEL=fake` needs neither. `MODEL=live` is an alias of `MODEL=default`.
- `make test-safety` and `make test-durability` switch the router to fake mode and switch it back afterwards.
- `make ui` opens only the Temporal UI on port 8233 and Grafana on port 3000. The `/audit` and `/metrics` pages need their own port-forward of `svc/durin` port 9090 in `durin-system`.
- `make check-infra` creates probe pods in the cluster. `make test-safety`, `make test-durability` and `make demo` start refunds.
- To see the agent pods, run `kubectl --context kind-durin -n durin-agents get pods`.

## Config and secrets

- `config.sample.yaml` and `secrets.example.yaml` are committed. `config.yaml` and `secrets.yaml` are git-ignored, and `make copy-config` creates them.
- The config keys are flat `UPPER_SNAKE` names. An environment variable of the same name overrides a key.
- `make deploy` turns `config.yaml` into the ConfigMap `durin-config` and `secrets.yaml` into a Secret that only the durin pod mounts. No agent pod and no executor pod gets it.
- Never open or print `secrets.yaml`. It holds a real API key. Read `secrets.example.yaml` when you need the key names.
- `make test` fails when a real config or secrets file is tracked, or when a secret-shaped value is found in git.

## Conventions

The rules live in `.claude/principles/` and the procedures in `.claude/skills/`. Read the ones for your task. Do not copy them here. In short:

- Config goes through the one viper package in `config/`, where each getter marks its key as required or optional.
- Logging uses logrus through `log/`.
- HTTP uses Negroni with gorilla/mux.
- Wiring is a constructor chain in `dependencies/`. Nothing else builds its own dependencies.
- Interfaces are declared on the caller's side.
- Tests are testify suites with hand-written mocks in `mocks.go` or `*_mocks.go` files. There is no generated mock.
- The main module has one metrics registry, in `obs/`. The `mockprovider` module has its own.
- `mockprovider/` imports nothing from the main module.

## Rules for every session and agent

1. `git push` in this repo needs Som's explicit OK each time. Commit only when asked.
2. Every `kubectl` and `istioctl` call must pass `--context kind-durin`. Never rely on the current context.
3. Never open or print `secrets.yaml`, and never commit a secret. Check `git status` and the staged files before each commit.
4. The make fragments must work on GNU Make 3.81, and the scripts must work on bash 3.2, which are the macOS defaults.
5. Every document and comment uses full sentences and sentence case headings, with no em-dash and no semicolon in prose. Code blocks and inline code are exempt. `.claude/principles/writing-style-principles.md` holds the full rule and the check command.
6. Documents do not use milestone codes, stage codes or decision ids. Name the stage or the thing in words.
7. Edit only the paths your brief assigns. Do not add features. Never fabricate output.
8. Do not weaken a NetworkPolicy, an AuthorizationPolicy or a check to make something pass.

## Known limits

- Gateway grants, audit lines (a ring of the newest 1000) and metric counters live in durin's memory. A restart loses them.
- The Temporal dev server uses in-memory SQLite, and the mock provider keeps its state in memory. A restart of either loses workflow history or payouts.
- Live model runs vary between runs. Only the fake mode gives pinned, repeatable results.
- The swarm of 100 refunds with 8 at a time and a primary limit of 60000 tokens per minute has not been measured end to end.
- A port-forward bypasses the mesh policies. A page that opens through `make ui` proves nothing about what a pod may reach.
