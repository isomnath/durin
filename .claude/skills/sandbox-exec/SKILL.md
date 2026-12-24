---
name: sandbox-exec
description: "Run untrusted commands safely: direct argv execution with no shell, an absolute-path allowlist, a per-caller working folder, timeouts, output caps, hardened pods and denied egress. Use for any work on executing code, scripts or CLI tools for untrusted callers."
---

# Sandbox exec

This skill covers the execution daemon and the pods it runs in.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/sandboxed-execution-principles.md`: It gives the threat model and the containment rules.
- `.claude/principles/security-first-principles.md`: It says that a sandbox holds no secrets and has a limited blast radius.
- `.claude/principles/kubernetes-workload-principles.md`: It gives the pod hardening rules.
- `.claude/principles/network-isolation-principles.md`: It gives the egress rules.
- `.claude/principles/container-image-principles.md`: It gives the rules for the tool images.

## Procedure

1. Accept a request as a binary name and an argument slice. Never accept a command string.
2. Resolve the binary against an allowlist of absolute paths, and refuse anything else.
3. Validate the arguments. Refuse shell metacharacters, and resolve every path to confirm that it stays inside the caller's working folder after symlinks are followed.
4. Run the command with `exec.CommandContext` and a timeout. Set a new process group, and kill the whole group when the context ends.
5. Give the process a minimal, fixed environment. Do not pass the daemon's environment through.
6. Point each tool's home and data directories at an empty, read-only folder baked into the image, and run an interpreter in isolated mode, for example `python3 -I`. A tool then reads no configuration from the caller's folder.
7. Bake the allowlisted binaries, scripts and templates into the image as root-owned, read-only files.
8. Cap stdout and stderr with a limited reader, and report truncation.
9. Create the working folder per caller, with mode 0700, on a sized `emptyDir`. The folder lives as long as the pod.
10. Run in a hardened pod with no service-account token, no Secret and default-deny egress.
11. Accept requests only from the one trusted identity. The mesh policy enforces that, and the daemon has no application auth.
12. Take any credential a command needs from a request header, and keep it out of the disk, the logs and the process arguments.
13. Record every execution with its caller, arguments, exit code and duration.
14. Measure the cold-start time and the overhead per execution.

## Checklist before you report done

- [ ] Tests show that a non-allowlisted binary, a shell metacharacter payload and a path escape are each refused.
- [ ] Tests show that the timeout kills the process group and that the output cap holds.
- [ ] A test shows that a blocked network destination, including `169.254.169.254`, is unreachable.
- [ ] No code path invokes `sh`, `bash` or `exec.Command` with a joined string.
- [ ] The pod spec mounts no Secret and no token.
