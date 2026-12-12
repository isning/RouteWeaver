package managedsingbox

import (
	"context"
	"errors"
	"net"

	M "github.com/sagernet/sing/common/metadata"

	"routeweaver/internal/diagnosticexec"
	"routeweaver/internal/diagnostics"
)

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
	if outbound, found := r.box.Outbound().Outbound(tag); found {
		return outbound.DialContext(ctx, network, dest)
	}
	if ep, found := r.box.Endpoint().Get(tag); found {
		return ep.DialContext(ctx, network, dest)
	}
	return nil, diagnostics.ErrNotStarted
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
	diagCtx, cancel := context.WithCancel(r.ctx)
	stopParent := context.AfterFunc(ctx, cancel)
	defer stopParent()

	r.diagMu.Lock()
	if _, exists := r.diagCancels[key]; exists {
		r.diagMu.Unlock()
		cancel()
		return diagnostics.Result{}, errors.New("diagnostic job attempt already running")
	}
	r.diagCancels[key] = cancel
	r.diagMu.Unlock()
	defer func() {
		r.diagMu.Lock()
		delete(r.diagCancels, key)
		r.diagMu.Unlock()
		cancel()
	}()
	return r.diagExec.Execute(diagCtx, j), nil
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
