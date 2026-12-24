---
name: llm-routing
description: "Build the model call layer: one provider interface, a scripted fake, Anthropic and OpenAI-compatible providers, a primary and a secondary with a token limit per minute, failover on rate limit or outage, model tiers and token usage accounting. Use for any model call, routing, rate-limit or usage work."
---

# Llm routing

This skill covers every call to a language model.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/llm-gateway-principles.md`: It gives the rules for abstraction, routing, cost and safety.
- `.claude/principles/security-first-principles.md`: It gives the rules for keys and for untrusted model output.
- `.claude/principles/error-handling.md`: It describes the typed sentinels that classify a provider error.
- `.claude/principles/observability-patterns.md`: It gives the rules for the call metrics.

## Procedure

1. Define one provider interface that takes a context and a request and returns a response with input and output token counts.
2. Implement the scripted fake first. It reads turns from files and can branch on the last tool result.
3. Implement the real providers behind the same interface. Read the model IDs from config, and confirm the current IDs in the provider's documentation before writing them down.
4. Read provider keys only from the secret store, and keep them out of logs and errors.
5. Route between a primary and a secondary provider, named by `MODELROUTER_PRIMARY` and `MODELROUTER_SECONDARY`. The primary serves until it has used `MODELROUTER_PRIMARY_TOKENS_PER_MINUTE` tokens in a rolling minute, and then the secondary serves. The caller names a tier, and the serving provider maps it to a model from config.
6. Fail over from the primary to the secondary on a rate limit or an outage. A failure of the secondary is final for that call, and a call never goes back to the primary. Do not fail over on a request that a provider rejects with any other 4xx.
7. Set a timeout on every provider attempt.
8. Report the provider's usage to the caller for every served call. The gateway reserves and settles the budget with it.
9. Emit one call metric per served call, labeled with provider, model and `secondary`, which is true when the secondary served. Emit one route metric with the reason `primary`, `budget` or `failover`.
10. Run the unit tests against local HTTP test servers, which need no key. Exercise a live LM Studio with `make demo` in the default mode.

## Checklist before you report done

- [ ] Unit tests cover the token limit, failover on 429 and 5xx, and no failover on 400.
- [ ] No provider key appears in any log, error or response.
- [ ] Every call reports token usage and emits its metric.
