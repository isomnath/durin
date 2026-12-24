# exec-egress executor image (owner: executor). Built by `make images` from
# the repo root as exec-egress:dev for the host architecture. It runs execd with
# EXECUTOR_KIND=exec-egress (curl), the only executor the network lets reach the mock provider.
# curl is pinned by version and checked against the sha256 its release page publishes:
#   curl 8.24.0   https://github.com/stunnel/static-curl/releases/tag/8.24.0 (curl-linux-<arch>-musl-8.24.0.tar.xz)
# It is static, so the runtime is distroless static, nonroot. The build context excludes config,
# secrets and .git (Dockerfile.dockerignore).
ARG GO_IMAGE=golang:1.27

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/execd ./cmd/execd

FROM ${GO_IMAGE} AS tools
ARG TARGETARCH
# xz only unpacks the curl archive in this build stage. It never reaches the runtime image.
RUN apt-get update && apt-get install -y --no-install-recommends xz-utils && rm -rf /var/lib/apt/lists/*
WORKDIR /dl
RUN set -eu; \
    case "$TARGETARCH" in \
      arm64) curl_arch=aarch64; curl_sum=1ff775b469c890c308c60aa00ce4f1cd418540087ec505ddf3b918515b9c1fe0 ;; \
      amd64) curl_arch=x86_64; curl_sum=baedef270fcafd7aa5cbf45a53848ac50d8ad26478a205bc1eb5c0c79155b7a6 ;; \
      *) echo "exec-egress: no pinned binary for $TARGETARCH"; exit 1 ;; \
    esac; \
    curl -fsSL -o curl.tar.xz "https://github.com/stunnel/static-curl/releases/download/8.24.0/curl-linux-${curl_arch}-musl-8.24.0.tar.xz"; \
    echo "${curl_sum}  curl.tar.xz" | sha256sum -c -; \
    tar -xJf curl.tar.xz; \
    mkdir -p /out; install -m 0555 curl /out/curl

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/execd /execd
COPY --from=tools /out/curl /usr/local/bin/curl
# 65532 is the distroless nonroot user. The pod adds a read-only root and an emptyDir at /work.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/execd"]
