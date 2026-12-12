package httpapi_test

import (
	"net/http"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
	"routeweaver/internal/store"
	"testing"
	"time"
)

func TestPrivateExternalFeedDoesNotConsumePlatformServiceEligibility(t *testing.T) {
	for _, condition := range []string{"exhausted", "expired"} {
		t.Run(condition, func(t *testing.T) {
			s, srv := makeServer(t)
			u := inviteClient(t, s, srv, "private-converter")
			code, _, raw := req(t, u.c, "POST", srv.URL+"/api/me/profiles", u.csrf, templateTestProfile("external", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}))
			if code != 200 {
				t.Fatal(raw)
			}
			code, output, raw := req(t, u.c, "POST", srv.URL+"/api/me/outputs", u.csrf, map[string]string{"id": "external", "name": "Private airport", "profileId": "external"})
			if code != 201 {
				t.Fatal(raw)
			}
			now := time.Now().UTC()
			expiry := now.Add(time.Hour)
			if condition == "expired" {
				expiry = now.Add(-time.Minute)
			}
			if err := s.Put("services", "limited", service.Plan{ID: "limited", Name: "Platform", QuotaBytes: 1}); err != nil {
				t.Fatal(err)
			}
			if err := s.Put("entitlements", u.id, service.Entitlement{UserID: u.id, ServiceID: "limited", StartsAt: now.Add(-time.Hour), ExpiresAt: &expiry, Cycle: service.CyclePolicy{Mode: "none"}}); err != nil {
				t.Fatal(err)
			}
			if condition == "exhausted" {
				if err := s.RecordMeter(store.MeterBatch{UserID: u.id, RouteID: "platform-route", MeterID: "fixture", Epoch: "fixture", Sequence: 1, RawBytes: 1, ObservedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			feed := srv.URL + output["feedPath"].(string)
			response, err := http.Get(feed)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 200 {
				t.Fatalf("private conversion incorrectly inherits platform%s: %d", condition, response.StatusCode)
			}
			if response.Header.Get("Subscription-Userinfo") != "" {
				t.Fatal("platform billing attached to private external airport feed")
			}
			// A platform-dependent output remains subject to service authorization.
			var saved httpapi.Output
			if err := s.TenantGet(u.id, "outputs", "external", &saved); err != nil {
				t.Fatal(err)
			}
			original := saved
			saved.PlatformDependencies = []httpapi.EntryDependency{{ID: "platform-entry", RouteID: "platform-route", CredentialVersion: "v1"}}
			if err := s.TenantPut(u.id, "outputs", "external", saved); err != nil {
				t.Fatal(err)
			}
			response, err = http.Get(feed)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 403 {
				t.Fatal("platform dependency bypassed eligibility")
			}
			if err := s.TenantPut(u.id, "outputs", "external", original); err != nil {
				t.Fatal(err)
			}
			var account store.Account
			if err := s.Get("accounts", u.id, &account); err != nil {
				t.Fatal(err)
			}
			account.Disabled = true
			if err := s.Put("accounts", u.id, account); err != nil {
				t.Fatal(err)
			}
			response, err = http.Get(feed)
			if err != nil {
				t.Fatal(err)
			}
			response.Body.Close()
			if response.StatusCode != 403 {
				t.Fatal("disabled account retained private feed access")
			}
			account.Disabled = false
			s.Put("accounts", u.id, account)
			otherID := "external-feed-batch-peer"
			if err := s.PutUser(domain.User{ID: otherID, Name: "Other user", Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if err := putTestEntitlement(s, service.Entitlement{UserID: otherID, StartsAt: now.Add(-time.Hour), Cycle: service.CyclePolicy{Mode: "none"}}); err != nil {
				t.Fatal(err)
			}
			pausePath := srv.URL + "/api/users/batch-service-pause"
			pause := map[string]any{"userIds": []string{u.id, otherID}, "paused": true}
			if code, _, _ := req(t, u.c, "POST", pausePath, u.csrf, pause); code != http.StatusForbidden {
				t.Fatalf("tenant pause returned %d", code)
			}
			admin := operatorClient()
			if code, _, _ := req(t, admin, "POST", pausePath, "", map[string]any{
				"userIds": []string{u.id, "missing-entitlement"}, "paused": true,
			}); code != http.StatusNotFound {
				t.Fatalf("missing authorization returned %d", code)
			}
			if current, err := s.EffectivePolicy(u.id, now); err != nil || current.Entitlement.Paused {
				t.Fatalf("failed batch changed first user's authorization: %v", err)
			}
			for _, paused := range []bool{true, false} {
				pause["paused"] = paused
				if code, _, raw := req(t, admin, "POST", pausePath, "", pause); code != http.StatusOK {
					t.Fatalf("batch pause failed: %d %s", code, raw)
				}
				policy, err := s.EffectivePolicy(u.id, now)
				if err != nil || policy.Entitlement.Paused != paused || policy.Entitlement.ExpiresAt == nil ||
					!policy.Entitlement.ExpiresAt.Equal(expiry) || (policy.Status == "paused") != paused {
					t.Fatalf("unexpected platform policy with pause=%t: %+v %v", paused, policy, err)
				}
				response, err := http.Get(feed)
				if err != nil {
					t.Fatal(err)
				}
				response.Body.Close()
				if response.StatusCode != http.StatusOK {
					t.Fatalf("batch platform pause changed private feed access: %d", response.StatusCode)
				}
			}
			for _, enabled := range []bool{false, true} {
				code, _, raw := req(t, operatorClient(), "POST", srv.URL+"/api/users/batch-enabled", "", map[string]any{
					"userIds": []string{otherID, u.id},
					"enabled": enabled,
				})
				if code != http.StatusOK {
					t.Fatalf("batch update failed: %d %s", code, raw)
				}
				response, err := http.Get(feed)
				if err != nil {
					t.Fatal(err)
				}
				response.Body.Close()
				want := http.StatusForbidden
				if enabled {
					want = http.StatusOK
				}
				if response.StatusCode != want {
					t.Fatalf("private feed after batch enabled=%t: got %d, want %d", enabled, response.StatusCode, want)
				}
			}
		})
	}
}
