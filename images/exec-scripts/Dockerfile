# exec-scripts executor image (owner: executor). Built by `make images` from
# the repo root as exec-scripts:dev for the host architecture. It runs execd with
# EXECUTOR_KIND=exec-scripts (python). python runs only the baked-in order_lookup.py over the
# baked-in order data, with python3 -I. The runtime is distroless python3, nonroot, which
# ships /usr/bin/python3 (3.11). The build context excludes config, secrets and .git
# (Dockerfile.dockerignore).
ARG GO_IMAGE=golang:1.27

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags='-s -w' -o /out/execd ./cmd/execd

FROM gcr.io/distroless/python3-debian12:nonroot
COPY --from=build /out/execd /execd
COPY images/exec-scripts/scripts/order_lookup.py /opt/durin/scripts/order_lookup.py
COPY images/exec-scripts/data/orders.json /opt/durin/data/orders.json
# 65532 is the distroless nonroot user. The pod adds a read-only root and an emptyDir at /work.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/execd"]
