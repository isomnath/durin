# Network isolation principles

The network is a security boundary only when the default is closed and every opening is named, justified and tested.

## Default deny

1. Every namespace that runs untrusted or semi-trusted workloads has a NetworkPolicy that denies all ingress and all egress. Openings are added as separate, narrow policies. A trusted namespace that is left without a default deny is an exception that is written down with its reason.
2. Egress is denied as carefully as ingress. An untrusted workload that can reach the internet can exfiltrate anything it can read.
3. The cloud metadata address `169.254.169.254` and the Kubernetes API are unreachable from untrusted workloads.
4. DNS is opened explicitly, and only to the cluster DNS service. A meshed pod also needs egress to the mesh control plane on its discovery port, and nothing more.

## Identity at the mesh layer

5. Mutual TLS is strict across the mesh. A plaintext connection between workloads is refused.
6. An AuthorizationPolicy allows a connection by workload identity, which is the service account principal, and not by IP address.
7. The mesh also starts from deny. Each workload gets an allow-nothing policy, and then explicit allow rules for the principals, ports, methods and paths it serves.

## Layering

8. NetworkPolicy and AuthorizationPolicy are both applied. The first works at L3 and L4 in the node, and the second works at L7 in the sidecar. Either one alone can be bypassed by a mistake in the other.
9. A workload that runs untrusted code has one allowed destination, which is the enforcement point. It reaches nothing else.
10. Outbound calls to external services leave through one controlled egress path, where the destination is allowlisted and the call is attributable.

## Verification

11. Every rule has a probe that tests both directions. One probe shows that the allowed path works, and another shows that the denied path is refused.
12. A probe runs from the same namespace and with the same identity as the workload it stands in for.
13. A policy is never weakened to make a check pass. If a check fails, either the policy or the design is wrong, and the answer is to fix that.
14. A sidecar must not keep a finished pod alive. Use native sidecars for run-to-completion pods.

## Writing the rules correctly

15. In a NetworkPolicy peer, a `namespaceSelector` and a `podSelector` in the same list item are combined with AND. In two separate items they are combined with OR, which widens the rule.
16. Select a namespace by the automatic `kubernetes.io/metadata.name` label, which cannot be forged by relabelling.
17. Keep each Service's `targetPort` equal to its `port`, so that both policy layers name the same port.
18. Once a workload has any ALLOW AuthorizationPolicy, every request that no rule matches is denied. Write allow rules only, and let absence deny.
19. Narrow an allow rule as far as the caller needs. A metrics scraper is allowed one method and one path on one port, not the whole listener.
20. An AuthorizationPolicy is enforced at the destination sidecar. A `kubectl port-forward` enters on loopback and bypasses it, so a check through a port-forward proves nothing about mesh policy.

## Reading a refusal

21. A refusal check names the layer that must refuse, and it passes only when the refusal has the shape of that layer. A NetworkPolicy drop is a timeout after DNS has resolved. An AuthorizationPolicy denial is an HTTP 403 with the body `RBAC: access denied`. An mTLS rejection of plaintext is a connection reset.
22. A failure that is not a deny does not count as a refusal. A name that does not resolve or a port with no listener proves nothing.
23. Every refusal check follows a positive control, which shows that the probe works and that the target is up.
