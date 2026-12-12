package httpapi

import (
	"net/http"
	"routeweaver/internal/ipmeta"
	"routeweaver/internal/render"
	"testing"
)

func TestIPMetadataOptionalBoundedAndLocal(t *testing.T) {
	h := &server{}
	out := h.ipMetadata([]string{"81.2.69.142"})
	if out.Available || len(out.Items) != 0 {
		t.Fatalf("unconfigured: %+v", out)
	}
	db, err := ipmeta.Open("../ipmeta/testdata/GeoIP2-Country-Test.mmdb", "")
	if err != nil {
		t.Fatal(err)
	}
	h.opts.IPMetadata = db
	out = h.ipMetadata([]string{"81.2.69.142", "127.0.0.1", "invalid"})
	if !out.Available || len(out.Items) != 2 || out.Items[0].CountryCode != "GB" || out.Items[1].Status != "non-public" {
		t.Fatalf("lookup: %+v", out)
	}
	addresses := make([]string, 101)
	for i := range addresses {
		addresses[i] = "81.2.69.142"
	}
	out = h.ipMetadata(addresses)
	if !out.Truncated || len(out.Items) != 100 {
		t.Fatalf("bound: %+v", out)
	}
}

func TestIPMetadataAdminStatusAndRefreshAuthorization(t *testing.T) {
	s := subscriptionTestStore(t)
	db, err := ipmeta.Open("../ipmeta/testdata/GeoIP2-Country-Test.mmdb", "")
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{AdminToken: subscriptionTestAdmin, IPMetadata: db}
	router := NewWithOptions(s, render.Default(), opts)
	const path = "/api/admin/ip-metadata"
	code, status := subscriptionRequest(t, router, http.MethodGet, path, nil, true)
	if code != 200 || status["available"] != true || status["refreshAvailable"] != false || len(status["sources"].([]any)) != 1 {
		t.Fatalf("local metadata status: %d %#v", code, status)
	}
	if code, _ := subscriptionRequest(t, router, http.MethodPost, path+"/refresh", nil, true); code != 409 {
		t.Fatalf("manual refresh accepted for local files: %d", code)
	}

	refreshes := 0
	opts.RequestIPMetadataRefresh = func() { refreshes++ }
	router = NewWithOptions(s, render.Default(), opts)
	if code, _ := subscriptionRequest(t, router, http.MethodPost, path+"/refresh", nil, false); code != 401 || refreshes != 0 {
		t.Fatalf("unauthenticated refresh started: %d", code)
	}
	if code, state := subscriptionRequest(t, router, http.MethodPost, path+"/refresh", nil, true); code != 202 || state["status"] != "queued" || refreshes != 1 {
		t.Fatalf("manual refresh was not scheduled: %d", code)
	}
}
