---
name: kubernetes
description: "Write and verify Kubernetes manifests and the plain net/http Kubernetes API client code for a kind cluster: namespaces, hardened pods, service accounts with projected tokens, RBAC, NetworkPolicy and resource limits. Use for any manifest, cluster or pod-launch work."
---

# Kubernetes

This skill covers the cluster and everything that runs in it. Use the `istio` skill for mesh policy and the `docker` skill for images.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/kubernetes-workload-principles.md`: It gives the rules for pod security, resources, RBAC and secrets.
- `.claude/principles/network-isolation-principles.md`: It gives the default-deny rules and how to probe them.
- `.claude/principles/security-first-principles.md`: It gives the identity and least-privilege rules.

## Procedure

1. Pass `--context kind-durin` on every kubectl call. Never rely on the current context.
2. Use a kind version whose default kindnet CNI enforces NetworkPolicy. The cluster is defined in `deploy/kind/cluster.yaml`.
3. Keep manifests under `deploy/k8s/`, mesh policy under `deploy/istio/` and the metrics stack under `deploy/obs/`. Start each file with a comment that names its owner, what applies it and the reasons for its choices.
4. Put workloads of different trust levels in separate namespaces.
5. Give every namespace that runs untrusted workloads a default-deny NetworkPolicy for ingress and egress. Then add narrow allow policies, including one for cluster DNS and, in meshed namespaces, one for istiod on port 15012.
6. Put `namespaceSelector` and `podSelector` in the same list item when both must match, and select namespaces by `kubernetes.io/metadata.name`.
7. Keep each Service's `targetPort` equal to its `port`.
8. Give a workload that launches pods a namespaced Role in the target namespace with only the verbs it uses, and no access to Secrets or token creation.
9. Harden every pod: non-root with a numeric user, read-only root filesystem, all capabilities dropped, no privilege escalation, `RuntimeDefault` seccomp, and requests and limits on every container.
10. Set `automountServiceAccountToken: false` unless the pod needs an identity. When it does, give it its own service account and a projected token with a dedicated audience and a short expiry.
11. Verify a projected token on the receiving side with the TokenReview API and the expected audience.
12. Use `restartPolicy: Never` for run-to-completion pods, and let their owner relaunch them.
13. Create Secrets only through a make target that reads a gitignored file. Keep a committed sample beside it.
14. Drive the cluster lifecycle through make targets: `make up` creates the kind cluster, builds and loads the images and deploys, `make down` removes it, `make deploy` applies the workload, and `make check-infra` proves the setup with throwaway probes.
15. Load local images with `make images`, which builds for the host architecture and runs `kind load docker-image`. Set `imagePullPolicy: Never` for images that are built locally, and `IfNotPresent` for pinned public images.
16. Apply Secrets with server-side apply, and restart and await the rollout after any config, secret or image change.
17. Order a multi-document manifest so that a service account comes before the pods that use it.
18. Generate the ConfigMap and the Secret at deploy time from the gitignored `config.yaml` and `secrets.yaml`, which `make copy-config` creates from the committed samples.
19. Prove each isolation rule with throwaway probe pods from `deploy/k8s/probes/`. A probe carries the labels and identity of the workload it stands in for, is labelled as a probe, and is deleted in an exit trap.
20. Run a positive control before each refusal check, and accept a refusal only when it has the shape of the layer that should refuse.

## Checklist before you report done

- [ ] Every manifest is in git and applies cleanly from a cold start.
- [ ] No pod runs as root, mounts a host path or lacks limits.
- [ ] No untrusted pod mounts a Secret or a service-account token it does not need.
- [ ] No RBAC rule uses a wildcard.
- [ ] Every NetworkPolicy has a passing allow probe and a passing deny probe.
- [ ] Every kubectl call in scripts and make targets names the context.
