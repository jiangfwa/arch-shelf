#!/bin/sh
# Build the arch-shelf container image for linux/amd64.
# Usage: build-image.sh <tag>
# Prints the push command but does not push.
set -eu

# Image repository, for example registry.example.com/team/arch-shelf.
REGISTRY="${SHELF_IMAGE_REPO:?set SHELF_IMAGE_REPO to your image repository}"

if [ $# -lt 1 ]; then
    echo "Usage: $0 <tag>" >&2
    exit 1
fi

TAG="$1"
IMAGE="${REGISTRY}:${TAG}"

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(dirname "$SCRIPT_DIR")"
APP_DIR="${REPO_ROOT}/app"

if [ ! -d "$APP_DIR" ]; then
    echo "Error: app/ directory not found at ${APP_DIR}" >&2
    exit 1
fi

echo "Building ${IMAGE} ..."
docker build --platform linux/amd64 -t "$IMAGE" "$APP_DIR"

echo ""
echo "Build complete. To push:"
echo "  docker push ${IMAGE}"
