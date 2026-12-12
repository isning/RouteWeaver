package managedxray

import (
	"context"
	"errors"
	"sync"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport"
	"github.com/xtls/xray-core/transport/pipe"
	"golang.org/x/time/rate"
	"routeweaver/internal/entrypolicy"
)

type managedDispatcher struct {
	inner   routing.Dispatcher
	runtime *Runtime
}

func (d *managedDispatcher) Type() interface{} { return routing.DispatcherType() }
func (d *managedDispatcher) Start() error      { return d.inner.Start() }
func (d *managedDispatcher) Close() error      { return d.inner.Close() }

func deniedClosedLink() *transport.Link {
	// Xray's mux server treats a Dispatch error as carrier-fatal. A closed
	// logical link denies this stream without terminating already admitted
	// sibling streams. No outbound is dispatched and no bytes are admitted.
	reader, writer := pipe.New(pipe.WithSizeLimit(0))
	reader.Interrupt()
	return &transport.Link{Reader: reader, Writer: writer}
}

func (d *managedDispatcher) Dispatch(ctx context.Context, dst xnet.Destination) (*transport.Link, error) {
	if session.TimeoutOnlyFromContext(ctx) {
		// XUDP GlobalID reuse skips normal dispatcher admission across streams;
		// returning an error also causes mux to delete the GlobalID entry immediately.
		return nil, d.runtime.reject()
	}
	observatoryProbe := d.runtime.isAuthorizedObservatoryProbe(ctx, dst)
	destPolicy := d.runtime.destinationPolicy(ctx)
	if observatoryProbe {
		destPolicy = d.runtime.probePolicy
	}
	ctx, dst, err := ResolveDestination(ctx, dst, destPolicy, d.runtime.resolver)
	if err != nil {
		return nil, d.runtime.reject()
	}
	if observatoryProbe {
		return d.inner.Dispatch(ctx, dst)
	}
	if diagnosticCtx, ok := d.runtime.diagnosticContext(ctx); ok {
		return d.inner.Dispatch(diagnosticCtx, dst)
	}
	f, err := d.runtime.admit(ctx, false)
	if err != nil {
		return deniedClosedLink(), nil
	}
	l, err := d.inner.Dispatch(f.ctx, dst)
	if err != nil {
		f.close()
		return nil, err
	}
	udp := dst.Network == xnet.Network_UDP
	// Client-facing link: writer is upload and reader is download.
	reader := &meterReader{inner: l.Reader, flow: f, upload: false, udp: udp, policy: destPolicy}
	writer := &meterWriter{inner: l.Writer, flow: f, upload: true, udp: udp, policy: destPolicy}
	f.install(l, reader.releasePending)
	return &transport.Link{Reader: reader, Writer: writer}, nil
}

func (d *managedDispatcher) DispatchLink(ctx context.Context, dst xnet.Destination, l *transport.Link) error {
	if session.TimeoutOnlyFromContext(ctx) {
		return d.runtime.reject()
	}
	destPolicy := d.runtime.destinationPolicy(ctx)
	ctx, dst, err := ResolveDestination(ctx, dst, destPolicy, d.runtime.resolver)
	if err != nil {
		return d.runtime.reject()
	}
	f, err := d.runtime.admit(ctx, true)
	if err != nil {
		return err
	}
	defer f.close()
	udp := dst.Network == xnet.Network_UDP
	// Outbound-facing link: reader is upload and writer is download.
	reader := &meterReader{inner: l.Reader, flow: f, upload: true, udp: udp, policy: destPolicy}
	f.install(l, reader.releasePending)
	return d.inner.DispatchLink(f.ctx, dst, &transport.Link{Reader: reader, Writer: &meterWriter{inner: l.Writer, flow: f, upload: false, udp: udp, policy: destPolicy}})
}

func (f *flow) count(n int32, upload bool) {
	if upload {
		f.counter.upload.Add(uint64(n))
	} else {
		f.counter.download.Add(uint64(n))
	}
}

