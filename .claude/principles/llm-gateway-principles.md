# LLM gateway principles

The model provider is external, rate limited and the largest cost. Every model call therefore goes through one layer that routes it, limits it and accounts for it.

## Abstraction

1. There is one provider interface. Real providers and the test fake implement it, and no caller knows which one it is talking to.
2. No workload calls a provider directly. All calls pass through the routing layer, so that limits and accounting cannot be bypassed.
3. Provider keys are held by the routing layer alone and are read from the secret store.
4. Model identifiers are configuration. They are looked up in the provider's current documentation and never guessed.

## Routing and failure

5. A caller names a tier, and the serving provider maps the tier to a model from config.
6. Calls go to a primary provider until it has served its token limit for a rolling minute, and then to a secondary provider.
7. Fail over to the secondary on rate limits and outages, which means HTTP 429 and 5xx. A failure of the secondary is final for that call.
8. Never fail over on a client error. A 4xx other than 429 is the caller's mistake, and another provider will not fix it.
9. Every provider attempt has a timeout.

## Cost

10. Every call reports input and output tokens, and the usage is charged to the caller that made it.
11. Budget is reserved before the call and settled after it, so that concurrent calls cannot overspend together.
12. A caller over its budget is refused with a clear reason. It is not silently degraded.

## Safety

13. No credential ever enters a prompt, a tool result or any other part of the model context.
14. Model output is untrusted input. It can propose an action, and it can never authorize one.
15. Tool results are scrubbed of secrets before they are returned to the model.

## Testability

16. A scripted fake provider plays fixed turns from files and can branch on the last tool result. Every path, including errors, is testable without a key or a network.
17. Every served call emits a metric labeled with provider, model and whether the secondary served it.
