# Managed runtime third-party notices

This inventory records external modules linked by `go list -deps` for the Linux
managed-runtime command with this module's pinned `go.mod` and `go.sum`.
Upstream license/notice texts are reproduced unchanged under `licenses/`.
Go standard-library/toolchain license is included separately. Preserve these files
with binary distributions; dependency upgrades require regenerating and reviewing
this inventory, including package-level third-party notices in changed sources.
This is a dependency inventory, not a legal opinion or a relicensing claim.

The unchanged Xray core is MPL-2.0, source tag [v26.10.31](https://github.com/XTLS/Xray-core/tree/v26.10.31),
commit `a4a3dff5b20c2faae567b742c172c7b95e75c083`, Go module `v1.260327.1-0.20261031132019-a4a3dff5b20c`.
[Its license](licenses/github.com__xtls__xray-core@v1.260327.1-0.20261031132019-a4a3dff5b20c/LICENSE) is included.
Source for each pinned Go module is retrievable from its module path and version,
for example `go mod download -json module@version`; checksum verification uses
`go.sum` and the configured Go checksum database. `go version -m` on the binary
provides a second record of the actual linked module versions.

| Module | Version | Upstream license/notice |
| --- | --- | --- |
| `github.com/andybalholm/brotli` | `v1.2.3` | [LICENSE](licenses/github.com__andybalholm__brotli@v1.2.3/LICENSE), [LICENSE](licenses/github.com__andybalholm__brotli@v1.2.3/flate/LICENSE) |
| `github.com/apernet/quic-go` | `v0.61.1-0.20260806010916-184d081eef3e` | [LICENSE](licenses/github.com__apernet__quic-go@v0.61.1-0.20260806010916-184d081eef3e/LICENSE), [LICENSE.md](licenses/github.com__apernet__quic-go@v0.61.1-0.20260806010916-184d081eef3e/assets/LICENSE.md) |
| `github.com/ghodss/yaml` | `v1.0.1-0.20220118164431-d8423dcdf344` | [LICENSE](licenses/github.com__ghodss__yaml@v1.0.1-0.20220118164431-d8423dcdf344/LICENSE) |
| `github.com/google/gopacket` | `v1.1.19` | [AUTHORS](licenses/github.com__google__gopacket@v1.1.19/AUTHORS), [LICENSE](licenses/github.com__google__gopacket@v1.1.19/LICENSE) |
| `github.com/google/uuid` | `v1.6.0` | [LICENSE](licenses/github.com__google__uuid@v1.6.0/LICENSE) |
| `github.com/gorilla/websocket` | `v1.5.3` | [AUTHORS](licenses/github.com__gorilla__websocket@v1.5.3/AUTHORS), [LICENSE](licenses/github.com__gorilla__websocket@v1.5.3/LICENSE) |
| `github.com/huin/goupnp` | `v1.2.0` | [LICENSE](licenses/github.com__huin__goupnp@v1.2.0/LICENSE) |
| `github.com/jackpal/go-nat-pmp` | `v1.0.2` | [LICENSE](licenses/github.com__jackpal__go-nat-pmp@v1.0.2/LICENSE) |
| `github.com/juju/ratelimit` | `v1.0.2` | [LICENSE](licenses/github.com__juju__ratelimit@v1.0.2/LICENSE) |
| `github.com/klauspost/compress` | `v1.20.0` | [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/gzhttp/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/internal/lz4ref/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/internal/snapref/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/s2/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/s2/cmd/internal/filepathx/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/s2/cmd/internal/readahead/LICENSE), [AUTHORS](licenses/github.com__klauspost__compress@v1.20.0/snappy/AUTHORS), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/snappy/LICENSE), [LICENSE](licenses/github.com__klauspost__compress@v1.20.0/snappy/xerial/LICENSE), [LICENSE.txt](licenses/github.com__klauspost__compress@v1.20.0/zstd/internal/xxhash/LICENSE.txt) |
| `github.com/klauspost/cpuid/v2` | `v2.4.1` | [LICENSE](licenses/github.com__klauspost__cpuid__v2@v2.4.1/LICENSE) |
| `github.com/koron/go-ssdp` | `v0.0.4` | [LICENSE](licenses/github.com__koron__go-ssdp@v0.0.4/LICENSE) |
| `github.com/libp2p/go-nat` | `v1.0.1-0.20250821073202-01afc089f138` | [LICENSE](licenses/github.com__libp2p__go-nat@v1.0.1-0.20250821073202-01afc089f138/LICENSE) |
| `github.com/libp2p/go-netroute` | `v0.2.1` | [LICENSE](licenses/github.com__libp2p__go-netroute@v0.2.1/LICENSE) |
| `github.com/miekg/dns` | `v1.1.73` | [AUTHORS](licenses/github.com__miekg__dns@v1.1.73/AUTHORS), [LICENSE](licenses/github.com__miekg__dns@v1.1.73/LICENSE) |
| `github.com/pelletier/go-toml` | `v1.9.5` | [LICENSE](licenses/github.com__pelletier__go-toml@v1.9.5/LICENSE) |
| `github.com/pion/dtls/v3` | `v3.1.5` | [LICENSE](licenses/github.com__pion__dtls__v3@v3.1.5/LICENSE) |
| `github.com/pion/logging` | `v0.2.4` | [LICENSE](licenses/github.com__pion__logging@v0.2.4/LICENSE) |
| `github.com/pion/stun/v3` | `v3.1.7` | [LICENSE](licenses/github.com__pion__stun__v3@v3.1.7/LICENSE) |
| `github.com/pion/transport/v4` | `v4.1.0` | [LICENSE](licenses/github.com__pion__transport__v4@v4.1.0/LICENSE) |
| `github.com/pires/go-proxyproto` | `v0.16.0` | [LICENSE](licenses/github.com__pires__go-proxyproto@v0.16.0/LICENSE) |
| `github.com/quic-go/qpack` | `v0.6.0` | [LICENSE.md](licenses/github.com__quic-go__qpack@v0.6.0/LICENSE.md) |
| `github.com/refraction-networking/utls` | `v1.8.3-0.20260301010127-aa6edf4b11af` | [LICENSE](licenses/github.com__refraction-networking__utls@v1.8.3-0.20260301010127-aa6edf4b11af/LICENSE), [LICENSE](licenses/github.com__refraction-networking__utls@v1.8.3-0.20260301010127-aa6edf4b11af/dicttls/LICENSE) |
| `github.com/robfig/cron/v3` | `v3.0.1` | [LICENSE](licenses/github.com__robfig__cron__v3@v3.0.1/LICENSE) |
| `github.com/vishvananda/netlink` | `v1.3.1` | [LICENSE](licenses/github.com__vishvananda__netlink@v1.3.1/LICENSE) |
| `github.com/vishvananda/netns` | `v0.0.5` | [LICENSE](licenses/github.com__vishvananda__netns@v0.0.5/LICENSE) |
| `github.com/wlynxg/anet` | `v0.0.5` | [LICENSE](licenses/github.com__wlynxg__anet@v0.0.5/LICENSE) |
| `github.com/xtls/reality` | `v0.0.0-20261014101318-83f621788ca8` | [LICENSE](licenses/github.com__xtls__reality@v0.0.0-20261014101318-83f621788ca8/LICENSE), [LICENSE-Go](licenses/github.com__xtls__reality@v0.0.0-20261014101318-83f621788ca8/LICENSE-Go) |
| `github.com/xtls/xray-core` | `v1.260327.1-0.20261031132019-a4a3dff5b20c` | [LICENSE](licenses/github.com__xtls__xray-core@v1.260327.1-0.20261031132019-a4a3dff5b20c/LICENSE), [LICENSE](licenses/github.com__xtls__xray-core@v1.260327.1-0.20261031132019-a4a3dff5b20c/transport/internet/masque/connectip/LICENSE) |
| `github.com/yuin/gopher-lua` | `v1.1.2` | [LICENSE](licenses/github.com__yuin__gopher-lua@v1.1.2/LICENSE) |
| `go4.org/netipx` | `v0.0.0-20231129151722-fdeea329fbba` | [AUTHORS](licenses/go4.org__netipx@v0.0.0-20231129151722-fdeea329fbba/AUTHORS), [LICENSE](licenses/go4.org__netipx@v0.0.0-20231129151722-fdeea329fbba/LICENSE) |
| `golang.org/x/crypto/x509roots/fallback` | `v0.0.0-20261020153306-9f2b28d4331a` | [LICENSE](licenses/golang.org__x__crypto__x509roots__fallback@v0.0.0-20261020153306-9f2b28d4331a/LICENSE) |
| `golang.org/x/crypto` | `v0.58.0` | [LICENSE](licenses/golang.org__x__crypto@v0.58.0/LICENSE), [PATENTS](licenses/golang.org__x__crypto@v0.58.0/PATENTS) |
| `golang.org/x/exp` | `v0.0.0-20240506185415-9bf2ced13842` | [LICENSE](licenses/golang.org__x__exp@v0.0.0-20240506185415-9bf2ced13842/LICENSE), [PATENTS](licenses/golang.org__x__exp@v0.0.0-20240506185415-9bf2ced13842/PATENTS) |
| `golang.org/x/net` | `v0.62.0` | [LICENSE](licenses/golang.org__x__net@v0.62.0/LICENSE), [PATENTS](licenses/golang.org__x__net@v0.62.0/PATENTS) |
| `golang.org/x/sync` | `v0.24.0` | [LICENSE](licenses/golang.org__x__sync@v0.24.0/LICENSE), [PATENTS](licenses/golang.org__x__sync@v0.24.0/PATENTS) |
| `golang.org/x/sys` | `v0.49.0` | [LICENSE](licenses/golang.org__x__sys@v0.49.0/LICENSE), [PATENTS](licenses/golang.org__x__sys@v0.49.0/PATENTS) |
| `golang.org/x/text` | `v0.43.0` | [LICENSE](licenses/golang.org__x__text@v0.43.0/LICENSE), [PATENTS](licenses/golang.org__x__text@v0.43.0/PATENTS) |
| `golang.org/x/time` | `v0.14.0` | [LICENSE](licenses/golang.org__x__time@v0.14.0/LICENSE), [PATENTS](licenses/golang.org__x__time@v0.14.0/PATENTS) |
| `golang.zx2c4.com/wireguard` | `v0.0.0-20250521234502-f333402bd9cb` | [LICENSE](licenses/golang.zx2c4.com__wireguard@v0.0.0-20250521234502-f333402bd9cb/LICENSE) |
| `google.golang.org/genproto/googleapis/rpc` | `v0.0.0-20260706201446-f0a921348800` | [LICENSE](licenses/google.golang.org__genproto__googleapis__rpc@v0.0.0-20260706201446-f0a921348800/LICENSE) |
| `google.golang.org/grpc` | `v1.84.0` | [AUTHORS](licenses/google.golang.org__grpc@v1.84.0/AUTHORS), [LICENSE](licenses/google.golang.org__grpc@v1.84.0/LICENSE), [NOTICE.txt](licenses/google.golang.org__grpc@v1.84.0/NOTICE.txt) |
| `google.golang.org/protobuf` | `v1.36.12` | [LICENSE](licenses/google.golang.org__protobuf@v1.36.12/LICENSE), [PATENTS](licenses/google.golang.org__protobuf@v1.36.12/PATENTS) |
| `gopkg.in/yaml.v2` | `v2.4.0` | [LICENSE](licenses/gopkg.in__yaml.v2@v2.4.0/LICENSE), [LICENSE.libyaml](licenses/gopkg.in__yaml.v2@v2.4.0/LICENSE.libyaml), [NOTICE](licenses/gopkg.in__yaml.v2@v2.4.0/NOTICE) |
| `gopkg.in/yaml.v3` | `v3.0.1` | [LICENSE](licenses/gopkg.in__yaml.v3@v3.0.1/LICENSE), [NOTICE](licenses/gopkg.in__yaml.v3@v3.0.1/NOTICE) |
| `layeh.com/gopher-luar` | `v1.0.11` | [LICENSE](licenses/layeh.com__gopher-luar@v1.0.11/LICENSE) |
| `lukechampine.com/blake3` | `v1.4.1` | [LICENSE](licenses/lukechampine.com__blake3@v1.4.1/LICENSE) |
