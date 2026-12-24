---
name: istio
description: "Install and configure Istio on kind: minimal profile, strict mesh-wide mTLS, native sidecars, and AuthorizationPolicies keyed on workload identity. Use for any service mesh, mTLS or L7 authorization work."
---

# Istio

This skill covers the mesh layer. It sits on top of the NetworkPolicies from the `kubernetes` skill and does not replace them.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/network-isolation-principles.md`: It gives the rules for mTLS, identity-based policy and layering.
- `.claude/principles/security-first-principles.md`: It says that identity comes from the platform and that the default is deny.

## Procedure

1. Pass `--context kind-durin` on every istioctl and kubectl call.
2. Install with `istioctl install -f deploy/istio/istio-operator.yaml`, using the minimal profile. The operator file is input to istioctl only, so never apply it with kubectl.
3. Install Istio after the namespaces and before any workload, so that pods in labelled namespaces get sidecars.
4. Size istiod and the proxies with small requests and limits in the operator file, because the cluster runs on a laptop.
5. Enable native sidecars with `ENABLE_NATIVE_SIDECARS=true`, so that a run-to-completion pod exits when its main container exits.
6. Apply a mesh-wide `PeerAuthentication` in STRICT mode in the root namespace.
7. Label each namespace that should be in the mesh for sidecar injection, and confirm that pods have the proxy.
8. Write ALLOW rules only. Once a workload or a namespace has an ALLOW `AuthorizationPolicy`, every request that no rule matches is denied.
9. Name the source principal or namespace, the port and, where the caller needs less than the whole listener, the methods and the paths.
10. Use a namespace-wide policy for a rule that holds for every workload, and a policy with a selector for a single workload.
11. Remember that a policy is enforced at the destination sidecar and that `kubectl port-forward` bypasses it.
12. Write principals in the form `cluster.local/ns/<namespace>/sa/<service-account>`.
13. Keep the NetworkPolicies in place. The mesh policy is a second layer.
14. Check the result with `istioctl analyze` and `istioctl proxy-status`, and probe both the allowed and the denied path from a pod with the right identity. An Istio denial is an HTTP 403 with the body `RBAC: access denied`, a NetworkPolicy drop is a timeout, and an mTLS rejection of plaintext is a connection reset.
15. If Istio still fails after about an hour, stop and report. Do not fall back to a weaker setup on your own.

## Checklist before you report done

- [ ] A plaintext call between meshed workloads is refused.
- [ ] A call from an identity that is not allowed gets a 403 from the sidecar.
- [ ] A finished run-to-completion pod reaches the Completed state and is not held by its sidecar.
- [ ] The command `istioctl analyze` reports no errors.
- [ ] No policy was weakened to make a check pass.
