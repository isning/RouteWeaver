package managedsingbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

const chunkSize = 16 << 10

type managedInboundRegistry struct {
	adapter.InboundRegistry
	wrap func(adapter.Router) adapter.Router
}

func (m managedInboundRegistry) Create(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, inboundType string, options any) (adapter.Inbound, error) {
	return m.InboundRegistry.Create(ctx, m.wrap(router), logger, tag, inboundType, options)
}

var _ option.InboundOptionsRegistry = managedInboundRegistry{}
var _ adapter.InboundRegistry = managedInboundRegistry{}

type managedEndpointRegistry struct {
	adapter.EndpointRegistry
	wrap func(adapter.Router) adapter.Router
}

func (m managedEndpointRegistry) Create(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, endpointType string, options any) (adapter.Endpoint, error) {
	return m.EndpointRegistry.Create(ctx, m.wrap(router), logger, tag, endpointType, options)
}

var _ option.EndpointOptionsRegistry = managedEndpointRegistry{}
var _ adapter.EndpointRegistry = managedEndpointRegistry{}

type managedRouter struct {
	adapter.Router
	runtime *Runtime
}

func (m *managedRouter) RouteConnection(ctx context.Context, conn net.Conn, metadata adapter.InboundContext) error {
	if passthrough, err := m.runtime.checkDetour(metadata, false); err != nil {
		_ = conn.Close()
		return err
	} else if passthrough {
		return m.Router.RouteConnection(ctx, conn, metadata)
	}
	f, wrapped, updatedMeta, err := m.runtime.admitTCP(ctx, conn, metadata, nil)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer f.finish()
	return m.Router.RouteConnection(f.ctx, wrapped, updatedMeta)
}

func (m *managedRouter) RouteConnectionEx(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	if onClose != nil {
		onClose = N.OnceClose(onClose)
	}
	if passthrough, err := m.runtime.checkDetour(metadata, false); err != nil {
		N.CloseOnHandshakeFailure(conn, onClose, err)
		return
	} else if passthrough {
		m.Router.RouteConnectionEx(ctx, conn, metadata, onClose)
		return
	}
	f, wrapped, updatedMeta, err := m.runtime.admitTCP(ctx, conn, metadata, onClose)
	if err != nil {
		N.CloseOnHandshakeFailure(conn, onClose, err)
		return
	}
	wrappedClose := N.OnceClose(func(it error) {
		f.finish()
		if onClose != nil {
			onClose(it)
		}
	})
	m.Router.RouteConnectionEx(f.ctx, wrapped, updatedMeta, wrappedClose)
}

func (m *managedRouter) RoutePacketConnection(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext) error {
	if _, err := m.runtime.checkDetour(metadata, true); err != nil {
		_ = conn.Close()
		return err
	}
	f, wrapped, updatedMeta, err := m.runtime.admitUDP(ctx, conn, metadata, nil)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer f.finish()
	return m.Router.RoutePacketConnection(f.ctx, wrapped, updatedMeta)
}

func (m *managedRouter) RoutePacketConnectionEx(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) {
	if onClose != nil {
		onClose = N.OnceClose(onClose)
	}
	if _, err := m.runtime.checkDetour(metadata, true); err != nil {
		N.CloseOnHandshakeFailure(conn, onClose, err)
		return
	}
	f, wrapped, updatedMeta, err := m.runtime.admitUDP(ctx, conn, metadata, onClose)
	if err != nil {
		N.CloseOnHandshakeFailure(conn, onClose, err)
		return
	}
	wrappedClose := N.OnceClose(func(it error) {
		f.finish()
		if onClose != nil {
			onClose(it)
		}
	})
	m.Router.RoutePacketConnectionEx(f.ctx, wrapped, updatedMeta, wrappedClose)
}

func (r *Runtime) checkDetour(metadata adapter.InboundContext, isPacket bool) (bool, error) {
	if metadata.InboundDetour != "" {
		if isPacket {
			r.incRejected()
			return false, errors.New("inbound detour unsupported for packet connections on managed sing-box")
		}
		if r.detours[metadata.Inbound] != metadata.InboundDetour {
			r.incRejected()
			return false, errors.New("unauthorized inbound detour")
		}
		return true, nil
	}
	if metadata.LastInbound != "" {
		if r.detours[metadata.LastInbound] != metadata.Inbound {
			r.incRejected()
			return false, errors.New("unauthorized last-inbound handoff")
		}
	}
	return false, nil
}

