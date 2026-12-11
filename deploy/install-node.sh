#!/bin/sh
set -eu

: "${DOZOR_SERVER:?set DOZOR_SERVER, for example https://dozor.example.com}"
: "${DOZOR_NODE:?set DOZOR_NODE, the node name from dozor.yaml}"
: "${DOZOR_TOKEN:?set DOZOR_TOKEN, the node token from DOZOR_NODE_TOKENS}"
REPO="${DOZOR_REPO:-alim-tg/dozor}"
VERSION="${DOZOR_VERSION:-latest}"

[ "$(id -u)" = 0 ] || { echo "run as root (sudo)"; exit 1; }

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "unsupported architecture $(uname -m)"; exit 1 ;;
esac

if [ "$VERSION" = latest ]; then
  URL="https://github.com/$REPO/releases/latest/download/dozor-linux-$ARCH"
else
  URL="https://github.com/$REPO/releases/download/$VERSION/dozor-linux-$ARCH"
fi

TMP="$(mktemp)"
echo "downloading $URL"
curl -fsSL "$URL" -o "$TMP"
install -m 755 "$TMP" /usr/local/bin/dozor
rm -f "$TMP"

mkdir -p /etc/dozor
umask 077
{
  echo "DOZOR_SERVER=$DOZOR_SERVER"
  echo "DOZOR_NODE=$DOZOR_NODE"
  echo "DOZOR_TOKEN=$DOZOR_TOKEN"
  [ -n "${DOZOR_WATCHDOG_TG_TOKEN:-}" ] && echo "DOZOR_WATCHDOG_TG_TOKEN=$DOZOR_WATCHDOG_TG_TOKEN"
  true
} > /etc/dozor/node.env

curl -fsSL "https://raw.githubusercontent.com/$REPO/main/deploy/dozor-node.service" -o /etc/systemd/system/dozor-node.service
systemctl daemon-reload
systemctl enable --now dozor-node
systemctl restart dozor-node
echo "dozor agent $(/usr/local/bin/dozor version) is running as $DOZOR_NODE"
