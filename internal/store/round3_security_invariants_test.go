package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"routeweaver/internal/domain"
	"routeweaver/internal/service"
	"testing"
	"time"
)

func TestGuardBudgetPolicyUpdateRejectsFirstEntitlementCycleWithHistory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{91}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	if _, err := s.CreateUser(domain.User{ID: "hist", Name: "Historical", Enabled: true, QuotaBytes: 1000}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser(domain.User{ID: "fresh", Name: "Fresh", Enabled: true, QuotaBytes: 1000}); err != nil {
		t.Fatal(err)
	}
	// Seed historical usage ledger entry for "hist" before any entitlement exists.
	if err := s.Put("ledger", "hist-1", MeterRecord{
		MeterBatch:    MeterBatch{UserID: "hist", RouteID: "r1", MeterID: "m1", Epoch: "e1", Sequence: 1, RawBytes: 128, ObservedAt: now.Add(-time.Hour)},
		WeightedBytes: 128,
		RateID:        "default-1x",
		RateMicros:    service.RateScale,
		RecordedAt:    now.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	// First entitlement with a monthly cycle must be rejected for user with history.
	tx, err := s.beginWriteTx()
	if err != nil {
		t.Fatal(err)
	}
	monthly := service.Entitlement{
		UserID:   "hist",
		StartsAt: now,
		Cycle:    service.CyclePolicy{Mode: "monthly", Day: 1, Timezone: "UTC+8"},
	}
	if err := s.guardBudgetPolicyUpdateAt(tx, "entitlements", "hist", monthly, now, now); err == nil {
		tx.Rollback()
		t.Fatal("expected first entitlement with non-none cycle to fail when account has usage history")
	}
	tx.Rollback()

	// First entitlement with the default no-reset cycle must succeed even with history.
	tx, err = s.beginWriteTx()
	if err != nil {
		t.Fatal(err)
	}
	noneCycle := service.Entitlement{
		UserID:   "hist",
		StartsAt: now,
		Cycle:    service.CyclePolicy{Mode: "none", Timezone: "UTC+8"},
	}
	if err := s.guardBudgetPolicyUpdateAt(tx, "entitlements", "hist", noneCycle, now, now); err != nil {
		tx.Rollback()
		t.Fatalf("expected first entitlement with default none cycle to succeed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// Fresh user without history can receive a monthly cycle on first entitlement creation.
	tx, err = s.beginWriteTx()
	if err != nil {
		t.Fatal(err)
	}
	freshMonthly := service.Entitlement{
		UserID:   "fresh",
		StartsAt: now,
		Cycle:    service.CyclePolicy{Mode: "monthly", Day: 1, Timezone: "UTC+8"},
	}
	if err := s.guardBudgetPolicyUpdateAt(tx, "entitlements", "fresh", freshMonthly, now, now); err != nil {
		tx.Rollback()
		t.Fatalf("expected fresh user first entitlement with monthly cycle to succeed: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteUserRejectsDependentRecordsAndAllowsStandalone(t *testing.T) {
	openFixture := func(t *testing.T) *Store {
		t.Helper()
		s, err := Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{92}, 32))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		if _, err := s.CreateUser(domain.User{ID: "u1", Name: "Alice", Enabled: true}); err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("standalone", func(t *testing.T) {
		s := openFixture(t)
		if err := s.Delete("users", "u1"); err != nil {
			t.Fatalf("standalone user delete failed: %v", err)
		}
		if err := s.Delete("users", "u1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound on second delete, got %v", err)
		}
	})

	cases := []struct {
		name string
		seed func(t *testing.T, s *Store)
	}{
		{
			name: "route",
			seed: func(t *testing.T, s *Store) {
				if _, err := s.CreateNode(domain.Node{ID: "n1", Name: "Node", Host: "127.0.0.1", Port: 1080, Protocol: "socks"}); err != nil {
					t.Fatal(err)
				}
				if err := s.PutRoute(domain.Route{ID: "r1", Name: "Route", Hops: []string{"n1"}, UserIDs: []string{"u1"}}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "account",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("accounts", "u1", Account{ID: "u1", Name: "Alice", Username: "alice", Role: "user"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "identity",
			seed: func(t *testing.T, s *Store) {
				if _, err := s.db.Exec(`INSERT INTO identities(username, account_id) VALUES('alice', 'u1')`); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "session",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("sessions", "s1", Session{ID: "s1", Digest: "s1", AccountID: "u1", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "entitlement",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("entitlements", "u1", service.Entitlement{UserID: "u1", Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "user-group",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("user-groups", "g1", service.Group{ID: "g1", Name: "G", ServiceID: "svc", MemberIDs: []string{"u1"}}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "admission-budget",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("admission-budgets", "l1", admissionBudget{LeaseID: "l1", AccountID: "u1", RouteID: "r1"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "entry-admission-lease",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("entry-admission-leases", "l1", admissionLease{ID: "l1", Binding: EntryAdmissionBinding{UserID: "u1", RouteID: "r1"}}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "entry-admission-binding",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("entry-admission-bindings", "b1", EntryAdmissionBinding{ID: "b1", UserID: "u1", RouteID: "r1"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "tenant-record",
			seed: func(t *testing.T, s *Store) {
				if err := s.TenantPut("u1", "outputs", "o1", map[string]string{"k": "v"}); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openFixture(t)
			tc.seed(t, s)
			err := s.Delete("users", "u1")
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("expected ErrConflict when %s depends on user, got %v", tc.name, err)
			}
			var u domain.User
			if err := s.Get("users", "u1", &u); err != nil {
				t.Fatalf("user should still exist after rejected delete: %v", err)
			}
		})
	}
}

func TestDeleteRouteRejectsDependentRecordsAndAllowsStandalone(t *testing.T) {
	openFixture := func(t *testing.T) *Store {
		t.Helper()
		s, err := Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{93}, 32))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		if _, err := s.CreateNode(domain.Node{ID: "n1", Name: "Node", Host: "127.0.0.1", Port: 1080, Protocol: "socks"}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutRoute(domain.Route{ID: "r1", Name: "Route", Hops: []string{"n1"}}); err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("standalone", func(t *testing.T) {
		s := openFixture(t)
		if err := s.Delete("routes", "r1"); err != nil {
			t.Fatalf("standalone route delete failed: %v", err)
		}
		if err := s.Delete("routes", "r1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound on second delete, got %v", err)
		}
	})

	cases := []struct {
		name string
		seed func(t *testing.T, s *Store)
	}{
		{
			name: "published-route",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("published-routes", "r1", domain.PublishedRoute{ID: "r1", Name: "PR"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "forwarding-path",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("forwarding-paths", "r1", domain.ForwardingPath{ID: "r1", Name: "FP"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "service-plan",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("services", "svc1", service.Plan{ID: "svc1", Name: "Plan", RouteIDs: []string{"r1"}}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "entitlement-override",
			seed: func(t *testing.T, s *Store) {
				routes := []string{"r1"}
				if err := s.Put("entitlements", "u1", service.Entitlement{UserID: "u1", RouteIDsOverride: &routes}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "rate",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("rates", "rate1", service.Rate{ID: "rate1", RouteID: "r1", Micros: service.RateScale}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "admission-budget",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("admission-budgets", "l1", admissionBudget{LeaseID: "l1", AccountID: "u1", RouteID: "r1"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "entry-admission-lease",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("entry-admission-leases", "l1", admissionLease{ID: "l1", Binding: EntryAdmissionBinding{UserID: "u1", RouteID: "r1"}}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "entry-admission-binding",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("entry-admission-bindings", "b1", EntryAdmissionBinding{ID: "b1", UserID: "u1", RouteID: "r1"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "meter-binding",
			seed: func(t *testing.T, s *Store) {
				if err := s.Put("meter-bindings", "mb1", MeterBinding{ID: "mb1", UserID: "u1", RouteID: "r1"}); err != nil {
					t.Fatal(err)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openFixture(t)
			tc.seed(t, s)
			err := s.Delete("routes", "r1")
			if !errors.Is(err, ErrConflict) {
				t.Fatalf("expected ErrConflict when %s references route, got %v", tc.name, err)
			}
			var r domain.Route
			if err := s.Get("routes", "r1", &r); err != nil {
				t.Fatalf("route should still exist after rejected delete: %v", err)
			}
		})
	}
}

func TestEnsureAdminMultiHandleBootstrapRaceHasSingleWinner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	key := bytes.Repeat([]byte{94}, 32)
	first, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	start := make(chan struct{})
	type result struct {
		user string
		err  error
	}
	results := make(chan result, 2)
	for _, item := range []struct {
		s    *Store
		user string
	}{
		{first, "admin1"},
		{second, "admin2"},
	} {
		go func(s *Store, user string) {
			<-start
			results <- result{user: user, err: s.EnsureAdmin(user, "StrongBootstrapPass!123")}
		}(item.s, item.user)
	}
	close(start)

	wins := 0
	var winner string
	for i := 0; i < 2; i++ {
		res := <-results
		if res.err == nil {
			wins++
			winner = res.user
		}
	}
	if wins != 1 {
		t.Fatalf("expected exactly 1 bootstrap winner, got %d", wins)
	}
	accounts, err := first.List("accounts")
	if err != nil || len(accounts) != 1 {
		t.Fatalf("expected exactly 1 account after race, got %d (%v)", len(accounts), err)
	}
	// Idempotent call for the winning username succeeds; another username is rejected.
	if err := second.EnsureAdmin(winner, "StrongBootstrapPass!123"); err != nil {
		t.Fatalf("expected idempotent EnsureAdmin for %s to succeed, got %v", winner, err)
	}
	other := "admin2"
	if winner == "admin2" {
		other = "admin1"
	}
	if err := first.EnsureAdmin(other, "StrongBootstrapPass!123"); err == nil {
		t.Fatalf("expected EnsureAdmin for non-winner %s to fail after bootstrap", other)
	}
}

func TestTenantMethodsValidateOwner(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{95}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, badOwner := range []string{"", "a/b", "/root", "tail/"} {
		var out map[string]string
		if err := s.TenantPut(badOwner, "items", "i1", map[string]string{"v": "1"}); err == nil {
			t.Fatalf("TenantPut accepted invalid owner %q", badOwner)
		}
		if err := s.TenantGet(badOwner, "items", "i1", &out); err == nil {
			t.Fatalf("TenantGet accepted invalid owner %q", badOwner)
		}
		if _, err := s.TenantList(badOwner, "items"); err == nil {
			t.Fatalf("TenantList accepted invalid owner %q", badOwner)
		}
		if err := s.TenantRemove(badOwner, "items", "i1"); err == nil {
			t.Fatalf("TenantRemove accepted invalid owner %q", badOwner)
		}
	}
}

func TestQuotaCoverageTracksEntitlementsAndUserGroups(t *testing.T) {
	if quotaSourceMutationKind("memberships") || quotaSourceMutationKind("group-memberships") {
		t.Fatal("nonexistent membership kinds must not be tracked")
	}
	if !quotaSourceMutationKind("entitlements") || !quotaSourceMutationKind("user-groups") {
		t.Fatal("entitlements and user-groups must be tracked by quotaSourceMutationKind")
	}

	s, now := quotaWindowFixture(t)
	if quotaCheckpoint(t, s, "account").Invalid {
		t.Fatal("expected valid baseline checkpoint")
	}
	if err := s.Put("user-groups", "g1", service.Group{ID: "g1", Name: "G", ServiceID: "plan", MemberIDs: []string{"account"}}); err != nil {
		t.Fatal(err)
	}
	if !quotaCheckpoint(t, s, "account").Invalid {
		t.Fatal("user-groups mutation did not invalidate member quota checkpoint")
	}

	// Re-establish valid checkpoint and verify entitlement mutation invalidates it.
	s2, _ := quotaWindowFixture(t)
	if err := s2.Put("entitlements", "account", service.Entitlement{UserID: "account", StartsAt: now, Cycle: service.CyclePolicy{Mode: "none", Timezone: "UTC+8"}}); err != nil {
		t.Fatal(err)
	}
	if !quotaCheckpoint(t, s2, "account").Invalid {
		t.Fatal("entitlements mutation did not invalidate account quota checkpoint")
	}
}