func (r *Runtime) admitTCP(ctx context.Context, conn net.Conn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) (*flow, net.Conn, adapter.InboundContext, error) {
	binding, ok := r.bindings[metadata.Inbound+"\x00"+metadata.User]
	if !ok {
		r.incRejected()
		return nil, nil, metadata, errors.New("unmapped principal binding")
	}
	requirePhysical := r.httpHeaderTransports[metadata.Inbound]
	clientIP, physicalAddr, err := extractPeerIP(conn, metadata, requirePhysical)
	if err != nil {
		r.incRejected()
		return nil, nil, metadata, err
	}
	policy := r.policyForEntry(binding.EntryID)
	pinned, origDomain, err := resolveAndPin(ctx, metadata.Destination, policy, r.resolver, r.resolveNet)
	if err != nil {
		r.incRejected()
		return nil, nil, metadata, err
	}
	if requirePhysical && physicalAddr.IsValid() {
		metadata.Source = M.SocksaddrFromNetIP(physicalAddr)
	}
	if origDomain != "" && metadata.Domain == "" {
		metadata.Domain = origDomain
	}
	metadata.Destination = pinned
	metadata.DestinationAddresses = []netip.Addr{pinned.Addr}

	f, err := r.openFlow(
		ctx,
		binding,
		clientIP,
		func() {
			_ = conn.Close()
		},
		func() {
			_ = conn.SetDeadline(time.Unix(1, 0))
			_ = conn.Close()
			if bottom := extractBottomConn(conn); bottom != nil && bottom != conn {
				_ = bottom.Close()
			}
			if onClose != nil {
				onClose(net.ErrClosed)
			}
		},
	)
	if err != nil {
		r.incRejected()
		return nil, nil, metadata, err
	}
	return f, wrapMeteredConn(conn, f), metadata, nil
}

func (r *Runtime) admitUDP(ctx context.Context, conn N.PacketConn, metadata adapter.InboundContext, onClose N.CloseHandlerFunc) (*flow, N.PacketConn, adapter.InboundContext, error) {
	binding, ok := r.bindings[metadata.Inbound+"\x00"+metadata.User]
	if !ok {
		r.incRejected()
		return nil, nil, metadata, errors.New("unmapped principal binding")
	}
	requirePhysical := r.httpHeaderTransports[metadata.Inbound]
	clientIP, physicalAddr, err := extractPacketConnPeerIP(conn, metadata, requirePhysical)
	if err == nil && requirePhysical && physicalAddr.IsValid() {
		metadata.Source = M.SocksaddrFromNetIP(physicalAddr)
	}
	if err != nil {
		r.incRejected()
		return nil, nil, metadata, err
	}
	policy := r.policyForEntry(binding.EntryID)
	var origDomain string
	if metadata.Destination.IsValid() && metadata.Destination.Port != 0 {
		pinned, dom, err := resolveAndPin(ctx, metadata.Destination, policy, r.resolver, r.resolveNet)
		if err != nil {
			r.incRejected()
			return nil, nil, metadata, err
		}
		origDomain = dom
		if origDomain != "" && metadata.Domain == "" {
			metadata.Domain = origDomain
		}
		metadata.Destination = pinned
		metadata.DestinationAddresses = []netip.Addr{pinned.Addr}
	}

	f, err := r.openFlow(
		ctx,
		binding,
		clientIP,
		func() {
			_ = conn.Close()
		},
		func() {
			_ = conn.Close()
			if onClose != nil {
				onClose(net.ErrClosed)
			}
		},
	)
	if err != nil {
		r.incRejected()
		return nil, nil, metadata, err
	}
	return f, &meteredPacketConn{
		raw:      conn,
		flow:     f,
		policy:   policy,
		resolver: r.resolver,
		network:  r.resolveNet,
	}, metadata, nil
}

type upstreamHolder interface {
	Upstream() any
}

func extractBottomConn(conn net.Conn) net.Conn {
	cur := any(conn)
	bottom := conn
	for range 16 {
		if cur == nil {
			break
		}
		if nc, ok := cur.(net.Conn); ok && nc != nil {
			bottom = nc
		}
		u, ok := cur.(upstreamHolder)
		if !ok {
			break
		}
		next := u.Upstream()
		if next == nil || next == cur {
			break
		}
		cur = next
	}
	return bottom
}

