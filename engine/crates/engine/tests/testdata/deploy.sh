#!/bin/sh
# Deploys the inventory service.
set -eu

target="${1:-staging}"
echo "deploying to $target"

build() {
  go build -o bin/server ./cmd/server
}

build
scp bin/server "deploy@$target:/srv/inventory/"
ssh "deploy@$target" systemctl restart inventory
