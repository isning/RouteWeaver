package httpapi_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/service"
)

func TestCopyMultiListenerDeploymentToNewCore(t *testing.T) {
	for _, target := range []render.Target{
		{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
		{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion},
	} {
		t.Run(target.AdapterID, func(t *testing.T) {
			t.Run("direct", func(t *testing.T) { testCopyMultiListenerDeployment(t, target, false, false, false) })
			t.Run("rebound_upstream", func(t *testing.T) { testCopyMultiListenerDeployment(t, target, false, true, false) })
		})
	}
}

func TestNativeCopiedMultiListenerDeployment(t *testing.T) {
	selected := "," + os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS") + ","
	ran := false
	for _, item := range []struct {
		core   string
		envVar string
		target render.Target
	}{
		{"xray", "ROUTEWEAVER_MANAGED_XRAY_BIN", render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}},
		{"sing-box", "ROUTEWEAVER_MANAGED_SINGBOX_BIN", render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}},
	} {
		if os.Getenv(item.envVar) != "" && strings.Contains(selected, ","+item.core+",") {
			ran = true
			t.Run(item.core, func(t *testing.T) {
				t.Run("direct", func(t *testing.T) { testCopyMultiListenerDeployment(t, item.target, true, false, false) })
				t.Run("system_services", func(t *testing.T) { testCopyMultiListenerDeployment(t, item.target, true, false, true) })
			})
		}
	}
	if !ran {
		t.Skip("requires explicit managed binary and native process selection")
	}
}

func TestNativeCopiedManagedMultiListenerDeployment(t *testing.T) {
	if os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN") == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit managed Xray process opt-in")
	}
	testCopyMultiListenerDeployment(t, render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, true, false, false)
}