type remoteAddrHolder interface {
	RemoteAddr() net.Addr
}

func unwrapPhysicalRemoteAddr(raw any) (netip.AddrPort, netip.Addr, bool) {
	cur := raw
	var best net.Addr
	for range 32 {
		if cur == nil {
			break
		}
		if ra, ok := cur.(remoteAddrHolder); ok && ra != nil {
			if addr := ra.RemoteAddr(); addr != nil {
				best = addr
			}
		}
		u, ok := cur.(upstreamHolder)
		if !ok {
			break
		}
		next := u.Upstream()
		if next == nil || next == cur {
			break
		}
		cur = next
	}
	if best == nil {
		return netip.AddrPort{}, netip.Addr{}, false
	}
	ip := addrToIP(best)
	if !ip.IsValid() || ip.IsUnspecified() {
		return netip.AddrPort{}, netip.Addr{}, false
	}
	var ap netip.AddrPort
	if parsed, err := netip.ParseAddrPort(best.String()); err == nil {
		ap = netip.AddrPortFrom(ip, parsed.Port())
	}
	return ap, ip, true
}

func validateClientPeerAddr(ip netip.Addr) (string, error) {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return "", errors.New("physical peer IP unavailable")
	}
	if ip.Zone() != "" {
		return "", errors.New("zoned client peer unsupported")
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return "", errors.New("non-unicast client peer IP unsupported")
	}
	return ip.String(), nil
}

func extractPeerIP(conn net.Conn, metadata adapter.InboundContext, requirePhysical bool) (string, netip.AddrPort, error) {
	if ap, ip, ok := unwrapPhysicalRemoteAddr(conn); ok {
		s, err := validateClientPeerAddr(ip)
		return s, ap, err
	}
	if requirePhysical {
		return "", netip.AddrPort{}, errors.New("physical peer IP unavailable")
	}
	s, err := extractPacketPeerIP(metadata)
	return s, netip.AddrPort{}, err
}

func extractPacketConnPeerIP(conn N.PacketConn, metadata adapter.InboundContext, requirePhysical bool) (string, netip.AddrPort, error) {
	if ap, ip, ok := unwrapPhysicalRemoteAddr(conn); ok {
		s, err := validateClientPeerAddr(ip)
		return s, ap, err
	}
	if requirePhysical {
		return "", netip.AddrPort{}, errors.New("physical peer IP unavailable")
	}
	s, err := extractPacketPeerIP(metadata)
	return s, netip.AddrPort{}, err
}

func extractPacketPeerIP(metadata adapter.InboundContext) (string, error) {
	if metadata.Source.Addr.IsValid() {
		return validateClientPeerAddr(metadata.Source.Addr)
	}
	return "", errors.New("physical peer IP unavailable")
}

func addrToIP(addr net.Addr) netip.Addr {
	switch v := addr.(type) {
	case *net.TCPAddr:
		if ip, ok := netip.AddrFromSlice(v.IP); ok {
			return ip.Unmap()
		}
	case *net.UDPAddr:
		if ip, ok := netip.AddrFromSlice(v.IP); ok {
			return ip.Unmap()
		}
	default:
		if ap, err := netip.ParseAddrPort(addr.String()); err == nil {
			return ap.Addr().Unmap()
		}
	}
	return netip.Addr{}
}

func newPresenceID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// meteredConn strictly implements ONLY net.Conn (never ReaderWithUpstream,
// WriterWithUpstream, WithUpstream, ReadCounter, WriteCounter, io.ReaderFrom,
// io.WriterTo, or syscall.Conn) so sing/common/bufio never unwraps or splices it.
type meteredConn struct {
	raw        net.Conn
	flow       *flow
	readMu     sync.Mutex
	pending    []byte
	pendingErr error
}

type meteredWriteCloserConn struct {
	*meteredConn
}

var _ N.WriteCloser = (*meteredWriteCloserConn)(nil)

func wrapMeteredConn(raw net.Conn, f *flow) net.Conn {
	mc := &meteredConn{raw: raw, flow: f}
	if _, ok := N.UnwrapWriter(raw).(N.WriteCloser); ok {
		return &meteredWriteCloserConn{meteredConn: mc}
	}
	return mc
}

func (c *meteredWriteCloserConn) CloseWrite() error {
	return N.CloseWrite(c.raw)
}

