# AI usage log

This log tells how I used AI to build Durin, what it produced, what I decided and where I corrected it. The milestones follow the order of the chunks in the git history.

## Tools and models

- **Claude chats** for the scoping and the design questions before the repository existed.
- **Claude Code** for the build, on my Mac. The first build ran on Claude Opus 5.5. The later rework and the documents ran on Claude Fable 5.2.
- **A lead session and 12 subagents.** Each subagent has a role file in [.claude/agents/](.claude/agents/), and [docs/AGENTS.md](docs/AGENTS.md) describes who owns which paths. The builders write code, the tester checks the running stack from the outside, the reviewer only reads, and the scribe writes the documents.
- **The rules** every agent follows are in [CLAUDE.md](CLAUDE.md), with the detail in [.claude/principles/](.claude/principles/) and [.claude/skills/](.claude/skills/).
- **Inside the product,** which is separate from building it, the model router calls LM Studio on my machine as the primary and the Anthropic API as the secondary.

## How to read the git history

The history is a set of logical commits, one chunk per area. 

## Milestone 1: The agent team and its rules

- **What I asked for:** agent role files with the domain context stripped out, reusable skills and principles, and a map from each agent to the skills it preloads.
- **What it produced:** 12 agents, 19 skills and 29 principle files.
- **What I did with it:** I decided which principle files to keep, ruled that the agent rules and `go.mod` win over a principle file when they conflict, and added the writing rule that every document follows.

## Milestone 2: Contracts and infrastructure

- **What I asked for:** the API specs and schemas, and a kind cluster with Istio strict mTLS, default-deny NetworkPolicies, Temporal, VictoriaMetrics and Grafana, both before any application code.
- **What it produced:** the files in `api/` and `deploy/`, and a probe for every isolation rule that shows both the allow and the deny.
- **What I did with it:** I ran the bring-up and the probes myself and sent back what failed, such as an image load error in `images/build.sh`.

## Milestone 3: The gateway

- **What I asked for:** one enforcement point for every model call, tool call and spawn, with identity from the service account token and the mesh peer.
- **What it produced:** the `gateway/` package with grants, budgets, credential injection, scrubbing and an audit line for each decision.
- **What I did with it:** I added a tool call cap as the answer to a looping agent, with one default and an override that a role can set, and I asked for a distinct audit reason when a spawn limit denies a call.

## Milestone 4: The model router

- **What I asked for:** a primary and a secondary provider, with a token limit per minute on the primary and failover on an outage.
- **What it produced:** the `modelrouter/` package with the limiter, the router and both providers.
- **What I did with it:** the first version leaned on a scripted fake model. I made the live providers the default and kept the fake only as a mode for the negative scenarios and the suites.

## Milestone 5: Agents, executors and the workflow

- **What I asked for:** agent pods that reach only the gateway, sandboxed executors behind the tools, and a Temporal workflow that survives a killed pod.
- **What it produced:** `cmd/agent`, `cmd/execd`, `k8s/`, `temporal/` and the images.
- **What I did with it:** I ran the swarm of refunds on live models, found workflows that ran out of budget, and set the coordinator budget, the concurrency cap and the timeouts from what I measured.

## Milestone 6: The demo, the suites and the documents

- **What I asked for:** a demo by scenario, a safety suite, a durability suite, a Grafana dashboard, and a design document with diagrams.
- **What it produced:** the scripts in `scripts/`, the Postman collection, the Grafana dashboard in `deploy/obs/`, [DESIGN.md](DESIGN.md) and [README.md](README.md).
- **What I did with it:** I had every unverified claim removed from the documents, and I had the code, the comments and the documents checked against each other.

## Three places I overrode or corrected AI output

1. **The Makefile plan.** The first plan let three agents edit one Makefile. I changed it to one root file that only includes `mk/*.mk`, with one owner for each fragment.
2. **The fake model.** The build treated the scripted model as the normal path. I asked for a real router with two providers and a rate limit, and for the fake to be refused outside local and test.
3. **The swarm settings.** The agent suggested changes to the settings. I did not take its values as given. I ran the swarm of 300 refunds by hand, read the results and tuned the settings from them. With a pool of 20000 tokens for each refund, 59 of 300 refunds failed at the cut-off after the payout, although a live refund used a median of only about 17000 tokens. A pool near the median therefore fails the refunds above it, and the pool is now 90000.

## One place AI was clearly better than I would have been alone

**Adversarial checking of its own security boundary.** A read-only reviewer and a black-box tester found holes that a single author would likely have shipped:

- An open quote in the Istio peer header could forge the peer identity in the parser.
- The payout client followed HTTP redirects, which could carry the provider key to another host.
- Another user's id in a tool call was scrubbed before the gateway's check ran, so the audit recorded an allow.

Each one was fixed and given a test.

## One thing I did deliberately without AI, and why

**Deciding how to cut the work into pieces, and in what order.** I set this order myself and gave it to the agents as a constraint on their plans. Infrastructure and contracts come before any implementation.

- **Infrastructure.** The cluster, the mesh and the network rules were scaffolded and tested before any application code. Each isolation rule had to pass its probe first.
- **Contracts.** The API specs and the schemas were written and tested before either side of a boundary was built.
- **Implementation after both, one piece for each boundary.** The gateway, the model router, the executors and the workflow were each built against contracts that were already fixed.

This follows design by contract. A contract states what a caller may send and what it gets back, so each piece can be built and tested alone.

I kept this decision away from AI for two reasons. The order decides which risk is retired first, and that is a judgement about the whole project and not about one piece of code. It is also what keeps parallel agents safe. Agents that build against a contract I have already read cannot quietly agree on a different interface between themselves.
