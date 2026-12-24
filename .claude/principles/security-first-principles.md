# Security first principles

These rules hold for every component that handles untrusted input, credentials or more than one tenant. Each rule states what must be true, so that a design can be checked against it.

## Trust and identity

1. Trust nothing by default. Every caller proves its identity on every call, even inside the cluster.
2. Identity comes from the platform, never from the payload. A workload is identified by a credential that the platform issued and that the receiver verifies, such as a projected service-account token or an mTLS peer certificate. A name or role claimed inside a request body proves nothing.
3. Bind a credential to one audience and a short lifetime, so that a stolen token is useless elsewhere and expires soon.

## Authorization

4. Deny by default. An action is allowed only when an explicit grant covers this identity, this action and this target.
5. Grant the least privilege that does the job. Prefer a narrow grant that expires over a broad grant that lasts.
6. Enforce at one choke point that cannot be bypassed. A check that a caller can route around is not a control.
7. Fail closed. When the policy, the identity check or the audit write fails, the answer is deny.
8. Untrusted text never drives a decision. Model output, tool results and user content are data. A decision is made only from verified identity and stored policy.

## Secrets

9. A secret is read at the moment of use, by the one component that needs it, and is held in memory only.
10. A secret never enters a log, a metric label, an error message, a container image, a manifest in git or the context of a model.
11. A component that runs untrusted code holds no secrets at all. The credential is attached to the outbound call by a trusted component outside it.
12. Prove secrecy with a canary. Seed a unique fake secret and assert that it appears in no caller-visible output and no log.

## Isolation and blast radius

13. Assume any single component can be compromised, and design so that the damage stops at its boundary.
14. Separate tenants at more than one layer, such as identity, network and storage, so that one mistake does not cross a tenant boundary.
15. Limit every resource a caller can consume: time, memory, CPU, output size, call count and spend.

## Attribution

16. Every action is attributable to the workload that made it, the tenant that owns it and the human who triggered it.
17. Every decision, allow or deny, leaves one audit record that cannot be skipped on any code path.

## Verification

18. A safety property is real only when a test attempts the forbidden action and observes the refusal. A test that only exercises the allowed path proves nothing about safety.