var _ net.Conn = (*meteredConn)(nil)

func (c *meteredConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !c.flow.beginIO() {
		return 0, net.ErrClosed
	}
	defer c.flow.endIO()

	c.readMu.Lock()
	defer c.readMu.Unlock()

	if len(c.pending) > 0 {
		allowed, err := c.flow.reserveUpTo(min(len(p), len(c.pending)), true)
		if err != nil {
			return 0, net.ErrClosed
		}
		copy(p[:allowed], c.pending[:allowed])
		c.pending = c.pending[allowed:]
		var readErr error
		if len(c.pending) == 0 {
			c.pending = nil
			readErr = c.pendingErr
			c.pendingErr = nil
		}
		c.flow.commitActual(allowed, true)
		if waitErr := c.flow.waitRate(allowed); waitErr != nil {
			go c.flow.close()
			return allowed, waitErr
		}
		return allowed, readErr
	}

	if err := c.flow.waitAvailable(); err != nil {
		return 0, net.ErrClosed
	}
	limit := min(len(p), chunkSize)
	n, readErr := c.raw.Read(p[:limit])
	if n < 0 {
		n = 0
	}
	if n > limit {
		n = limit
	}
	if n == 0 {
		return 0, readErr
	}

	allowed, err := c.flow.reserveUpTo(n, true)
	if err != nil {
		return 0, net.ErrClosed
	}
	if allowed < n {
		c.pending = append([]byte(nil), p[allowed:n]...)
		c.pendingErr = readErr
		readErr = nil
	}
	c.flow.commitActual(allowed, true)
	if waitErr := c.flow.waitRate(allowed); waitErr != nil {
		go c.flow.close()
		return allowed, waitErr
	}
	return allowed, readErr
}