func testCopyMultiListenerDeployment(t *testing.T, core render.Target, native, rebind, systemServices bool) {
	t.Helper()
	if native && rebind {
		t.Skip("published account routes require a managed direct exit; copied upstream rebinding is covered by the API copy tests")
	}
	s, srv := makeServer(t)
	admin := operatorClient()
	source := domain.CoreInstance{ID: "source-core", HostID: "source-host", AdapterID: core.AdapterID, Version: core.Version}
	var priorClock, replacementClock *net.UDPConn
	clockRequests := make(chan bool, 1)
	if native && !rebind && core.AdapterID == render.ServerAdapterManagedSingBox {
		for i, address := range []string{"127.0.0.2", "127.0.0.1"} {
			socket, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP(address)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { socket.Close() })
			if i == 0 {
				priorClock = socket
				bind := socket.LocalAddr().(*net.UDPAddr)
				source.NTP = domain.CoreNTPOptions{Server: bind.IP.String(), Port: bind.Port, IntervalSeconds: 60}
			} else {
				replacementClock = socket
			}
		}
		go func() {
			var request, reply [48]byte
			n, peer, err := replacementClock.ReadFromUDP(request[:])
			if err != nil || n != len(request) || request[0]&7 != 3 {
				clockRequests <- false
				return
			}
			reply[0], reply[1] = request[0]&0x38|4, 2
			copy(reply[24:32], request[40:48])
			now := time.Now()
			seconds := uint32(now.Unix() + 2208988800)
			fraction := uint32((uint64(now.Nanosecond()) << 32) / uint64(time.Second))
			for _, offset := range []int{16, 32, 40} {
				binary.BigEndian.PutUint32(reply[offset:offset+4], seconds)
				binary.BigEndian.PutUint32(reply[offset+4:offset+8], fraction)
			}
			_, err = replacementClock.WriteToUDP(reply[:], peer)
			clockRequests <- err == nil
		}()
	}
	var sourceDNSFixture, targetDNSFixture *clientDNSFixture
	if native && !rebind && (core.AdapterID == render.ServerAdapterManagedSingBox || core.AdapterID == render.ServerAdapterManagedXray) {
		sourceDNSFixture = newClientDNSFixtureAt(t, "127.0.0.2")
		targetDNSFixture = newClientDNSFixture(t)
		oldAddress := sourceDNSFixture.conn.LocalAddr().(*net.UDPAddr)
		source.DNSUpstream = domain.CoreDNSUpstream{Address: oldAddress.IP.String(), Port: oldAddress.Port, Transport: "udp"}
		if core.AdapterID == render.ServerAdapterManagedXray {
			source.DNSUpstream.AddressFamily = "ipv4"
		}
	}
	if !native && !rebind && core.AdapterID == render.ServerAdapterManagedSingBox {
		source.DNSUpstream = domain.CoreDNSUpstream{
			Address: "192.0.2.53", Port: 8443, Transport: "https", ServerName: "resolver.example", Path: "/private-dns",
		}
		source.NTP = domain.CoreNTPOptions{Server: "time.example.test", Port: 10123, IntervalSeconds: 60}
	}
	if !native && !rebind && core.AdapterID == render.ServerAdapterManagedXray {
		source.DNSUpstream = domain.CoreDNSUpstream{Address: "192.0.2.53", Port: 5353, Transport: "tcp"}
		source.DNSClientSubnet = "192.0.2.0/24"
		source.DNSCacheRefresh = domain.CoreDNSCacheRefresh{Enabled: true, StaleSeconds: 30}
	}
	for _, id := range []string{"source-host", "target-host"} {
		if err := s.Put("hosts", id, domain.Host{ID: id, Name: id, Address: "127.0.0.1"}); err != nil {
			t.Fatal(err)
		}
	}
	draft := httpapi.ServerDeployment{ID: "source", Name: "Two listeners", IR: domain.ServerDeploymentIR{ID: "source", SchemaVersion: "1.0", TopologyRevision: "source-r1"}}
	for index, id := range []string{"listener-a", "listener-b"} {
		program := domain.ServerProgram{
			Instance: source,
			Listener: domain.ManagedEndpoint{ID: id, InstanceID: source.ID, Name: id,
				Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: 17000 + index}},
		}
		program.Listener.Authentication = "principals"
		if core.AdapterID == render.ServerAdapterManagedXray || core.AdapterID == render.ServerAdapterManagedSingBox {
			program.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
			if systemServices {
				program.DestinationPolicy.AllowCIDRs = append(program.DestinationPolicy.AllowCIDRs, "::1/128")
			}
		}
		draft.IR.Programs = append(draft.IR.Programs, program)
	}
	var echo net.Listener
	var fallbackTLS *tls.Config
	var fallbackUnix net.Listener

	remapInterface := rebind && core.AdapterID == render.ServerAdapterManagedSingBox
	targetInterface, targetIP := "ens5", "192.0.2.11"
	if remapInterface && native {
		targetInterface, targetIP = copiedTestNetworkInterface(t)
	}
	var socks []*deliverySOCKS
	if native && rebind {
		var err error
		echo, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { echo.Close() })
		go func() {
			for {
				conn, err := echo.Accept()
				if err != nil {
					return
				}
				_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
				payload := make([]byte, len("copied-upstream"))
				if _, err := io.ReadFull(conn, payload); err == nil {
					_, _ = conn.Write(payload)
				}
				conn.Close()
			}
		}()
		for i := range 3 {
			bindIP := "127.0.0.1"
			if i == 2 && remapInterface {
				bindIP = targetIP
			}
			socks = append(socks, newDeliverySOCKSAt(t, echo.Addr().String(), bindIP))
		}
	}
	if rebind {
		connection := domain.Connection{Protocol: "socks", Host: "old.example.test", Port: 1080}
		if native {
			connection.Host, connection.Port = "127.0.0.1", socks[0].listener.Addr().(*net.TCPAddr).Port
		}
		draft.IR.Programs[0].Egress = []domain.Connection{connection}
		draft.IR.Programs[1].Connectors = []domain.ServerConnector{{ID: "upstream", Connection: connection}}
		draft.IR.Programs[1].DefaultAction = domain.ActionRef{Kind: "forward", Ref: "upstream"}
		if core.AdapterID == render.ServerAdapterManagedSingBox && !(native && rebind) {
			program := &draft.IR.Programs[1]
			program.Listener.Connection.Protocol = "trojan"
			program.TLS, fallbackTLS = publishedSyntheticTLS(t)
			fallbackTLS.NextProtos = []string{"http/1.1"}
			program.Listener.Connection.TLS = &domain.TLSOptions{Enabled: true, ServerName: "tls-entry.example", ALPN: []string{"http/1.1"}}
			program.Listener.FallbackPort = 8080
			program.Listener.Fallbacks = []domain.ListenerFallback{{ALPN: "http/1.1", Port: 8081}}
		}
	}

	if remapInterface {
		draft.IR.Programs[1].Listener.Connection.Host = "192.0.2.10"
		draft.IR.Programs[1].Listener.ListenInterface = "rw-source0"
		connector := &draft.IR.Programs[1].Connectors[0]
		connector.BindInterface = "rw-source0"
		connector.SourceAddress = "192.0.2.10"
		connector.Connection.Host = "192.0.2.50"
	}

	const originalUUID = "00000000-0000-4000-8000-000000000099"
	if !rebind {
		draft.IR.Programs[0].Principals = []domain.ServerPrincipal{{
			SubjectID: "source-subject", AccountID: "source-account", RouteID: "source-route",
			CredentialVersion: "source-v1", Credential: domain.PrincipalCredential{UUID: originalUUID},
			Action: domain.ActionRef{Kind: "direct"}, PolicyRevision: "source-policy", CycleID: "source-cycle",
		}}
	}
	if err := s.Put("server-deployments", draft.ID, draft); err != nil {
		t.Fatal(err)
	}
	api := srv.URL + "/api/server-deployments/"
	opened := openServerDraft(t, admin, api+draft.ID)
	if !rebind {
		if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", map[string]any{
			"id": "same-core-copy", "revisionToken": opened["revisionToken"],
		}); code != 409 {
			t.Fatalf("copy containing principals onto the same listeners returned %d", code)
		}
	}
	ports := map[string]int{"listener-a": 18080, "listener-b": 18080}
	payload := map[string]any{"id": "new-draft", "revisionToken": opened["revisionToken"], "target": map[string]any{"hostId": "target-host", "listenerPorts": ports, "listenerAddresses": map[string]string{"listener-b": "127.0.0.1"}}}
	if rebind {
		if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 {
			t.Fatalf("unreviewed upstream returned %d", code)
		}
		next := []deploymentCopyTestAddress{{"new.example.test", 2080}, {"new.example.test", 2080}}
		if native {
			for i := range next {
				next[i] = deploymentCopyTestAddress{"127.0.0.1", socks[i+1].listener.Addr().(*net.TCPAddr).Port}
			}
		}
		second := map[string]any{"connectors": map[string]any{"upstream": next[1]}}
		if remapInterface {
			destination := "192.0.2.51"
			if native {
				destination = targetIP
			}
			second["connectors"] = map[string]any{"upstream": map[string]any{
				"host": destination, "port": next[1].Port,
			}}
		}
		payload["target"].(map[string]any)["upstreams"] = map[string]any{
			"listener-a": map[string]any{"egress": []any{next[0]}},
			"listener-b": second,
		}
		if fallbackTLS != nil {
			if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 {
				t.Fatalf("unreviewed fallback returned %d", code)
			}
			second["defaultFallback"] = deploymentCopyTestAddress{"127.0.0.3", 9080}
			second["fallbacks"] = []deploymentCopyTestAddress{{"127.0.0.4", 9081}}
			if native {
				second["defaultFallback"] = deploymentCopyTestAddress{"127.0.0.1", ports["listener-a"]}
				second["fallbacks"] = []deploymentCopyTestAddress{{fallbackUnix.Addr().String(), 0}}
			}
		}
	}

	if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 {
		t.Fatalf("overlapping ports returned %d", code)
	}
	secondBind := "127.0.0.2"
	ports["listener-b"] = 18081
	if native {
		secondBind = "127.0.0.1"
		ports["listener-a"] = publishedFreePort(t)
		if rebind {
			secondBind = "127.0.0.2"
			ports["listener-b"] = ports["listener-a"]
		} else {
			ports["listener-b"] = publishedFreePort(t)
		}
	}
	if native && fallbackTLS != nil {
		upstreams := payload["target"].(map[string]any)["upstreams"].(map[string]any)
		upstreams["listener-b"].(map[string]any)["defaultFallback"] = deploymentCopyTestAddress{"127.0.0.1", ports["listener-a"]}
	}
	if remapInterface {
		secondBind = targetIP
	}

	if remapInterface && !native {
		addresses := payload["target"].(map[string]any)["listenerAddresses"].(map[string]string)
		delete(addresses, "listener-b")
		code, body, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload)
		if code != 422 || !strings.Contains(fmt.Sprint(body["detail"]), "填写目标服务器的监听 IP") {
			t.Fatalf("copy reused a source-specific IP without confirmation: %d %v", code, body)
		}
	}
	payload["target"].(map[string]any)["listenerAddresses"].(map[string]string)["listener-b"] = secondBind
	if remapInterface {
		bindings := payload["target"].(map[string]any)["upstreams"].(map[string]any)["listener-b"].(map[string]any)["connectors"].(map[string]any)["upstream"].(map[string]any)
		code, body, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload)
		if code != 422 || !strings.Contains(fmt.Sprint(body["detail"]), "确认目标网卡绑定") {
			t.Fatalf("copy with an unassigned connector interface returned %d: %v", code, body)
		}
		bindings["bindInterface"] = targetInterface
		code, body, _ = req(t, admin, "POST", api+draft.ID+"/copy", "", payload)
		if code != 422 || !strings.Contains(fmt.Sprint(body["detail"]), "确认目标源 IP 地址") {
			t.Fatalf("copy with an unassigned connector source IP returned %d: %v", code, body)
		}
		bindings["sourceAddress"] = targetIP
		code, body, _ = req(t, admin, "POST", api+draft.ID+"/copy", "", payload)
		if code != 422 || !strings.Contains(fmt.Sprint(body["detail"]), "填写目标服务器的网卡名称") {
			t.Fatalf("copy with an unassigned interface returned %d: %v", code, body)
		}
		payload["target"].(map[string]any)["listenerInterfaces"] = map[string]string{"listener-b": targetInterface}
	}

	if !native && !rebind {
		target := payload["target"].(map[string]any)
		addresses := target["listenerAddresses"].(map[string]string)
		addresses["unknown-listener"] = "127.0.0.2"
		if code, body, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 ||
			!strings.Contains(fmt.Sprint(body["detail"]), "监听 unknown-listener 不属于源配置") {
			t.Fatalf("unknown listener address did not fail validation: %d %v", code, body)
		}
		delete(addresses, "unknown-listener")
		target["upstreams"] = map[string]any{"unknown-listener": map[string]any{}}
		if code, body, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 ||
			!strings.Contains(fmt.Sprint(body["detail"]), "监听 unknown-listener 不属于源配置") {
			t.Fatalf("unknown listener upstream did not fail validation: %d %v", code, body)
		}
		delete(target, "upstreams")
		occupied := domain.CoreInstance{ID: "occupied-core", HostID: "target-host", AdapterID: render.ServerAdapterManagedSingBox,
			Version: render.ManagedSingBoxVersion}
		if err := s.Put("core-instances", occupied.ID, occupied); err != nil {
			t.Fatal(err)
		}
		listener := domain.ManagedEndpoint{ID: "occupied-listener", InstanceID: occupied.ID, Name: "Existing listener",
			Connection: domain.Connection{Protocol: "vless", Host: "0.0.0.0", Port: 18080}}
		if err := s.Put("managed-endpoints", listener.ID, listener); err != nil {
			t.Fatal(err)
		}
		if code, body, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 409 ||
			!strings.Contains(fmt.Sprint(body["detail"]), "「listener-a」的端口 18080 已被目标服务器上的「Existing listener」使用") {
			t.Fatalf("binding overlapping existing wildcard returned %d: %v", code, body)
		}
		ports["listener-a"] = 18082
	}
	expectedDNS := source.DNSUpstream
	if expectedDNS.Address != "" && !systemServices {
		target := payload["target"].(map[string]any)
		target["dnsUpstream"] = map[string]any{"host": "resolver.example", "port": 443}
		if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 {
			t.Fatalf("invalid DNS upstream IP returned %d", code)
		}
		if targetDNSFixture != nil {
			newAddress := targetDNSFixture.conn.LocalAddr().(*net.UDPAddr)
			expectedDNS.Address, expectedDNS.Port = newAddress.IP.String(), newAddress.Port
		} else {
			expectedDNS.Address, expectedDNS.Port = "198.51.100.53", 5443
		}
		target["dnsUpstream"] = map[string]any{"host": expectedDNS.Address, "port": expectedDNS.Port}
	}
	expectedNTP := source.NTP
	if replacementClock != nil && !systemServices {
		target := payload["target"].(map[string]any)
		target["ntpUpstream"] = map[string]any{"host": "", "port": 0}
		if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", payload); code != 422 {
			t.Fatalf("empty NTP upstream returned %d", code)
		}
		bind := replacementClock.LocalAddr().(*net.UDPAddr)
		expectedNTP.Server, expectedNTP.Port = bind.IP.String(), bind.Port
		target["ntpUpstream"] = map[string]any{"host": expectedNTP.Server, "port": expectedNTP.Port}
	}
	if systemServices {
		target := payload["target"].(map[string]any)
		target["useSystemDNS"] = true
		expectedDNS = domain.CoreDNSUpstream{}
		if source.NTP.Server != "" {
			target["useSystemTime"] = true
			expectedNTP = domain.CoreNTPOptions{}
		}
	}
	code, result, raw := req(t, admin, "POST", api+draft.ID+"/copy", "", payload)
	if code != 201 || result["status"] != "draft" {
		t.Fatalf("copy returned %d: %s", code, raw)
	}
	var saved httpapi.ServerDeployment
	if err := s.Get("server-deployments", "new-draft", &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.IR.Programs) != 2 {
		t.Fatal("copy did not retain both listeners")
	}
	if remapInterface && (saved.IR.Programs[0].Listener.ListenInterface != "" ||
		saved.IR.Programs[1].Listener.ListenInterface != targetInterface) {
		t.Fatal("copy did not preserve listener-specific target interface binding")
	}

	if remapInterface {
		connector := saved.IR.Programs[1].Connectors[0]
		if connector.BindInterface != targetInterface || connector.SourceAddress != targetIP {
			t.Fatal("copy did not preserve connector dial bindings")
		}
	}
	instance := saved.IR.Programs[0].Instance
	if instance.ID == source.ID || instance.HostID != "target-host" || instance.DNSUpstream != expectedDNS || instance.NTP != expectedNTP || !reflect.DeepEqual(instance, saved.IR.Programs[1].Instance) {
		t.Fatal("copied listeners do not share one new core on target host")
	}
	for index, program := range saved.IR.Programs {
		listener := program.Listener
		if len(program.Principals) != 0 {
			t.Fatal("copy inherited source principals")
		}
		if listener.ID == draft.IR.Programs[index].Listener.ID || listener.Connection.Port != ports[draft.IR.Programs[index].Listener.ID] {
			t.Fatal("listener identity or port was not changed")
		}
		if index == 1 && listener.Connection.Host != secondBind {
			t.Fatal("listener address override was not preserved")
		}
		var inventory domain.ManagedEndpoint
		if err := s.Get("managed-endpoints", listener.ID, &inventory); err != nil || inventory.InstanceID != instance.ID {
			t.Fatalf("copied listener is not registered: %v", err)
		}
	}
	if !rebind {
		var original httpapi.ServerDeployment
		if err := s.Get("server-deployments", draft.ID, &original); err != nil {
			t.Fatal(err)
		}
		if principals := original.IR.Programs[0].Principals; len(principals) != 1 || principals[0].Credential.UUID != originalUUID {
			t.Fatal("copy changed the source credential")
		}
	}
	if rebind {
		for i, conn := range []domain.Connection{saved.IR.Programs[0].Egress[0], saved.IR.Programs[1].Connectors[0].Connection} {
			wantHost := "new.example.test"
			if i == 1 && remapInterface {
				wantHost = "192.0.2.51"
			}
			if !native && (conn.Host != wantHost || conn.Port != 2080) {
				t.Fatal("copy did not rebind upstream")
			}
		}
		if saved.IR.Programs[1].DefaultAction != draft.IR.Programs[1].DefaultAction {
			t.Fatal("copy changed the selected connector")
		}
	}

	if rebind && !native && fallbackTLS != nil {
		listener := saved.IR.Programs[1].Listener
		if listener.FallbackPort != 9080 || listener.FallbackHost != "127.0.0.3" ||
			len(listener.Fallbacks) != 1 || listener.Fallbacks[0] != (domain.ListenerFallback{ALPN: "http/1.1", Host: "127.0.0.4", Port: 9081}) {
			t.Fatal("copy did not rebind fallback destinations and preserve matching rules")
		}
	}

	checked := requireServerValidation(t, admin, api+"new-draft", result["revisionToken"].(string))
	if checked["valid"] != false {
		t.Fatalf("copied draft validation before issuing credentials = %v, wanted false; diagnostics=%v", checked["valid"], checked["diagnostics"])
	}
	if !native {
		if !rebind && source.DNSUpstream.Address != "" {
			target := map[string]any{
				"hostId": "target-host", "listenerPorts": map[string]int{"listener-a": 18182, "listener-b": 18181},
				"useSystemDNS": true, "useSystemTime": source.NTP.Server != "",
			}
			systemCopy := map[string]any{"id": "system-copy", "revisionToken": opened["revisionToken"], "target": target}
			target["dnsUpstream"] = deploymentCopyTestAddress{Host: "198.51.100.53"}
			if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", systemCopy); code != 422 {
				t.Fatalf("conflicting DNS options returned %d", code)
			}
			delete(target, "dnsUpstream")
			if source.NTP.Server != "" {
				target["ntpUpstream"] = deploymentCopyTestAddress{Host: "time.example.test"}
				if code, _, _ := req(t, admin, "POST", api+draft.ID+"/copy", "", systemCopy); code != 422 {
					t.Fatalf("conflicting time options returned %d", code)
				}
				delete(target, "ntpUpstream")
			}
			if code, _, raw := req(t, admin, "POST", api+draft.ID+"/copy", "", systemCopy); code != 201 {
				t.Fatalf("copy with system services returned %d: %s", code, raw)
			}
			var systemDraft httpapi.ServerDeployment
			if err := s.Get("server-deployments", "system-copy", &systemDraft); err != nil {
				t.Fatal(err)
			}
			for _, program := range systemDraft.IR.Programs {
				instance := program.Instance
				if instance.DNSUpstream != (domain.CoreDNSUpstream{}) || instance.NTP != (domain.CoreNTPOptions{}) ||
					instance.DNSClientSubnet != "" || instance.DNSCacheDisabled || instance.DNSCacheRefresh.Enabled {
					t.Fatal("system settings copy retained settings for the source upstreams")
				}
			}
		}
		return
	}
	post := func(path string, body any) map[string]any {
		t.Helper()
		code, out, raw := req(t, admin, "POST", srv.URL+"/api/"+path, "", body)
		if code != 200 && code != 201 {
			t.Fatalf("POST %s returned %d: %s", path, code, raw)
		}
		return out
	}
	var entries []any
	var accountID string
	if rebind {
		// Published account routes terminate at managed direct egress. This
		// deployment-copy scenario instead verifies rebound upstream behavior
		// with open SOCKS listeners and no fabricated account grants.
	} else {
		account := inviteClient(t, s, srv, "copy-user")
		lineIDs := []string{"copied-line-a", "copied-line-b"}
		for index, program := range saved.IR.Programs {
			listener := program.Listener
			post("published-routes", map[string]any{"id": lineIDs[index], "name": listener.Name,
				"deploymentId": saved.ID, "endpointIds": []string{listener.ID},
				"publicHost": listener.Connection.Host, "publicPort": listener.Connection.Port})
		}
		plan := service.Plan{ID: "copy-plan", Name: "Copy plan", RouteIDs: lineIDs, Cycle: service.CyclePolicy{Mode: "none"}}
		post("services", plan)
		if code, _, _ := req(t, admin, "PUT", srv.URL+"/api/users/"+account.id+"/entitlement", "", service.Entitlement{ServiceID: plan.ID, Cycle: plan.Cycle}); code != 200 {
			t.Fatalf("assign copied lines: HTTP %d", code)
		}
		batch := post("published-routes/"+lineIDs[0]+"/principals/batch", map[string]any{
			"requestId": "copied-credentials", "accountIds": []string{account.id}, "routeIds": lineIDs[1:],
		})
		entries = batch["entries"].([]any)
		accountID = account.id
		if len(entries) != 2 {
			t.Fatal("expected two credentials for the copied listeners")
		}
	}
	enrollment := post("agent/enrollments", map[string]any{"nodeId": instance.HostID, "instanceId": instance.ID, "expiresAt": time.Now().Add(time.Hour)})
	var scope agent.Scope
	scopeJSON, _ := json.Marshal(enrollment["scope"])
	if err := json.Unmarshal(scopeJSON, &scope); err != nil {
		t.Fatal(err)
	}
	transport, err := agent.NewHTTPTransport(agent.HTTPTransportOptions{
		BaseURL: srv.URL, Scope: scope, Token: enrollment["token"].(string), RequestTimeout: time.Second, MaxAttempts: 1, Backoff: time.Millisecond, AllowLoopbackHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(transport.Close)
	opened = openServerDraft(t, admin, api+saved.ID)
	checked = requireServerValidation(t, admin, api+saved.ID, opened["revisionToken"].(string))
	if checked["valid"] != true {
		t.Fatalf("copied draft with fixture credentials failed validation: %v", checked["diagnostics"])
	}
	post("server-deployments/"+saved.ID+"/publish", map[string]any{"operationId": "publish-copy", "leaseSeconds": 300, "accessAllowed": true, "quotaCertain": true, "expectedFingerprint": checked["fingerprint"]})
	desired, err := transport.ReceiveDesired(context.Background(), scope, 0)
	if err != nil || desired == nil || desired.InstanceID != instance.ID {
		t.Fatalf("copied target did not receive deployment: %v", err)
	}
	state := runPublishedNativeTarget(t, *desired, transport)
	if err := transport.ReportObservation(context.Background(), scope, state); err != nil {
		t.Fatal(err)
	}
	if replacementClock != nil && !systemServices {
		select {
		case valid := <-clockRequests:
			if !valid {
				t.Fatal("replacement NTP server did not receive a valid query")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("copied instance did not contact replacement NTP server")
		}
		_ = priorClock.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
		var packet [48]byte
		if _, _, err := priorClock.ReadFromUDP(packet[:]); err == nil {
			t.Fatal("copied instance contacted source NTP server")
		}
	}
	if rebind {
		echoPort := echo.Addr().(*net.TCPAddr).Port
		for index := range saved.IR.Programs {
			listener := saved.IR.Programs[index].Listener.Connection
			address := net.JoinHostPort(listener.Host, fmt.Sprint(listener.Port))
			assertCopiedSOCKSOpen(t, address, echoPort)
			if socks[index+1].accepted.Load() != 1 || socks[0].connections.Load() != 0 ||
				(index == 0 && socks[2].connections.Load() != 0) {
				t.Fatalf("listener %d did not use its specific rebound upstream", index)
			}
		}
		if remapInterface {
			found := false
			for _, event := range socks[2].diagnostics() {
				if strings.HasPrefix(event, "connected "+targetIP+":") {
					found = true
					break
				}
			}
			if !found {
				t.Fatal("copied outbound did not dial from the selected IP")
			}
		}
		return
	}
	for index, item := range entries {
		if index > 0 {
			awaitPublishedBudgetsClosed(t, admin, srv.URL, instance.ID)
		}
		entry := item.(map[string]any)
		entryID := entry["entryId"].(string)
		code, response, _ := req(t, admin, "GET", srv.URL+"/api/users/"+accountID+"/entries/"+entryID+"/reveal", "", nil)
		if code != 200 {
			t.Fatalf("copied entry %d not effective: HTTP %d", index, code)
		}
		uuid := response["connection"].(map[string]any)["uuid"].(string)
		provePublishedPrincipalTraffic(t, saved.IR.Programs[index].Listener.Connection.Port, uuid, nil)
		if systemServices || targetDNSFixture != nil {
			port, stopEcho := startPublishedPauseEcho(t)
			if systemServices {
				_, stopEchoIPv6 := startPublishedPauseEchoAt(t, net.JoinHostPort("::1", fmt.Sprint(port)))
				t.Cleanup(stopEchoIPv6)
			}
			listener := saved.IR.Programs[index].Listener.Connection
			listenerAddress := net.JoinHostPort(listener.Host, fmt.Sprint(listener.Port))
			domain := strings.TrimSuffix(resolvedClientDomain, ".")
			if systemServices {
				domain = "localhost"
			}
			target := append([]byte{2, byte(len(domain))}, domain...)
			conn, err := openPublishedStreamTo(listenerAddress, port, target, uuid, "copy-dns-echo", nil)
			if conn != nil {
				conn.Close()
			}
			stopEcho()
			if err != nil {
				t.Fatalf("copied listener %d could not forward to the DNS-resolved origin: %v", index, err)
			}
		}
		checkPublishedPrincipalTraffic(t, saved.IR.Programs[index].Listener.Connection.Port, originalUUID, nil, false)
		checkPublishedPrincipalTraffic(t, saved.IR.Programs[1-index].Listener.Connection.Port, uuid, nil, false)
	}
	if !systemServices && targetDNSFixture != nil &&
		(targetDNSFixture.positive.Load() == 0 || sourceDNSFixture.positive.Load() != 0) {
		t.Fatal("copied core did not use only the replacement DNS upstream")
	}
	if systemServices {
		if sourceDNSFixture.queries.Load() != 0 {
			t.Fatal("copied core contacted the source DNS upstream when using system DNS")
		}
		if priorClock != nil {
			_ = priorClock.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
			var packet [48]byte
			if _, _, err := priorClock.ReadFromUDP(packet[:]); err == nil {
				t.Fatal("copied core contacted the source NTP upstream when using system time")
			}
		}
	}

}

type deploymentCopyTestAddress struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

func copiedFallbackHTTP(t *testing.T, network, address, body string) net.Listener {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	})}
	t.Cleanup(func() { server.Close(); listener.Close() })
	go server.Serve(listener)
	return listener
}

