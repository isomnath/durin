# Sandboxed execution principles

Code and commands that come from a model or a user are hostile until proven otherwise. A sandbox makes it safe to run them by limiting what they can see, reach and consume.

## The threat model

A sandbox must contain four things: escape to the host or the platform, lateral movement to other workloads, exfiltration of data, and exhaustion of shared resources.

## Rules

1. The sandbox holds nothing worth stealing. It has no secrets, no platform credentials and no data from other tenants.
2. The sandbox has one caller. It accepts requests only from the trusted component that authorized the action, and it verifies that identity.
3. A command is an argument vector, never a string. It is executed directly and never through a shell, so that metacharacters have no meaning.
4. Only allowlisted binaries run, and each is named by absolute path. Arguments are validated against what that binary is meant to do.
5. The filesystem is read-only except for one working folder per caller. Paths are resolved and checked so that nothing escapes that folder, including through symlinks and `..`.
6. Network egress is denied by default. Any allowed destination is named in policy and enforced outside the sandbox.
7. Every execution has a timeout, a memory limit, a CPU limit, a process limit and a cap on output size. The process group is killed when the timeout fires.
8. The working folder is created per caller with mode 0700 and is never shared between callers. In this repo `execd` does not remove a folder after a run. The folders live on the pod's scratch volume and go away with the pod.
9. A credential that a command needs is attached outside the sandbox, on the outbound path. The process inside can use the access but cannot read the credential.
10. The isolation strength matches the trust level. A shared kernel with hardening is the floor. A user-space kernel or a micro-VM is used for code from untrusted sources in a multi-tenant cluster.
11. Everything that runs is recorded with its arguments, its exit code, its duration and its caller.
12. An allowlisted tool reads no configuration from the caller's folder. Its home and data directories point at an empty, read-only folder, and an interpreter runs in its isolated mode.
13. A compromised sandbox is expected. It is detected by its limits and its denied calls, it is destroyed and replaced, and it never held anything that needs to be rotated.

## Verification

14. Tests attack the sandbox. They try a binary that is not on the allowlist, a shell metacharacter payload, a path escape, a blocked network destination, a fork bomb and an oversized output, and they assert that each is refused or contained.
15. Cold-start time and per-execution overhead are measured, because isolation is paid for in latency.