func (c *meteredConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !c.flow.beginIO() {
		return 0, net.ErrClosed
	}
	defer c.flow.endIO()

	total := 0
	for total < len(p) {
		want := len(p) - total
		reserved, err := c.flow.reserveUpTo(want, false)
		if err != nil {
			return total, net.ErrClosed
		}
		if waitErr := c.flow.waitRate(reserved); waitErr != nil {
			c.flow.reconcileTransfer(reserved, 0, false)
			go c.flow.close()
			return total, waitErr
		}
		// Measurement is payload admitted to the managed entry link; commit before
		// raw.Write so any peer woken by delivered bytes observes causal counters.
		c.flow.commitActual(reserved, false)
		n, writeErr := c.raw.Write(p[total : total+reserved])
		if n < 0 {
			n = 0
		}
		if n > reserved {
			n = reserved
		}
		total += n
		if writeErr != nil {
			return total, writeErr
		}
		if n < reserved {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (c *meteredConn) Close() error {
	return c.raw.Close()
}

func (c *meteredConn) LocalAddr() net.Addr                { return c.raw.LocalAddr() }
func (c *meteredConn) RemoteAddr() net.Addr               { return c.raw.RemoteAddr() }
func (c *meteredConn) SetDeadline(t time.Time) error      { return c.raw.SetDeadline(t) }
func (c *meteredConn) SetReadDeadline(t time.Time) error  { return c.raw.SetReadDeadline(t) }
func (c *meteredConn) SetWriteDeadline(t time.Time) error { return c.raw.SetWriteDeadline(t) }
func (c *meteredConn) FrontHeadroom() int                 { return N.CalculateFrontHeadroom(c.raw) }
func (c *meteredConn) RearHeadroom() int                  { return N.CalculateRearHeadroom(c.raw) }

// meteredPacketConn strictly implements ONLY N.PacketConn plus headroom/MTU
// queries without exposing any upstream/counter/unwrap interfaces to sing/common/bufio.
type meteredPacketConn struct {
	raw      N.PacketConn
	flow     *flow
	policy   compiledDestinationPolicy
	resolver *net.Resolver
	network  string
}

var _ N.PacketConn = (*meteredPacketConn)(nil)

func (c *meteredPacketConn) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	if !c.flow.beginIO() {
		return M.Socksaddr{}, net.ErrClosed
	}
	defer c.flow.endIO()

	if err := c.flow.waitAvailable(); err != nil {
		return M.Socksaddr{}, net.ErrClosed
	}
	dest, err := c.raw.ReadPacket(buffer)
	if err != nil {
		return dest, err
	}
	pinned, _, pinErr := resolveAndPin(c.flow.ctx, dest, c.policy, c.resolver, c.network)
	if pinErr != nil {
		buffer.Reset()
		c.flow.runtime.incRejected()
		return M.Socksaddr{}, pinErr
	}
	n := buffer.Len()
	if n > 0 {
		if err := c.flow.reserveExact(n, true); err != nil {
			buffer.Reset()
			return M.Socksaddr{}, net.ErrClosed
		}
		if waitErr := c.flow.waitRate(n); waitErr != nil {
			c.flow.reconcileTransfer(n, 0, true)
			buffer.Reset()
			go c.flow.close()
			return M.Socksaddr{}, waitErr
		}
		c.flow.commitActual(n, true)
	}
	return pinned, nil
}

func (c *meteredPacketConn) WritePacket(buffer *buf.Buffer, destination M.Socksaddr) error {
	if !c.flow.beginIO() {
		buffer.Release()
		return net.ErrClosed
	}
	defer c.flow.endIO()

	n := buffer.Len()
	if n > 0 {
		if err := c.flow.reserveExact(n, false); err != nil {
			buffer.Release()
			return net.ErrClosed
		}
		if waitErr := c.flow.waitRate(n); waitErr != nil {
			c.flow.reconcileTransfer(n, 0, false)
			go c.flow.close()
			buffer.Release()
			return waitErr
		}
		c.flow.commitActual(n, false)
	}
	return c.raw.WritePacket(buffer, destination)
}

func (c *meteredPacketConn) Close() error {
	return c.raw.Close()
}

func (c *meteredPacketConn) LocalAddr() net.Addr                { return c.raw.LocalAddr() }
func (c *meteredPacketConn) SetDeadline(t time.Time) error      { return c.raw.SetDeadline(t) }
func (c *meteredPacketConn) SetReadDeadline(t time.Time) error  { return c.raw.SetReadDeadline(t) }
func (c *meteredPacketConn) SetWriteDeadline(t time.Time) error { return c.raw.SetWriteDeadline(t) }
func (c *meteredPacketConn) FrontHeadroom() int                 { return N.CalculateFrontHeadroom(c.raw) }
func (c *meteredPacketConn) RearHeadroom() int                  { return N.CalculateRearHeadroom(c.raw) }
func (c *meteredPacketConn) WriterMTU() int                     { return N.CalculateMTU(nil, c.raw) }
func (c *meteredPacketConn) ReaderMTU() int                     { return N.CalculateMTU(c.raw, nil) }

// rateBucket implements a monotonic token bucket for shared duplex entry pacing.
type rateBucket struct {
	mu          sync.Mutex
	bps         float64
	burst       float64
	tokens      float64
	last        time.Time
	initialized bool
}

func newRateBucket(bps int64) *rateBucket {
	b := &rateBucket{last: time.Now()}
	b.SetRate(bps)
	return b
}

func (b *rateBucket) SetRate(bps int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if bps <= 0 {
		b.bps = 0
		b.burst = 0
		b.tokens = 0
		b.initialized = false
		return
	}
	rate := float64(bps)
	if b.initialized && b.bps == rate {
		return
	}
	now := time.Now()
	if b.initialized && b.bps > 0 {
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens += elapsed * b.bps
			if b.tokens > b.burst {
				b.tokens = b.burst
			}
		}
	}
	b.last = now
	b.bps = rate
	b.burst = max(b.bps, float64(2*chunkSize))
	if !b.initialized {
		b.tokens = b.burst
		b.initialized = true
	} else if b.tokens > b.burst {
		b.tokens = b.burst
	}
}

func (b *rateBucket) Wait(ctx context.Context, n int) error {
	if n <= 0 || b == nil {
		return nil
	}
	remaining := float64(n)
	for remaining > 0 {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b.mu.Lock()
		if b.bps <= 0 {
			b.mu.Unlock()
			return nil
		}
		now := time.Now()
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens += elapsed * b.bps
			if b.tokens > b.burst {
				b.tokens = b.burst
			}
			b.last = now
		}
		take := min(remaining, b.burst)
		if b.tokens >= take {
			b.tokens -= take
			remaining -= take
			b.mu.Unlock()
			continue
		}
		deficit := take - b.tokens
		b.tokens = 0
		remaining -= take
		waitDur := time.Duration(deficit / b.bps * float64(time.Second))
		b.mu.Unlock()
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
