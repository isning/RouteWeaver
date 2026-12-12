package httpapi

import (
	"testing"
	"time"

	"routeweaver/internal/service"
)

func TestSubscriptionUserinfoExplicitlyRepresentsUnlimitedExpiry(t *testing.T) {
	got := subscriptionUserinfo(Overview{QuotaBytes: 0, Usage: service.UsageTotals{WeightedBytes: 42}}, 0, 0, false)
	if got != "total=0; expire=0" {
		t.Fatalf("unlimited subscription metadata = %q", got)
	}

	expiresAt := time.Unix(1_800_000_000, 0).UTC()
	got = subscriptionUserinfo(Overview{QuotaBytes: 1024, Entitlement: service.Entitlement{ExpiresAt: &expiresAt}}, 12, 30, true)
	if got != "upload=12; download=30; total=1024; expire=1800000000" {
		t.Fatalf("expiring subscription metadata = %q", got)
	}
}