// waitRate paces payload in chunkSize steps because the token bucket's burst is chunkSize.
func waitRate(ctx context.Context, bucket *rate.Limiter, n int) error {
	for n > 0 {
		step := min(n, chunkSize)
		if err := bucket.WaitN(ctx, step); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		n -= step
	}
	return ctx.Err()
}

func resolveDatagramDest(ctx context.Context, f *flow, policy entrypolicy.DestinationPolicy, pkt *buf.Buffer) error {
	if pkt.UDP == nil {
		return nil
	}
	// Resolve without cloning session.OutboundsFromContext(ctx): routedDispatch
	// mutates the session outbound concurrently in another goroutine.
	_, pinned, err := resolveDestinationAddr(ctx, *pkt.UDP, policy, f.runtime.resolver)
	if err != nil {
		_ = f.runtime.reject()
		return err
	}
	pkt.UDP = &pinned
	return nil
}

type meterReader struct {
	inner      buf.Reader
	flow       *flow
	upload     bool
	udp        bool
	policy     entrypolicy.DestinationPolicy
	mu         sync.Mutex
	pending    buf.MultiBuffer
	pendingErr error
}

func (r *meterReader) ReadMultiBuffer() (out buf.MultiBuffer, err error) {
	r.mu.Lock()
	defer func() {
		r.mu.Unlock()
		if err != nil {
			r.flow.end(0)
		}
	}()
	if len(r.pending) == 0 {
		r.pending, r.pendingErr = r.inner.ReadMultiBuffer()
	}
	if len(r.pending) == 0 {
		return nil, r.pendingErr
	}
	if r.udp {
		return r.readUDPDatagram()
	}
	rest, part := buf.SplitSize(r.pending, chunkSize)
	r.pending = rest
	if err = waitRate(r.flow.ctx, r.flow.bucket, int(part.Len())); err != nil {
		buf.ReleaseMulti(part)
		buf.ReleaseMulti(r.pending)
		r.pending = nil
		return nil, err
	}
	r.flow.ioMu.RLock()
	n, reserveErr := r.flow.reserveBytes(part.Len(), r.upload)
	if reserveErr != nil {
		r.flow.ioMu.RUnlock()
		buf.ReleaseMulti(part)
		return nil, reserveErr
	}
	if n < part.Len() {
		left, allowed := buf.SplitSize(part, n)
		part = allowed
		r.pending = append(left, r.pending...)
	}
	r.flow.count(part.Len(), r.upload)
	r.flow.ioMu.RUnlock()
	if len(r.pending) == 0 {
		return part, r.pendingErr
	}
	return part, nil
}

func (r *meterReader) readUDPDatagram() (buf.MultiBuffer, error) {
	var pkt *buf.Buffer
	for len(r.pending) > 0 {
		pkt = r.pending[0]
		r.pending = r.pending[1:]
		if pkt != nil {
			break
		}
	}
	if pkt == nil {
		return nil, r.pendingErr
	}
	if r.upload {
		if err := resolveDatagramDest(r.flow.ctx, r.flow, r.policy, pkt); err != nil {
			pkt.Release()
			buf.ReleaseMulti(r.pending)
			r.pending = nil
			return nil, err
		}
	}
	if pktLen := pkt.Len(); pktLen > 0 {
		if err := waitRate(r.flow.ctx, r.flow.bucket, int(pktLen)); err != nil {
			pkt.Release()
			buf.ReleaseMulti(r.pending)
			r.pending = nil
			return nil, err
		}
		r.flow.ioMu.RLock()
		n, reserveErr := r.flow.reserveBytes(pktLen, r.upload)
		if reserveErr != nil || n < pktLen {
			r.flow.ioMu.RUnlock()
			pkt.Release()
			buf.ReleaseMulti(r.pending)
			r.pending = nil
			if reserveErr != nil {
				return nil, reserveErr
			}
			return nil, errors.New("managed byte budget exceeded")
		}
		r.flow.count(pktLen, r.upload)
		r.flow.ioMu.RUnlock()
	}
	out := buf.MultiBuffer{pkt}
	if len(r.pending) == 0 {
		return out, r.pendingErr
	}
	return out, nil
}

