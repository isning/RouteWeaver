package importer

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseNativeEnforcesEndpointAndCombinedLimits(t *testing.T) {
	// 10001 endpoints alone should fail with ErrInput.
	endpointsOnly := `{"outbounds":[],"endpoints":[` + strings.Repeat(`{"type":"tailscale","tag":"t"},`, 10000) + `{"type":"tailscale","tag":"t"}]}`
	if _, _, err := parseNative([]byte(endpointsOnly), "sing-box"); !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInput for >10000 endpoints, got %v", err)
	}

	// 6000 outbounds + 4001 endpoints = 10001 combined should fail with ErrInput.
	outboundsPart := strings.Repeat(`{"type":"direct","tag":"d"},`, 5999) + `{"type":"direct","tag":"d"}`
	endpointsPart := strings.Repeat(`{"type":"tailscale","tag":"t"},`, 4000) + `{"type":"tailscale","tag":"t"}`
	combined := `{"outbounds":[` + outboundsPart + `],"endpoints":[` + endpointsPart + `]}`
	if _, _, err := parseNative([]byte(combined), "sing-box"); !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInput for combined outbounds+endpoints > 10000, got %v", err)
	}
}

func TestParseSingBoxProfileDNSServersValidation(t *testing.T) {
	// Absent servers or empty array remains non-error.
	for _, raw := range []string{`{}`, `{"servers":[]}`} {
		intent, ok, _, err := parseSingBoxProfileDNS(json.RawMessage(raw), "prof-1")
		if err != nil || intent != nil || ok {
			t.Fatalf("for %s expected (nil, false, nil), got (%v, %v, %v)", raw, intent, ok, err)
		}
	}

	// Non-array or null servers must return ErrInput.
	for _, raw := range []string{`{"servers":"invalid"}`, `{"servers":{}}`, `{"servers":123}`, `{"servers":null}`} {
		if _, _, _, err := parseSingBoxProfileDNS(json.RawMessage(raw), "prof-1"); !errors.Is(err, ErrInput) {
			t.Fatalf("for %s expected ErrInput, got %v", raw, err)
		}
	}

	// >10000 servers must return ErrInput.
	tooMany := `{"servers":[` + strings.Repeat(`{"type":"udp","tag":"u","server":"1.1.1.1"},`, 10000) + `{"type":"udp","tag":"u2","server":"1.1.1.1"}]}`
	if _, _, _, err := parseSingBoxProfileDNS(json.RawMessage(tooMany), "prof-1"); !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInput for >10000 DNS servers, got %v", err)
	}
}
