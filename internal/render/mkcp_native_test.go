package render_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestXrayMKCPSettingsAndLoopbackTraffic(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedXray, render.ManagedXrayVersion)
	bridge := ir.Programs[0]
	bridge.Listener.Connection = domain.Connection{
		Protocol: "vless", Host: "127.0.0.1", Port: 19010, UUID: "00000000-0000-4000-8000-000000000001",
		Transport: &domain.TransportOptions{Type: "mkcp", MKCP: &domain.MKCPOptions{
			MTU: 1300, TTIMilliseconds: 30, CwndMultiplier: 2, MaxSendingWindow: 1 << 20,
		}},
	}
	setTestListenerPrincipal(&bridge, domain.PrincipalCredential{UUID: "00000000-0000-4000-8000-000000000001"})
	bridge.DefaultAction = domain.ActionRef{Kind: "direct"}
	bridge.Egress = nil

	importNode := func(t *testing.T, connection domain.Connection) domain.Connection {
		t.Helper()
		profile := domain.ClientProfileIR{Endpoints: []domain.ClientEndpoint{{ID: "node", Connection: connection}}}
		body := render.XrayNodeConfigs(profile, map[string]string{"node": "mKCP relay"})
		result, err := importer.Parse(importer.Request{
			Data: []byte(body), Format: "auto", SourceID: "test-source", OwnerID: "test-owner", SnapshotID: "test-snapshot",
		})
		if err != nil || !result.Complete || len(result.Snapshot.Endpoints) != 1 ||
			!reflect.DeepEqual(result.Snapshot.Endpoints[0].Connection, connection) {
			t.Fatalf("mKCP node subscription did not round-trip: %v", err)
		}
		return result.Snapshot.Endpoints[0].Connection
	}

	t.Run("explicit zero and historical target guard", func(t *testing.T) {
		portable := bridge
		transport := *bridge.Listener.Connection.Transport
		options := *transport.MKCP
		zero := 0
		options.UplinkMBps = &zero
		transport.MKCP = &options
		portable.Listener.Connection.Transport = &transport
		clientConnection := portable.Listener.Connection
		clientConnection.UUID = "00000000-0000-4000-8000-000000000001"
		importNode(t, clientConnection)
		check := ir
		check.Programs = []domain.ServerProgram{portable}
		artifacts, err := renderNativeServer(check)
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Inbounds []struct {
				StreamSettings struct {
					Network     string
					KCPSettings map[string]int
				}
			}
		}
		if err := json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil || len(config.Inbounds) != 1 {
			t.Fatalf("mKCP config: %v", err)
		}
		stream := config.Inbounds[0].StreamSettings
		if up, ok := stream.KCPSettings["uplinkCapacity"]; !ok || up != 0 || stream.Network != "mkcp" || len(stream.KCPSettings) != 5 {
			t.Fatal("mKCP settings not preserved")
		}
	})

	t.Run("native loopback", func(t *testing.T) {
		binary := nativeManagedServerTargets()[0].binary(t)
		var udpPort net.PacketConn
		var sharedTCP net.Listener
		var err error
		for range 100 {
			sharedTCP, err = net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			udpPort, err = net.ListenPacket("udp4", sharedTCP.Addr().String())
			if err == nil {
				break
			}
			_ = sharedTCP.Close()
			sharedTCP = nil
		}
		if udpPort == nil || sharedTCP == nil {
			t.Fatal("reserve matching mKCP TCP and UDP ports")
		}
		defer udpPort.Close()
		defer sharedTCP.Close()
		bridge.Instance.ID = "mkcp-bridge"
		bridge.Listener.InstanceID = bridge.Instance.ID
		bridge.Listener.Connection.Port = udpPort.LocalAddr().(*net.UDPAddr).Port
		bridge.DestinationPolicy = &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}
		sharedAddress := udpPort.LocalAddr().String()
		tcpPort, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer tcpPort.Close()

		entry := ir.Programs[0]
		entry.Instance.ID = "mkcp-connector"
		entry.Listener.InstanceID = entry.Instance.ID
		entry.Listener.ID = "mkcp-entry"
		entry.Listener.Connection = domain.Connection{Protocol: "socks", Host: "127.0.0.1", Port: tcpPort.Addr().(*net.TCPAddr).Port, Username: "fixture", Password: "fixture-only"}
		setTestListenerPrincipal(&entry, domain.PrincipalCredential{Username: "fixture", Password: "fixture-only"})
		clientConnection := bridge.Listener.Connection
		clientConnection.UUID = "00000000-0000-4000-8000-000000000001"
		entry.Egress = []domain.Connection{importNode(t, clientConnection)}
		direct := bridge
		direct.Instance.ID = "same-port-tcp-instance"
		direct.Listener.InstanceID = direct.Instance.ID
		direct.Listener.ID = "same-port-tcp"
		direct.Listener.Connection = entry.Listener.Connection
		direct.Listener.Connection.Port = bridge.Listener.Connection.Port
		direct.Listener.Connection.Username, direct.Listener.Connection.Password = "", ""
		setTestListenerPrincipal(&direct, domain.PrincipalCredential{Username: "fixture", Password: "fixture-only"})
		direct.DefaultAction = domain.ActionRef{Kind: "direct"}
		direct.DestinationPolicy = nil
		ir.Programs = []domain.ServerProgram{bridge, direct, entry}
		artifacts, err := renderNativeServer(ir)
		if err != nil {
			t.Fatal(err)
		}
		byProgram := map[string][]domain.Artifact{}
		for _, artifact := range artifacts {
			id, rel, _ := strings.Cut(artifact.Path, "/")
			byProgram[id] = append(byProgram[id], domain.Artifact{Path: rel, Content: artifact.Content})
		}
		_ = udpPort.Close()
		_ = sharedTCP.Close()
		_ = tcpPort.Close()
		startManagedServerProcess(t, binary, byProgram[bridge.Instance.ID], "")
		startManagedServerProcess(t, binary, byProgram[direct.Instance.ID], sharedAddress)
		startManagedServerProcess(t, binary, byProgram[entry.Instance.ID], tcpPort.Addr().String())
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte("mkcp-loopback"))
			w.(http.Flusher).Flush()
		}))
		defer origin.Close()
		for path, address := range map[string]string{"direct TCP": sharedAddress, "mKCP UDP": tcpPort.Addr().String()} {
			dial, err := proxy.SOCKS5("tcp", address, &proxy.Auth{User: "fixture", Password: "fixture-only"}, &net.Dialer{})
			if err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{DialContext: dial.(proxy.ContextDialer).DialContext, DisableKeepAlives: true}
			defer transport.CloseIdleConnections()
			response, err := (&http.Client{Transport: transport, Timeout: 5 * time.Second}).Get(origin.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, err := io.ReadAll(response.Body)
			if err != nil || string(body) != "mkcp-loopback" {
				t.Fatalf("%s loopback: %q %v", path, body, err)
			}
		}
	})
}
