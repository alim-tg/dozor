#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

OPS="${DOZOR_OPS:-ops}"
[ -f "$OPS/hosts.env" ] && . "$OPS/hosts.env"
: "${SERVER_HOST:?set SERVER_HOST in $OPS/hosts.env}"
CONFIG="${DOZOR_CONFIG:-$OPS/dozor.yaml}"
REMOTE_DIR="${REMOTE_DIR:-/opt/dozor}"

version="${VERSION:-$(date -u +%Y%m%d.%H%M)}"
build() {
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o deploy/build/dozor ./cmd/dozor
}

server() {
  local files=(deploy/build/dozor deploy/Dockerfile deploy/docker-compose.yml)
  scp -q "${files[@]}" "$SERVER_HOST:$REMOTE_DIR/"
  scp -q "$CONFIG" "$SERVER_HOST:$REMOTE_DIR/dozor.yaml"
  [ -f "$OPS/docker-compose.override.yml" ] && scp -q "$OPS/docker-compose.override.yml" "$SERVER_HOST:$REMOTE_DIR/"
  ssh "$SERVER_HOST" "cd $REMOTE_DIR && docker compose up -d --build && docker image prune -f >/dev/null"
}

node() {
  local name="$1" host="$2"
  scp -q deploy/build/dozor deploy/dozor-node.service "$host":/tmp/
  ssh -n "$host" 'SUDO=$([ "$(id -u)" = 0 ] || echo sudo); $SUDO install -m 755 /tmp/dozor /usr/local/bin/dozor && $SUDO install -m 644 /tmp/dozor-node.service /etc/systemd/system/dozor-node.service && $SUDO systemctl daemon-reload && $SUDO systemctl enable --now dozor-node && $SUDO systemctl restart dozor-node && rm -f /tmp/dozor /tmp/dozor-node.service'
  echo "node $name on $host: updated"
}

nodes() {
  for pair in ${NODES:-}; do
    local name="${pair%%=*}" host="${pair#*=}"
    if [ -z "${1:-}" ] || [ "$1" = "$name" ]; then node "$name" "$host"; fi
  done
}

build
case "${1:-all}" in
  server) server ;;
  nodes) nodes ;;
  node) nodes "${2:?node name}" ;;
  all) server; nodes ;;
  *) echo "usage: $0 [all|server|nodes|node <name>]"; exit 2 ;;
esac
echo "deployed $version"
