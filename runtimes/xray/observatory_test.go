package managedxray

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/transport/internet/tagged"
	"routeweaver/internal/entrypolicy"
)

type denyingAdmission struct{}

func (denyingAdmission) Acquire(context.Context, entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	return entrypolicy.Lease{Reason: "denied"}, nil
}
func (denyingAdmission) Release(context.Context, string) error { return nil }

func observatoryTestDescriptor(allowCIDRs []string) entrypolicy.Descriptor {
	return entrypolicy.Descriptor{
		SchemaVersion:     entrypolicy.SchemaVersion,
		AdapterID:         AdapterID,
		RuntimeVersion:    Version,
		CoreVersion:       CoreVersion,
		DestinationPolicy: entrypolicy.DestinationPolicy{AllowCIDRs: allowCIDRs},
		Bindings: []entrypolicy.Binding{{
			SubjectID:         "subject-1",
			AccountID:         "account-1",
			RouteID:           "route-1",
			EntryID:           "entry-1",
			InboundTag:        "entry-1",
			CredentialVersion: "v1",
			PolicyRevision:    "rev-1",
			CycleID:           "cycle-1",
		}},
	}
}

func freeObservatoryPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestObservatoryProbeAuthorizationAndPolicy(t *testing.T) {
	for _, obsMode := range []string{"observatory", "burstObservatory"} {
		t.Run(obsMode, func(t *testing.T) {
			var probeHits, deniedProbeHits, wrongHits atomic.Int64
			probeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/denied-check" {
					deniedProbeHits.Add(1)
				} else {
					probeHits.Add(1)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer probeSrv.Close()
			u, err := url.Parse(probeSrv.URL)
			if err != nil {
				t.Fatal(err)
			}
			probePort, err := strconv.Atoi(u.Port())
			if err != nil {
				t.Fatal(err)
			}
			wrongSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				wrongHits.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer wrongSrv.Close()
			wu, _ := url.Parse(wrongSrv.URL)
			wrongPort, _ := strconv.Atoi(wu.Port())

			doc := map[string]any{
				"log": map[string]any{"loglevel": "none"},
				"inbounds": []any{map[string]any{
					"tag":      "entry-1",
					"listen":   "127.0.0.1",
					"port":     freeObservatoryPort(t),
					"protocol": "vless",
					"settings": map[string]any{
						"decryption": "none",
						"clients":    []any{map[string]any{"id": "00001111-2222-4333-8444-555555555555", "email": "subject-1"}},
					},
				}},
				"outbounds": []any{
					map[string]any{"tag": "exit-a", "protocol": "freedom"},
					map[string]any{"tag": "backup-b", "protocol": "freedom"},
				},
			}
			if obsMode == "observatory" {
				doc["observatory"] = map[string]any{
					"subjectSelector": []string{"exit-"},
					"probeUrl":        probeSrv.URL + "/health",
					"probeInterval":   "10m",
				}
			} else {
				doc["burstObservatory"] = map[string]any{
					"subjectSelector": []string{"exit-"},
					"pingConfig": map[string]any{
						"destination": probeSrv.URL + "/health",
						"interval":    "10m",
						"sampling":    2,
						"timeout":     "2s",
						"httpMethod":  "HEAD",
					},
				}
			}
			native, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}

			t.Run("denies_ungranted_loopback_destination_policy", func(t *testing.T) {
				r, err := New(native, observatoryTestDescriptor(nil), denyingAdmission{})
				if err != nil {
					t.Fatal(err)
				}
				if err := r.Start(); err != nil {
					t.Fatal(err)
				}
				defer r.Close()

				disp, ok := r.instance.GetFeature(routing.DispatcherType()).(routing.Dispatcher)
				if !ok || disp == nil {
					t.Fatal("missing dispatcher feature")
				}
				instCtx := context.WithValue(context.Background(), core.XrayKey(1), r.instance)
				dst := xnet.TCPDestination(xnet.ParseAddress("127.0.0.1"), xnet.Port(probePort))
				if conn, err := tagged.Dialer(instCtx, disp, dst, "exit-a"); err == nil {
					_ = conn.Close()
					t.Fatal("expected ungranted loopback probe to be rejected by destination policy")
				}
			})

			r, err := New(native, observatoryTestDescriptor([]string{"127.0.0.1/32"}), denyingAdmission{})
			if err != nil {
				t.Fatal(err)
			}
			if err := r.Start(); err != nil {
				t.Fatal(err)
			}
			defer r.Close()

			disp, ok := r.instance.GetFeature(routing.DispatcherType()).(routing.Dispatcher)
			if !ok || disp == nil {
				t.Fatal("missing dispatcher feature")
			}
			instCtx := context.WithValue(context.Background(), core.XrayKey(1), r.instance)

			allowedDst := xnet.TCPDestination(xnet.ParseAddress("127.0.0.1"), xnet.Port(probePort))
			conn, err := tagged.Dialer(instCtx, disp, allowedDst, "exit-a")
			if err != nil {
				t.Fatalf("authorized observatory probe was denied: %v", err)
			}
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := fmt.Fprintf(conn, "HEAD /health HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nConnection: close\r\n\r\n", probePort); err != nil {
				_ = conn.Close()
				t.Fatal(err)
			}
			buf := make([]byte, 64)
			if n, err := conn.Read(buf); n == 0 && err != nil {
				_ = conn.Close()
				t.Fatalf("expected HTTP probe response: %v", err)
			}
			_ = conn.Close()
			if probeHits.Load() < 1 {
				t.Fatal("authorized probe did not reach test endpoint")
			}

			assertDeniedDial := func(label string, dst xnet.Destination, tag string) {
				t.Helper()
				c, err := tagged.Dialer(instCtx, disp, dst, tag)
				if err == nil {
					_ = c.SetDeadline(time.Now().Add(time.Second))
					_, werr := fmt.Fprintf(c, "HEAD /denied-check HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nConnection: close\r\n\r\n", dst.Port)
					n, rerr := c.Read(make([]byte, 64))
					_ = c.Close()
					if werr == nil && rerr == nil && n > 0 {
						t.Fatalf("%s unexpectedly received payload (%d bytes)", label, n)
					}
				}
				if wrongHits.Load() != 0 || deniedProbeHits.Load() != 0 {
					t.Fatalf("%s unexpectedly reached target (wrong=%d deniedProbe=%d)", label, wrongHits.Load(), deniedProbeHits.Load())
				}
			}

			// Negative dispatch/unit checks: wrong port, wrong selector prefix, wrong tag, UDP, non-nil Inbound.
			wrongPortDst := xnet.TCPDestination(xnet.ParseAddress("127.0.0.1"), xnet.Port(wrongPort))
			assertDeniedDial("wrong port", wrongPortDst, "exit-a")
			assertDeniedDial("non-matching selector prefix", allowedDst, "backup-b")
			assertDeniedDial("unknown outbound tag", allowedDst, "missing-tag")

			udpDst := xnet.UDPDestination(xnet.ParseAddress("127.0.0.1"), xnet.Port(probePort))
			if r.isAuthorizedObservatoryProbe(session.SetForcedOutboundTagToContext(context.Background(), "exit-a"), udpDst) {
				t.Fatal("UDP destination must never be authorized as an observatory probe")
			}
			inCtx := session.SetForcedOutboundTagToContext(context.Background(), "exit-a")
			inCtx = session.ContextWithInbound(inCtx, &session.Inbound{Tag: "entry-1", User: &protocol.MemoryUser{Email: "subject-1"}})
			if r.isAuthorizedObservatoryProbe(inCtx, allowedDst) {
				t.Fatal("context with client InboundFromContext must never bypass admission")
			}
		})
	}
}
