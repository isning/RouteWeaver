#!/usr/bin/env bash
set -euo pipefail
ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"
mkdir -p bin
SB_TAGS="with_gvisor,with_quic,with_dhcp,with_wireguard,with_utls,with_acme,with_clash_api,with_tailscale,with_ccm,with_ocm,with_cloudflared,with_naive_outbound,with_usbip,with_openvpn,with_openconnect,badlinkname,tfogo_checklinkname0,with_purego"
TARGET_OS=${GOOS:-$(scripts/go.sh env GOOS)}
TARGET_ARCH=${GOARCH:-$(scripts/go.sh env GOARCH)}
SB_LDFLAGS=""
case "$TARGET_OS/$TARGET_ARCH" in
  linux/amd64) SB_LDFLAGS="-I /lib64/ld-linux-x86-64.so.2" ;;
  linux/arm64) SB_LDFLAGS="-I /lib/ld-linux-aarch64.so.1" ;;
esac
CGO_ENABLED=0 scripts/go.sh build -trimpath -buildvcs=false -o bin/routeweaver-control-plane ./cmd/control-plane
CGO_ENABLED=0 scripts/go.sh build -trimpath -buildvcs=false -o bin/routeweaver-node-agent ./cmd/node-agent
CGO_ENABLED=0 scripts/go.sh build -trimpath -buildvcs=false -o bin/routeweaver-notification-migrate ./cmd/notification-migrate
CGO_ENABLED=0 scripts/go.sh -C runtimes/xray build -trimpath -buildvcs=false -o ../../bin/routeweaver-xray ./cmd/routeweaver-xray
CGO_ENABLED=0 scripts/go.sh -C runtimes/sing-box build -trimpath -buildvcs=false ${SB_LDFLAGS:+-ldflags "$SB_LDFLAGS"} -tags "$SB_TAGS" -o ../../bin/routeweaver-sing-box ./cmd/routeweaver-sing-box
npm --prefix web run build
printf '\nBuilt control-plane, node-agent, managed Xray, managed sing-box, offline notification maintenance tool and web/dist. No publication or deployment was performed.\n'
