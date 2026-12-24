#!/usr/bin/env bash
# Builds every Durin image that exists and loads it into the kind cluster durin (make images).
# - Every images/<name>/Dockerfile found is built as <name>:dev for the host architecture,
#   so an image outside the expected list is built too.
# - An expected image whose Dockerfile is missing gets a skip line.
# - If the cluster durin is not running, images are built but not loaded (make up loads them
#   after creating the cluster).
# - The base layers are pinned tags, passed as build args. durin, the agent-<role> images and
#   mockprovider use static-debian12:nonroot. The executors choose their own distroless runtime.
#   GO_IMAGE goes to every Dockerfile, and RUNTIME_IMAGE only to those that declare it.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1

DURIN_TAG=dev
DURIN_GO_IMAGE=golang:1.27
DURIN_RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot
DURIN_PLATFORM="linux/$(docker version --format '{{.Server.Arch}}')"

# Expected images: a skip line while images/<name>/Dockerfile is missing.
DURIN_EXPECTED_IMAGES="
agent-coordinator
agent-validator
agent-refund
agent-comms
agent-resolution
exec-scripts
exec-cli
exec-egress
mockprovider
"

if kind get clusters 2>/dev/null | grep -qx durin; then
  DURIN_LOAD=1
else
  DURIN_LOAD=0
  echo "images: kind cluster durin is not running; building only, not loading"
fi

for name in $DURIN_EXPECTED_IMAGES; do
  if [ ! -f "images/$name/Dockerfile" ]; then
    echo "images: skipping $name (images/$name/Dockerfile is missing)"
  fi
done

for dockerfile in images/*/Dockerfile; do
  # An unmatched glob stays literal, and there is nothing to build then.
  [ -f "$dockerfile" ] || continue
  name=$(basename "$(dirname "$dockerfile")")
  echo "images: building $name:$DURIN_TAG for $DURIN_PLATFORM..."
  # Single platform, no provenance attestation: kind load needs a plain single-arch image.
  # RUNTIME_IMAGE goes only to a Dockerfile that declares ARG RUNTIME_IMAGE. The executors pick
  # their own runtime base, and an undeclared build arg would only print a warning.
  if grep -q '^ARG RUNTIME_IMAGE' "$dockerfile"; then
    docker build --platform "$DURIN_PLATFORM" --provenance=false \
      --build-arg GO_IMAGE="$DURIN_GO_IMAGE" --build-arg RUNTIME_IMAGE="$DURIN_RUNTIME_IMAGE" \
      -t "$name:$DURIN_TAG" -f "$dockerfile" .
  else
    docker build --platform "$DURIN_PLATFORM" --provenance=false \
      --build-arg GO_IMAGE="$DURIN_GO_IMAGE" \
      -t "$name:$DURIN_TAG" -f "$dockerfile" .
  fi
  if [ "$DURIN_LOAD" = "1" ]; then
    echo "images: loading $name:$DURIN_TAG into kind cluster durin..."
    kind load docker-image "$name:$DURIN_TAG" --name durin
  fi
done

# Pulled fixture images: pre-pulled best effort, inside each kind node. The node's own
# containerd pulls the image, so it fetches only the node's architecture. kind load is not used
# here: on Docker's containerd image store a pulled multi-arch image keeps its full index but only
# one platform's content, and kind load imports with --all-platforms, which fails with
# "content digest ... not found". The pods that use these images keep imagePullPolicy
# IfNotPresent, so if the pull fails (for example with no network) the node pulls the image on
# first use. A failure here prints a skip line and never fails make images or make up.
DURIN_PULLED_IMAGES="curlimages/curl:8.11.1"
if [ "$DURIN_LOAD" = "1" ]; then
  for img in $DURIN_PULLED_IMAGES; do
    for node in $(kind get nodes --name durin 2>/dev/null); do
      echo "images: pre-pulling $img inside kind node $node..."
      if docker exec "$node" crictl pull "$img" >/dev/null 2>&1; then
        echo "images: $img pulled in $node"
      else
        echo "images: skipping the pre-pull of $img in $node, the node pulls it on first use (IfNotPresent)"
      fi
    done
  done
fi
echo "images: done"
