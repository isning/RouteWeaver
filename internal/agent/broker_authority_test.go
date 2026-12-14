package agent

import (
	"context"
	"routeweaver/internal/entrypolicy"
	"time"
)

type brokerAuthority struct{}

func (brokerAuthority) Acquire(ctx context.Context, q entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	return entrypolicy.Lease{Allowed: true, LeaseID: q.PresenceID, AccountID: "account", RouteID: "route", ExpiresAt: time.Now().Add(30 * time.Second)}, nil
}

func (brokerAuthority) Release(context.Context, string) error { return nil }
