package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func TestPrivateSubscriptionOutputHonorsFutureCycleAnchor(t *testing.T) {
	s, srv := makeServer(t)
	owner := inviteClient(t, s, srv, "future-anchor-feed")
	profile := templateTestProfile("future-anchor-feed-profile", render.Target{AdapterID: "mihomo", Version: render.MihomoVersion})
	profile.Mode = render.NodesOnly
	if status, _, raw := req(t, owner.c, http.MethodPost, srv.URL+"/api/me/profiles", owner.csrf, profile); status != http.StatusOK {
		t.Fatalf("save profile: %d %s", status, raw)
	}
	status, output, raw := req(t, owner.c, http.MethodPost, srv.URL+"/api/me/outputs", owner.csrf,
		map[string]any{"id": "future-anchor-feed", "name": "Private feed", "profileId": profile.ID})
	if status != http.StatusCreated {
		t.Fatalf("publish output: %d %s", status, raw)
	}
	feedURL := srv.URL + output["feedPath"].(string)

	anchor := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	cycle := service.CyclePolicy{Mode: "monthly", Day: anchor.In(service.DefaultLocation).Day(), Anchor: anchor, Timezone: "UTC+8"}
	if err := putTestEntitlement(s, service.Entitlement{UserID: owner.id, StartsAt: anchor.Add(-time.Hour), Cycle: cycle}); err != nil {
		t.Fatal(err)
	}
	if status, _, raw = req(t, http.DefaultClient, http.MethodGet, feedURL, "", nil); status != http.StatusForbidden {
		t.Fatalf("private subscription was delivered before its authorization anchor: %d %s", status, raw)
	}

	activeAnchor := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	cycle.Anchor = activeAnchor
	cycle.Day = activeAnchor.In(service.DefaultLocation).Day()
	if err := putTestEntitlement(s, service.Entitlement{UserID: owner.id, StartsAt: activeAnchor, Cycle: cycle}); err != nil {
		t.Fatal(err)
	}
	if status, _, raw = req(t, http.DefaultClient, http.MethodGet, feedURL, "", nil); status != http.StatusOK {
		t.Fatalf("active private subscription was not delivered: %d %s", status, raw)
	}
}