func assertCopiedFallbackHTTP(t *testing.T, address string, config *tls.Config, path, expected string) {
	t.Helper()
	conn, err := dialPublishedAddress(address, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: tls-entry.example\r\nConnection: close\r\n\r\n", path); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != 200 || string(body) != expected {
		t.Fatalf("fallback for %s returned HTTP %d and body %q: %v", path, response.StatusCode, body, err)
	}
}

func assertCopiedConnect(t *testing.T, address string, config *tls.Config, targetPort int, authenticated bool) {
	t.Helper()
	conn, err := dialPublishedAddress(address, config)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	target := fmt.Sprintf("127.0.0.1:%d", targetPort)
	authorization := ""
	if authenticated {
		authorization = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("fixture:copy-test")) + "\r\n"
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n%s\r\n", target, target, authorization); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if !authenticated {
		if response.StatusCode != http.StatusProxyAuthRequired {
			t.Fatalf("unauthenticated CONNECT returned HTTP %d", response.StatusCode)
		}
		return
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authenticated CONNECT returned HTTP %d", response.StatusCode)
	}
	const payload = "copied-upstream"
	if _, err := io.WriteString(conn, payload); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, buffer); err != nil || string(buffer) != payload {
		t.Fatalf("CONNECT did not relay the echo: %q, %v", buffer, err)
	}
}

