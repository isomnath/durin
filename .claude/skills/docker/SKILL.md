---
name: docker
description: "Write Dockerfiles and build images for Go binaries and CLI tools: multi-stage builds, distroless or minimal bases, non-root users, pinned versions and loading into kind. Use for any image or Dockerfile work."
---

# Docker

This skill covers how images are built here.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/container-image-principles.md`: It gives the rules for small, reproducible and secret-free images.
- `.claude/principles/security-first-principles.md`: It says that no secret may enter an image.

## Procedure

1. Put each image in its own folder as `images/<name>/Dockerfile`, with a header comment that names the owner, the binary it runs and the reasons for its base.
2. Write a multi-stage Dockerfile. Declare `ARG GO_IMAGE` and `ARG RUNTIME_IMAGE` with pinned defaults before the first `FROM`. The build script `images/build.sh` holds the pinned values and passes them in.
3. Use `gcr.io/distroless/static-debian12:nonroot` for a static binary, and the distroless image for the language when an interpreter is needed.
4. Copy `go.mod` and `go.sum` and run `go mod download` before copying the source, so that the module layer is cached.
5. Build with `CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w'`.
6. Build from the repository root with `-f images/<name>/Dockerfile`. For a separate Go module, copy only that module's folder into the build stage.
7. Set `USER 65532:65532`, which is the distroless nonroot user, and an exec-form `ENTRYPOINT`.
8. For CLI tools, download static binaries in a separate `tools` stage. Pin each by version, select the file with `TARGETARCH`, check it with `sha256sum -c` against the published checksum for arm64 and for amd64, and fail for any other architecture.
9. Copy only the verified binaries into the final stage with `install -m 0555`. When a tool cannot run on distroless, use the smallest base that works and note it for the README.
10. Keep a `Dockerfile.dockerignore` beside each Dockerfile, which BuildKit reads in place of the root `.dockerignore`. Exclude `**/config.yaml`, secret data files at any depth, env files, kubeconfigs, `.git`, `docs`, `deploy` and `images`, and re-include only the files the image copies.
11. Never pass a secret as a build argument, set one with `ENV` or copy one into a layer. Non-secret defaults may use `ENV`.
12. Build with `--platform linux/<host arch>` and `--provenance=false`, because `kind load` needs a plain single-architecture image.
13. Build one image per binary. Build and load through `make images`, which runs the build script for the host architecture and loads each image into the kind cluster.
14. On the local kind cluster, images carry the fixed `dev` tag with `imagePullPolicy: Never`, and a rollout restart picks up a rebuild. Use an immutable tag such as the git commit for any image that leaves the laptop.
15. Pin public images that probes and tools use to a version tag that has a build for the host architecture.
16. Check the result with `docker history` and by running the image with `--read-only` and a non-root user.

## Checklist before you report done

- [ ] The final image has no shell and no package manager, or the exception is recorded.
- [ ] The image runs as non-root with a read-only root filesystem.
- [ ] No tag is `latest`, and no secret is visible in `docker history`.
- [ ] The image builds from a clean checkout with one make target.
