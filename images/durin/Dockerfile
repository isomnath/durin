# durin monolith image (owner: infra). Built by `make images` from the repo root as durin:dev,
# for the host architecture, and loaded into kind with `kind load docker-image --name durin`.
# The base layers (builder and runtime) come in as build args from images/build.sh, as pinned
# tags. durin, the agent-<role> images and mockprovider use static-debian12:nonroot. The
# executors (exec-*) choose their own distroless runtime.
# The build context excludes config.yaml, secrets.yaml and .git (Dockerfile.dockerignore next
# to this file), so no secret can land in any layer.
ARG GO_IMAGE=golang:1.27
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/durin ./cmd/durin

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/durin /durin
# 65532 is the distroless nonroot user. The pod also runs with a read-only root filesystem.
USER 65532:65532
EXPOSE 8080 8081 9090
ENTRYPOINT ["/durin"]
