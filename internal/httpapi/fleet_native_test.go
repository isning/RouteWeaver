package httpapi_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

// Real loopback CP→scoped desired→native supervisor→HTTP-through-SOCKS traffic.
// This intentionally does not imply browser acceptance or real VPS execution.
func TestNativeFleetConfigureStopStartAndRollback(t *testing.T) {
	t.Run("single listeners", func(t *testing.T) {
		testNativeFleetConfigureStopStartAndRollback(t, "xray", "ROUTEWEAVER_MANAGED_XRAY_BIN", render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, false)
	})
	t.Run("multiple listeners on one instance", func(t *testing.T) {
		testNativeFleetConfigureStopStartAndRollback(t, "xray", "ROUTEWEAVER_MANAGED_XRAY_BIN", render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, true)
	})
}

func TestNativeManagedFleetRollbackPreservesMultiListenerCredentials(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("explicit managed runtime and Xray process opt-in required")
	}
	testFleetRollbackRefreshesCredentials(t, true, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, true)
}

func TestNativeSingBoxFleetMultiListenerLifecycle(t *testing.T) {
	testNativeFleetConfigureStopStartAndRollback(t, "sing-box", "ROUTEWEAVER_MANAGED_SINGBOX_BIN", render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, true)
}

func testNativeFleetConfigureStopStartAndRollback(t *testing.T, engine, envVar string, target render.Target, multi bool) {
	binaryPath := os.Getenv(envVar)
	if binaryPath == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ","+engine+",") {
		t.Skip("explicit pinned process opt-in required for " + engine)
	}
	s, srv := makeServer(t)
	f := fleetFixtureForTarget(t, s, srv, target)
	f.in.Stages = nil
	var deployment httpapi.ServerDeployment
	if e := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); e != nil {
		t.Fatal(e)
	}
	for i := range deployment.IR.Programs {
		program := &deployment.IR.Programs[i]
		program.Listener.Connection.Port = publishedFreePort(t)
		program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
		f.updateEndpoint(t, program.Listener)
	}
	if multi {
		second := deployment.IR.Programs[0]
		second.Listener.ID = "fleet-a-second"
		if engine == "sing-box" {
			second.Listener.Connection.Protocol = "mixed"
		}
		second.Principals = nil
		second.Listener.Connection.Port = publishedFreePort(t)
		f.post(t, "managed-endpoints", second.Listener, 200)
		deployment.IR.Programs = append(deployment.IR.Programs, second)
		// The endpoint-create payload mirrors the UI copy: a fresh endpoint
		// identity on the destination core, a chosen port, and new credentials.
		crossHost := second
		crossHost.Instance = deployment.IR.Programs[1].Instance
		crossHost.Listener.InstanceID = crossHost.Instance.ID
		crossHost.Listener.ID = "fleet-b-copy"
		crossHost.Listener.Connection.Port = publishedFreePort(t)
		crossHost.Principals = nil
		f.post(t, "managed-endpoints", crossHost.Listener, 200)
		deployment.IR.Programs = append(deployment.IR.Programs, crossHost)
	}
	f.saveDeployment(t, deployment)
	if multi {
		for _, program := range deployment.IR.Programs {
			if program.Listener.ID != "fleet-a-second" && program.Listener.ID != "fleet-b-copy" {
				continue
			}
			accountID := "account-fleet-a"
			if program.Listener.ID == "fleet-b-copy" {
				accountID = "account-fleet-b"
			}
			routeID := "route-" + program.Listener.ID
			f.post(t, "published-routes", map[string]any{
				"id": routeID, "name": program.Listener.Name, "deploymentId": deployment.ID,
				"endpointIds": []string{program.Listener.ID}, "publicHost": program.Listener.Connection.Host,
				"publicPort": program.Listener.Connection.Port,
			}, 200)
			planID := "plan-" + strings.TrimPrefix(accountID, "account-")
			var plan service.Plan
			if err := f.s.Get("services", planID, &plan); err != nil {
				t.Fatal(err)
			}
			plan.RouteIDs = append(plan.RouteIDs, routeID)
			if err := f.s.Put("services", planID, plan); err != nil {
				t.Fatal(err)
			}
			f.post(t, "published-routes/"+routeID+"/principals", map[string]any{
				"accountId": accountID, "entryId": program.Listener.ID, "credentialVersion": "native-multi-v1",
			}, 201)
		}
		var issued httpapi.ServerDeployment
		if err := f.s.Get("server-deployments", deployment.ID, &issued); err != nil {
			t.Fatal(err)
		}
		deployment = issued
	}
	runtimes := map[string]*agent.Reconciler{}
	for _, program := range deployment.IR.Programs {
		instance := program.Instance.ID
		if runtimes[instance] != nil {
			continue
		}
		root := filepath.Join(t.TempDir(), "private-runtime")
		if e := os.MkdirAll(root, 0700); e != nil {
			t.Fatal(e)
		}
		binary := filepath.Join(root, engine+"-pinned")
		content, e := os.ReadFile(binaryPath)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(binary, content, 0700); e != nil {
			t.Fatal(e)
		}
		checker, e := agent.NewNativeChecker(program.Instance.AdapterID, program.Instance.Version, binary, 5*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		supervisor, e := agent.NewProcessSupervisor(checker, agent.SupervisorOptions{AllowLocalProcess: true, StartupGrace: 100 * time.Millisecond, StopTimeout: time.Second})
		if e != nil {
			t.Fatal(e)
		}
		var enrollment httpapi.Enrollment
		f.s.Get("instance-enrollments", instance, &enrollment)
		reconciler, e := agent.Open(root, enrollment.Scope, agent.NewRegistry(supervisor), agent.Options{MaxLease: time.Hour})
		if e != nil {
			t.Fatal(e)
		}
		broker, e := agent.StartAdmissionBroker(root, f.transports[instance])
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { broker.Close() })
		runtimes[instance] = reconciler
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, e := reconciler.StopOwned(ctx); e != nil {
				t.Error(e)
			}
			reconciler.Close()
		})
	}
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "fleet-native-roundtrip") }))
	defer origin.Close()
	var tlsOrigin *httptest.Server
	if multi {
		tlsOrigin = httptest.NewTLSServer(origin.Config.Handler)
		defer tlsOrigin.Close()
	}
	configuredListeners := append([]domain.ServerProgram(nil), deployment.IR.Programs...)
	checkPublishedListeners := func(removed string) {
		t.Helper()
		for _, instance := range f.in.TargetIDs {
			var desired controlprotocol.Desired
			if err := f.s.Get("agent-desired", instance, &desired); err != nil {
				t.Fatal(err)
			}
			var manifest domain.PublishedManifest
			if err := f.s.Get("published-manifests", desired.RevisionID, &manifest); err != nil {
				t.Fatal(err)
			}
			want := map[string]domain.ServerProgram{}
			for _, program := range configuredListeners {
				if program.Instance.ID == instance && program.Listener.ID != removed {
					want[program.Listener.ID] = program
				}
			}
			for _, snapshot := range manifest.ListenerManifests() {
				listener := snapshot.Program.Listener
				program, exists := want[listener.ID]
				if !exists || listener.Connection.Port != program.Listener.Connection.Port || len(snapshot.Program.Principals) != len(program.Principals) {
					t.Fatalf("unexpected published listener %s on port %d for %s (principals %d, want %d)", listener.ID, listener.Connection.Port, instance, len(snapshot.Program.Principals), len(program.Principals))
				}
				delete(want, listener.ID)
			}
			if len(want) != 0 {
				t.Fatalf("missing published listeners for %s: %v", instance, want)
			}
		}
	}
	traffic := func(want bool, rejectedListener, removedListener string) {
		t.Helper()
		for _, p := range configuredListeners {
			connection := p.Listener.Connection
			credential := p.Principals[0].Credential
			proxy, _ := url.Parse(fmt.Sprintf("socks5://%s@127.0.0.1:%d", url.UserPassword(credential.Username, credential.Password), connection.Port))
			transport := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
			client := &http.Client{Transport: transport, Timeout: time.Second}
			response, e := client.Get(origin.URL)
			if !want || p.Listener.ID == rejectedListener || p.Listener.ID == removedListener {
				if e == nil {
					response.Body.Close()
					t.Fatalf("listener %s forwarded traffic that should be restricted", p.Listener.ID)
				}
				if p.Listener.ID == rejectedListener {
					address := fmt.Sprintf("127.0.0.1:%d", connection.Port)
					socket, err := net.DialTimeout("tcp", address, time.Second)
					if err != nil {
						t.Fatalf("listener %s stopped accepting connections after a routing-only change: %v", p.Listener.ID, err)
					}
					socket.Close()
				}
				if p.Listener.ID == removedListener {
					socket, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", connection.Port), time.Second)
					if err == nil {
						socket.Close()
						t.Fatalf("removed listener %s still accepts TCP connections", p.Listener.ID)
					}
				}
				continue
			}
			if e != nil {
				t.Fatalf("native route unavailable on listener %s: %v", p.Listener.ID, e)
			}
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()
			transport.CloseIdleConnections()
			if string(body) != "fleet-native-roundtrip" {
				t.Fatal("native data path mismatch")
			}
			if connection.Protocol == "mixed" {
				proxy.Scheme = "http"
				connect := tlsOrigin.Client().Transport.(*http.Transport).Clone()
				connect.Proxy = http.ProxyURL(proxy)
				connect.DisableKeepAlives = true
				tlsClient := &http.Client{Transport: connect, Timeout: time.Second}
				response, err := tlsClient.Get(tlsOrigin.URL)
				connect.CloseIdleConnections()
				if err != nil {
					t.Fatalf("Mixed listener %s rejected authenticated HTTP CONNECT: %v", p.Listener.ID, err)
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || string(body) != "fleet-native-roundtrip" {
					t.Fatalf("Mixed listener %s did not carry the CONNECT tunnel: %v", p.Listener.ID, err)
				}
				proxy.Scheme = "socks5"
			}
			if multi {
				for _, peer := range configuredListeners {
					if peer.Instance.ID != p.Instance.ID || peer.Listener.ID == p.Listener.ID {
						continue
					}
					wrong := peer.Principals[0].Credential
					proxy.User = url.UserPassword(wrong.Username, wrong.Password)
					unexpected, err := client.Get(origin.URL)
					if err == nil {
						unexpected.Body.Close()
						t.Fatal("credentials crossed listener boundaries")
					}
				}
			}
		}
	}
	execute := func() string {
		t.Helper()
		id := f.create(t)
		f.post(t, "admin/fleet-batches/"+id+"/execute", map[string]any{"stage": 0, "requestId": "execute"}, 200)
		for _, instance := range f.in.TargetIDs {
			var enrollment httpapi.Enrollment
			f.s.Get("instance-enrollments", instance, &enrollment)
			desired, e := f.transports[instance].ReceiveDesired(context.Background(), enrollment.Scope, 0)
			if e != nil || desired == nil {
				t.Fatal("no desired", e)
			}
			state, e := runtimes[instance].Submit(context.Background(), *desired)
			if f.in.Action == "stop" {
				if state.Code != "policy_restricted" {
					t.Fatalf("owned stop not observed: %+v %v", state, e)
				}
			} else if e != nil || state.Phase != agent.ObservedConformant {
				t.Fatalf("native apply: %+v %v", state, e)
			}
			// Even locally completed work is pending at the CP until a scoped report.
			if f.job(t, id).Status == "succeeded" {
				t.Fatal("unreported local effect claimed remotely")
			}
			if e = f.transports[instance].ReportObservation(context.Background(), enrollment.Scope, state); e != nil {
				t.Fatal(e)
			}
		}
		if job := f.job(t, id); job.Status != "succeeded" {
			t.Fatalf("exact native observations not reflected: %+v", job)
		}
		return id
	}
	traffic(false, "", "")
	f.in.Action = "configure"
	original := execute()
	if multi {
		checkPublishedListeners("")
	}
	traffic(true, "", "")
	f.in.Action = "stop"
	execute()
	traffic(false, "", "")
	f.in.Action = "start"
	execute()
	traffic(true, "", "")
	// Applying a reject config changes actual forwarding, then a new rollback
	// generation restores the reviewed historic config, not an old operation.
	rejectedListener := ""
	if multi {
		rejectedListener = "fleet-a-second"
	}
	for i := range deployment.IR.Programs {
		program := &deployment.IR.Programs[i]
		if !multi || program.Listener.ID == rejectedListener {
			program.Rules = append(program.Rules, domain.PolicyRule{
				ID: "reject-test-tcp", Match: domain.MatchExpression{Op: "network", Value: "tcp"},
				Action: domain.ActionRef{Kind: "reject"},
			})
		}
	}
	deployment.IR.TopologyRevision = "reject-config"
	f.saveDeployment(t, deployment)
	f.in.Action = "configure"
	execute()
	traffic(multi, rejectedListener, "")
	var before controlprotocol.Desired
	f.s.Get("agent-desired", f.in.TargetIDs[0], &before)
	f.in.Action = "rollback"
	f.in.SourceBatchID = original
	rolled := execute()
	traffic(true, "", "")
	job := f.job(t, rolled)
	if job.Targets[0].Attempts[0].Identity.Generation <= before.Generation {
		t.Fatal("rollback replayed an old generation")
	}
	if multi {
		deployment.IR.Programs = nil
		for _, program := range configuredListeners {
			if program.Listener.ID != rejectedListener {
				deployment.IR.Programs = append(deployment.IR.Programs, program)
			}
		}
		deployment.IR.TopologyRevision = "removed-listener"
		f.saveDeployment(t, deployment)
		f.in.Action = "configure"
		f.in.SourceBatchID = ""
		execute()
		traffic(true, "", rejectedListener)
		checkPublishedListeners(rejectedListener)
		f.in.Action = "rollback"
		f.in.SourceBatchID = original
		execute()
		checkPublishedListeners("")
		traffic(true, "", "")
	}
}
