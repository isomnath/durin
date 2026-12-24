# Kubernetes workload principles

These rules apply to every manifest and every pod that the system creates at runtime.

## Declarative and reproducible

1. Everything that runs in the cluster is described by a manifest in git. Nothing is created by hand.
2. A cold start is one command. The same command gives the same cluster every time.
3. Every kubectl and istioctl call names its context explicitly. A command that relies on the current context can hit the wrong cluster.

## Pod security

4. A container runs as a non-root user, with `runAsNonRoot: true` and a numeric `runAsUser`.
5. The root filesystem is read-only. Writable space is a sized `emptyDir`.
6. All Linux capabilities are dropped and `allowPrivilegeEscalation` is false.
7. The seccomp profile is `RuntimeDefault` or stricter.
8. A pod that does not call the Kubernetes API sets `automountServiceAccountToken: false`.
9. A pod that does need an identity gets its own service account and a projected token with a dedicated audience and a short expiry.
10. No pod uses host networking, host PID, host paths or privileged mode.

## Resources and lifecycle

11. Every container declares CPU and memory requests and limits. A pod without limits can starve its neighbors.
12. A long-running workload has readiness and liveness probes. A run-to-completion workload uses `restartPolicy: Never` and is supervised by its owner.
13. A workload handles SIGTERM, finishes or checkpoints its work within the termination grace period, and exits.
14. A pod is disposable. Any state that must survive lives outside the pod.

## Namespaces, RBAC and labels

15. Workloads of different trust levels live in different namespaces, so that policy can be written per namespace.
16. RBAC grants are namespaced and name specific verbs and resources. No workload gets `cluster-admin` or a wildcard.
17. Every object carries consistent labels for the application, the component and the owner, so that selectors and queries work.
18. A workload that creates pods at runtime gets a namespaced Role in the target namespace with only the verbs it uses. It gets no `watch`, no `deletecollection`, no access to Secrets and no right to mint tokens, because the kubelet mints projected tokens.

## Secrets and config

19. A Secret is created from a file that git ignores, by a make target. A committed sample shows its shape.
20. A Secret is mounted only into the workload that uses it. Untrusted workloads mount none.
21. Config is a ConfigMap or a file from the image. It is not baked into command-line flags scattered across manifests.
22. A Secret is created with server-side apply or `create`, so that no last-applied annotation holds a copy of its value.
23. After a config, secret or image change, the workload is restarted with a rollout and the rollout is awaited.
24. In a multi-document manifest, an object comes after the objects it depends on, because apply goes in file order.

## Verification

25. Every rule above is checkable with a read-only command, and the infra check script runs those commands.
26. A probe pod stands in for a real workload by carrying its labels and its identity. It is labelled as a probe, it uses a pinned image, it mounts nothing, and it is deleted when the check ends.