func assertCopiedSOCKSOpen(t *testing.T, address string, targetPort int) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	method := make([]byte, 2)
	if _, err := io.ReadFull(conn, method); err != nil || !reflect.DeepEqual(method, []byte{5, 0}) {
		t.Fatalf("open SOCKS negotiation returned %v: %v", method, err)
	}
	request := []byte{5, 1, 0, 1, 127, 0, 0, 1, 0, 0}
	binary.BigEndian.PutUint16(request[8:], uint16(targetPort))
	if _, err := conn.Write(request); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 10)
	if _, err := io.ReadFull(conn, response); err != nil || response[0] != 5 || response[1] != 0 {
		t.Fatalf("open SOCKS CONNECT returned %v: %v", response, err)
	}
	reader := bufio.NewReader(conn)
	const payload = "copied-upstream"
	if _, err := io.WriteString(conn, payload); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, buffer); err != nil || string(buffer) != payload {
		t.Fatalf("open CONNECT did not relay the echo: %q, %v", buffer, err)
	}
}

func copiedTestNetworkInterface(t *testing.T) (string, string) {
	t.Helper()
	interfaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range interfaces {
		if device.Flags&net.FlagLoopback != 0 || device.Flags&net.FlagUp == 0 {
			continue
		}
		addresses, err := device.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.To4() != nil && ip.IsGlobalUnicast() {
				return device.Name, ip.String()
			}
		}
	}
	t.Skip("a local non-loopback IPv4 interface is required")
	return "", ""
}
