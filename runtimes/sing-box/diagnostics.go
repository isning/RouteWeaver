package managedsingbox

import (
	"context"
	"errors"
	"net"
	"time"

	M "github.com/sagernet/sing/common/metadata"

	"routeweaver/internal/diagnosticexec"
	"routeweaver/internal/diagnostics"
)

type diagnosticOutcome struct {
	digest  string
	expires time.Time
	result  diagnostics.Result
}

type diagnosticConn struct {
	net.Conn
	stop func() bool
}

func (c *diagnosticConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

// NewDiagnosticExecutor builds a connector-scoped executor using sing-box's
// resolved outbound or endpoint manager without exposing shell or native config.
func (r *Runtime) newDiagnosticExecutor(loopbackTargets map[string]string) *diagnosticexec.Executor {
	return diagnosticexec.New(diagnosticexec.Options{
		LoopbackTargets: loopbackTargets,
		RouteDialer: func(ctx context.Context, path diagnostics.ManagedPath, network, address string) (net.Conn, error) {
			return r.dialManagedRoute(ctx, path, network, address)
		},
	})
}

func (r *Runtime) dialManagedRoute(ctx context.Context, path diagnostics.ManagedPath, network, address string) (net.Conn, error) {
	if r == nil || r.box == nil || network != "tcp" {
		return nil, diagnostics.ErrNotStarted
	}
	tag, ok := r.routeOutbound(path.EntryEndpointID, path.RouteID)
	if !ok || tag != path.ConnectorID {
		return nil, diagnostics.ErrNotStarted
	}
	dest := M.ParseSocksaddr(address)
	if !dest.IsValid() || dest.Port == 0 {
		return nil, errors.New("invalid diagnostic destination")
	}
	pinned, _, err := resolveAndPin(ctx, dest, r.policyForEntry(path.EntryEndpointID), r.resolver, r.resolveNet)
	if err != nil {
		return nil, err
	}
	var conn net.Conn
	if outbound, found := r.box.Outbound().Outbound(tag); found {
		conn, err = outbound.DialContext(ctx, network, pinned)
	} else if ep, found := r.box.Endpoint().Get(tag); found {
		conn, err = ep.DialContext(ctx, network, pinned)
	} else {
		return nil, diagnostics.ErrNotStarted
	}
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	return &diagnosticConn{Conn: conn, stop: stop}, nil
}

func (r *Runtime) RunDiagnostic(ctx context.Context, j diagnostics.Job) (diagnostics.Result, error) {
	if r == nil || j.Validate(j.Scope) != nil || j.PathMode != "managed_route" || j.ManagedPath == nil || j.Status != "running" {
		return diagnostics.Result{}, diagnostics.ErrNotStarted
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return diagnostics.Result{}, diagnostics.ErrNotStarted
	}
	r.pending.Add(1)
	r.mu.Unlock()
	defer r.pending.Done()

	tag, ok := r.routeOutbound(j.ManagedPath.EntryEndpointID, j.ManagedPath.RouteID)
	if !ok || tag != j.ManagedPath.ConnectorID {
		return diagnostics.Result{}, diagnostics.ErrNotStarted
	}
	key := j.ID + "\x00" + j.AttemptID
	digest := diagnostics.Digest(j)
	now := time.Now()

	r.diagMu.Lock()
	for id, old := range r.diagCompleted {
		if !now.Before(old.expires) {
			delete(r.diagCompleted, id)
		}
	}
	if old, ok := r.diagCompleted[key]; ok {
		r.diagMu.Unlock()
		if old.digest != digest {
			return diagnostics.Result{}, diagnostics.ErrNotStarted
		}
		return old.result, nil
	}
	if _, exists := r.diagCancels[key]; exists {
		r.diagMu.Unlock()
		return diagnostics.Result{}, errors.New("diagnostic job attempt already running")
	}
	if len(r.diagCancels) > 0 || len(r.diagCompleted) >= 64 {
		r.diagMu.Unlock()
		return diagnostics.Result{}, diagnostics.ErrNotStarted
	}
	diagCtx, cancel := context.WithCancel(r.ctx)
	r.diagCancels[key] = cancel
	r.diagMu.Unlock()

	stopParent := context.AfterFunc(ctx, cancel)
	defer stopParent()
	res := r.diagExec.Execute(diagCtx, j)

	r.diagMu.Lock()
	delete(r.diagCancels, key)
	r.diagCompleted[key] = diagnosticOutcome{digest: digest, expires: j.ExpiresAt, result: res}
	r.diagMu.Unlock()
	cancel()
	return res, nil
}

func (r *Runtime) CancelDiagnostic(jobID, attemptID string) error {
	r.diagMu.Lock()
	cancel := r.diagCancels[jobID+"\x00"+attemptID]
	r.diagMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}
