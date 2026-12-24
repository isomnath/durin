# agent-coordinator image (owner: orchestration). The same build of
# cmd/agent as every agent-<role> image, with ENV AGENT_ROLE set to the role. Built by `make images`
# from the repo root as agent-coordinator:dev for the host architecture. The runtime has no listener,
# calls only the gateway with its projected token and holds no secret. The build context excludes
# config, secrets and .git (Dockerfile.dockerignore).
ARG GO_IMAGE=golang:1.27
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/agent ./cmd/agent

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/agent /agent
ENV AGENT_ROLE=coordinator
# 65532 is the distroless nonroot user. The pod also runs with a read-only root filesystem.
USER 65532:65532
ENTRYPOINT ["/agent"]
