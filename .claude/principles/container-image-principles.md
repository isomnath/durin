# Container image principles

An image is the unit of deployment and a large part of the attack surface. A small, reproducible image is easier to trust.

1. Build in a multi-stage Dockerfile. The build stage holds the toolchain, and the final stage holds only the binary and the files it needs at runtime.
2. Use a distroless or scratch base for the final stage. An image with no shell and no package manager gives an attacker little to work with.
3. When a tool cannot run on distroless, use the smallest base that works and record the reason.
4. Run as a non-root user. Set a numeric `USER` in the Dockerfile.
5. Build static Go binaries with `CGO_ENABLED=0`, strip them with `-ldflags='-s -w'`, and remove local paths with `-trimpath`.
6. Pin base images by version tag at least, and by digest where reproducibility matters. Never use `latest`. Declare each base image as a build argument with a pinned default, and set the value in one place, which is the build script.
7. No secret ever enters a layer. Build arguments and copied files are visible in the image history.
8. Keep the build context small with an ignore file that excludes git data, local config, secrets and build output. Exclude config and secret files at any depth, and match them by data extension so that source code with a similar name still builds.
9. Order layers from least to most frequently changed. Copy `go.mod` and `go.sum` and download modules before copying the source, so that the module layer is cached.
10. Build one image per binary. An image does one job.
11. Build for the architecture of the target cluster. On a local kind cluster this is the host architecture, and images are loaded with `kind load docker-image`.
12. Tag images with an immutable identifier such as the git commit, so that a running pod can be traced to its source.
13. The entrypoint is the binary in exec form, so that it runs as PID 1 and receives signals.
14. A binary downloaded from a third party is pinned by version and checked against a published SHA-256 for each supported architecture. The build fails for an architecture that has no pinned checksum.
15. Downloads and unpacking happen in a build stage. Only the verified binary is copied into the final image, and tools that were needed only to unpack it stay behind.
16. Match the runtime base to what the binary needs. A static binary runs on distroless static, and an interpreter runs on the distroless image for that language.
17. Non-secret defaults may be set with `ENV`. A secret is never set with `ENV` or `ARG`, and it arrives from the environment at run time.
18. Files copied into the final image are owned by root and are not writable by the runtime user.
19. The build script builds every image definition it finds, so that a new image is never skipped silently.