func (r *meterReader) releasePending() {
	r.mu.Lock()
	buf.ReleaseMulti(r.pending)
	r.pending = nil
	r.mu.Unlock()
}
func (r *meterReader) Interrupt() { common.Interrupt(r.inner); r.releasePending(); r.flow.end(0) }
func (r *meterReader) Close() error {
	err := common.Close(r.inner)
	r.releasePending()
	r.flow.end(0)
	return err
}

type meterWriter struct {
	inner  buf.Writer
	flow   *flow
	upload bool
	udp    bool
	policy entrypolicy.DestinationPolicy
}

func (w *meterWriter) WriteMultiBuffer(mb buf.MultiBuffer) (err error) {
	defer func() {
		if err != nil {
			w.flow.end(1)
		}
	}()
	if w.udp {
		return w.writeUDPDatagrams(mb)
	}
	for len(mb) > 0 {
		rest, part := buf.SplitSize(mb, chunkSize)
		mb = rest
		if err = waitRate(w.flow.ctx, w.flow.bucket, int(part.Len())); err != nil {
			buf.ReleaseMulti(part)
			buf.ReleaseMulti(mb)
			return err
		}
		// Measurement is payload admitted to the native link, not remote receipt.
		// Count before Write: upstream exposes no partial-write byte count on error.
		w.flow.ioMu.RLock()
		n, reserveErr := w.flow.reserveBytes(part.Len(), w.upload)
		if reserveErr != nil {
			w.flow.ioMu.RUnlock()
			buf.ReleaseMulti(part)
			buf.ReleaseMulti(mb)
			return reserveErr
		}
		if n < part.Len() {
			left, allowed := buf.SplitSize(part, n)
			part = allowed
			mb = append(left, mb...)
		}
		w.flow.count(part.Len(), w.upload)
		err = w.inner.WriteMultiBuffer(part)
		w.flow.ioMu.RUnlock()
		if err != nil {
			buf.ReleaseMulti(mb)
			return err
		}
	}
	return nil
}

func (w *meterWriter) writeUDPDatagrams(mb buf.MultiBuffer) error {
	for len(mb) > 0 {
		pkt := mb[0]
		mb = mb[1:]
		if pkt == nil {
			continue
		}
		if w.upload {
			if err := resolveDatagramDest(w.flow.ctx, w.flow, w.policy, pkt); err != nil {
				pkt.Release()
				buf.ReleaseMulti(mb)
				return err
			}
		}
		pktLen := pkt.Len()
		if pktLen > 0 {
			if err := waitRate(w.flow.ctx, w.flow.bucket, int(pktLen)); err != nil {
				pkt.Release()
				buf.ReleaseMulti(mb)
				return err
			}
		}
		w.flow.ioMu.RLock()
		if pktLen > 0 {
			n, reserveErr := w.flow.reserveBytes(pktLen, w.upload)
			if reserveErr != nil || n < pktLen {
				w.flow.ioMu.RUnlock()
				pkt.Release()
				buf.ReleaseMulti(mb)
				if reserveErr != nil {
					return reserveErr
				}
				return errors.New("managed byte budget exceeded")
			}
			w.flow.count(pktLen, w.upload)
		}
		err := w.inner.WriteMultiBuffer(buf.MultiBuffer{pkt})
		w.flow.ioMu.RUnlock()
		if err != nil {
			buf.ReleaseMulti(mb)
			return err
		}
	}
	return nil
}

func (w *meterWriter) Interrupt()   { common.Interrupt(w.inner); w.flow.end(1) }
func (w *meterWriter) Close() error { err := common.Close(w.inner); w.flow.end(1); return err }
