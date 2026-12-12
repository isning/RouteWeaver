package httpapi

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestP1P2Fixes_ValidNetworkTarget(t *testing.T) {
	for _, bad := range []string{
		"100.64.0.1",
		"100.127.255.254",
		"::ffff:100.64.0.1",
		"2606:4700:4700::1111%eth0",
		"fe80::1%eth0",
		"127.0.0.1",
		"10.0.0.1",
	} {
		if validNetworkTarget(bad) {
			t.Errorf("validNetworkTarget(%q) = true, want false", bad)
		}
	}
	for _, good := range []string{
		"1.1.1.1",
		"2606:4700:4700::1111",
		"edge.example.com",
	} {
		if !validNetworkTarget(good) {
			t.Errorf("validNetworkTarget(%q) = false, want true", good)
		}
	}
}

func TestP1P2Fixes_ValidLogoSVG(t *testing.T) {
	valid := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><path d="M0 0" fill="url(#grad1)"/></svg>`)
	if !validLogoSVG(valid) {
		t.Fatal("expected valid fragment url(#grad1) to pass")
	}
	for _, attr := range []string{
		`URL(https://evil.example/x)`,
		`url(#a) url(https://evil.example/x)`,
		`url(#a b)`,
		`url(#a(b))`,
		`url(#)`,
		`URL(#grad1) `,
	} {
		if attr == `URL(#grad1) ` {
			// Trimmed uppercase URL(#grad1) is a single valid fragment reference.
			svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><path d="M0 0" fill="` + attr + `"/></svg>`)
			if !validLogoSVG(svg) {
				t.Errorf("expected %q to pass", attr)
			}
			continue
		}
		svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><path d="M0 0" fill="` + attr + `"/></svg>`)
		if validLogoSVG(svg) {
			t.Errorf("validLogoSVG accepted unsafe fill %q", attr)
		}
	}
}

func TestP1P2Fixes_ErrorMappingHidesInternalErrors(t *testing.T) {
	secretErr := errors.New("sqlite: disk I/O error at /var/lib/secret.db")

	rec := httptest.NewRecorder()
	nodeObservationError(rec, secretErr)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret.db") {
		t.Fatalf("nodeObservationError leaked internal error: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	notificationError(rec, secretErr)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret.db") {
		t.Fatalf("notificationError leaked internal error: %d %s", rec.Code, rec.Body.String())
	}
}
