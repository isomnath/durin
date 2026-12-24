# mockprovider image (owner: mock-provider). Built from the repo root as mockprovider:dev for the
# host architecture: docker build -f images/mockprovider/Dockerfile .
# Only the mockprovider/ module enters the build, so nothing from the monolith is compiled in.
# The build context excludes config.yaml, secrets.yaml and .git at any depth
# (Dockerfile.dockerignore next to this file), so no secret can land in any layer.
ARG GO_IMAGE=golang:1.27
ARG RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY mockprovider/go.mod mockprovider/go.sum ./
RUN go mod download
COPY mockprovider/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/mockprovider .

FROM ${RUNTIME_IMAGE}
COPY --from=build /out/mockprovider /mockprovider
# The base keys, so the image boots with only MOCKPROVIDER_API_KEY set. The pod sets the same keys
# literally. MOCKPROVIDER_API_KEY is never baked in: it comes from the environment.
ENV APP_NAME=mockprovider \
    APP_VERSION=0.0.1 \
    APP_ENVIRONMENT=local \
    APP_LOG_LEVEL=info \
    APP_HEALTH_CHECK_API_PATH=/ping \
    APP_API_PORT=8080
# 65532 is the distroless nonroot user. The process writes nothing to disk, so it runs with a
# read-only root filesystem.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/mockprovider"]
