# routeweaver-sing-box

Managed runtime adapter `routeweaver/managed-sing-box@1.14.4-rw1` embedding unchanged upstream `github.com/sagernet/sing-box` `v1.14.4` without replacing upstream core files.

## Boundaries
- Uses `box.Context` wrapped `adapter.InboundRegistry` and `adapter.EndpointRegistry` so every inbound/endpoint invokes RouteWeaver's `adapter.Router` admission decorator before outbound dialing.
- Wraps accepted TCP streams (`meteredConn`) and UDP packet streams (`meteredPacketConn`) without implementing `sing`'s `ReaderWithUpstream`, `WriterWithUpstream`, `WithUpstream`, `ReadCounter`, `WriteCounter`, `io.ReaderFrom`, `io.WriterTo`, or `syscall.Conn` bypass seams.
- Enforces control-plane admission leases, online IP limits, concurrent connection limits, duplex entry rate limits, finite byte budgets, destination IP pinning (`AllowCIDRs` + public IP filtering), local monotonic lease expiry, sticky account revocation, zero-baseline/quiescent final journals, and bounded per-connector diagnostics over private inherited descriptors or same-UID Unix sockets.
