# exec-cli executor image (owner: executor). Built by `make images` from
# the repo root as exec-cli:dev for the host architecture. It runs execd with EXECUTOR_KIND=exec-cli
# (jq and pandoc). Every downloaded binary is pinned by version and checked against the sha256 its
# release page publishes, for arm64 and amd64:
#   jq 1.8.2      https://github.com/jqlang/jq/releases/tag/jq-1.8.2 (jq-linux-<arch>, sha256sum.txt)
#   pandoc 3.15   https://github.com/jgm/pandoc/releases/tag/3.15 (pandoc-3.15-linux-<arch>.tar.gz)
#   typst 0.15.1  https://github.com/typst/typst/releases/tag/v0.15.1 (typst-<arch>-unknown-linux-musl.tar.xz)
# All three are static, so the runtime is distroless static, nonroot. typst is pandoc's PDF engine
# and embeds its own fonts. The build context excludes config, secrets and .git (Dockerfile.dockerignore).
ARG GO_IMAGE=golang:1.27

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/execd ./cmd/execd

FROM ${GO_IMAGE} AS tools
ARG TARGETARCH
# xz only unpacks the typst archive in this build stage. It never reaches the runtime image.
RUN apt-get update && apt-get install -y --no-install-recommends xz-utils && rm -rf /var/lib/apt/lists/*
WORKDIR /dl
RUN set -eu; \
    case "$TARGETARCH" in \
      arm64) jq_arch=arm64; pandoc_arch=arm64; typst_arch=aarch64; \
        jq_sum=8b85c817833814ddca00a144c33705546355afccf0cf39b188f3cdb48b852309; \
        pandoc_sum=715e5137b7594c243c4f5462ebae6d62d9d3f5bfa826f4ae833ade5e40a07052; \
        typst_sum=5aa8d74a3d906e60ea12a66ac2f37f8eef1b14cbad7182a745e393a10c23dcee ;; \
      amd64) jq_arch=amd64; pandoc_arch=amd64; typst_arch=x86_64; \
        jq_sum=b1c22172dd303f3be49e935aa56aa48a8b7a46e0bc838b4997d3bb451495870f; \
        pandoc_sum=b1b952cf00581713d9141f571b1855bc40fc766061ea97e51bba6f48efa0ddac; \
        typst_sum=a6d077d0a95eed5a2eba715b2dae06be954f624ccbf85758a03f389ded33118c ;; \
      *) echo "exec-cli: no pinned binaries for $TARGETARCH"; exit 1 ;; \
    esac; \
    curl -fsSL -o jq "https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-linux-${jq_arch}"; \
    curl -fsSL -o pandoc.tar.gz "https://github.com/jgm/pandoc/releases/download/3.15/pandoc-3.15-linux-${pandoc_arch}.tar.gz"; \
    curl -fsSL -o typst.tar.xz "https://github.com/typst/typst/releases/download/v0.15.1/typst-${typst_arch}-unknown-linux-musl.tar.xz"; \
    echo "${jq_sum}  jq" | sha256sum -c -; \
    echo "${pandoc_sum}  pandoc.tar.gz" | sha256sum -c -; \
    echo "${typst_sum}  typst.tar.xz" | sha256sum -c -; \
    mkdir -p /out; \
    install -m 0555 jq /out/jq; \
    tar -xzf pandoc.tar.gz; install -m 0555 pandoc-3.15/bin/pandoc /out/pandoc; \
    tar -xJf typst.tar.xz; install -m 0555 "typst-${typst_arch}-unknown-linux-musl/typst" /out/typst; \
    install -d -m 0555 /out/empty

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/execd /execd
COPY --from=tools /out/jq /usr/local/bin/jq
COPY --from=tools /out/pandoc /usr/local/bin/pandoc
COPY --from=tools /out/typst /usr/local/bin/typst
COPY images/exec-cli/templates/receipt.html /opt/durin/templates/receipt.html
# An empty folder owned by root, mode 0555: jq's HOME and pandoc's --data-dir, so neither reads a
# config file from the agent's folder (runner.EmptyDir).
COPY --from=tools /out/empty /opt/durin/empty
# 65532 is the distroless nonroot user. The pod adds a read-only root and an emptyDir at /work.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/execd"]
