package render_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestSingBoxSOCKS4OutboundVersions(t *testing.T) {
	for _, version := range []string{"4", "4a"} {
		t.Run(version, func(t *testing.T) {
			ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
			ir.Programs[0].Egress = []domain.Connection{{Protocol: "socks" + version, Host: "127.0.0.1", Port: 1080, Username: "fixture"}}
			artifacts, err := renderNativeServer(ir)
			if err != nil {
				t.Fatal(err)
			}
			var config struct {
				Outbounds []struct{ Type, Version, Network, Username string }
			}
			if err = json.Unmarshal([]byte(artifacts[0].Content), &config); err != nil {
				t.Fatal(err)
			}
			outbound := config.Outbounds[0]
			if outbound.Type != "socks" || outbound.Version != version || outbound.Network != "tcp" || outbound.Username != "fixture" {
				t.Fatal("SOCKS version or authentication changed during rendering")
			}
			t.Run("native parser", func(t *testing.T) {
				nativeManagedServerTargets()[1].checkArtifacts(t, artifacts)
			})
		})
	}
}

func TestNativeSingBoxSOCKS4ShareLinkRoundTrip(t *testing.T) {
	if !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",sing-box,") {
		t.Skip("requires explicit sing-box process opt-in")
	}
	target := nativeProtocolTargets()[1]
	for _, protocol := range []string{"socks4", "socks4a"} {
		t.Run(target.Version+"/"+protocol, func(t *testing.T) {
			testNativeSingBoxSOCKS4ShareLink(t, target, protocol)
		})
	}
}

func testNativeSingBoxSOCKS4ShareLink(t *testing.T, target nativeTarget, protocol string) {
	t.Helper()
	binaryPath := target.binary(t)
	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	host := "192.0.2.19"
	if protocol == "socks4a" {
		host = "socks4a.example.test"
	}
	upstreamResult := make(chan error, 1)
	go func() {
		conn, err := upstream.Accept()
		if err != nil {
			upstreamResult <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		upstreamResult <- serveSOCKS4ShareFixture(conn, protocol, host)
	}()

	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer reservation.Close()
	profile := clientProfile()
	profile.Endpoints = profile.Endpoints[:1]
	endpoint := &profile.Endpoints[0]
	endpoint.Connection = domain.Connection{
		Protocol: protocol, Host: "127.0.0.1", Port: upstream.Addr().(*net.TCPAddr).Port, Username: "fixture-user",
	}
	links := render.ClientShareLinks(profile, map[string]string{endpoint.ID: "SOCKS fixture"})
	imported, err := importer.Parse(importer.Request{OwnerID: profile.OwnerID, SourceID: "synthetic", SnapshotID: "test",
		Format: "uri-list", Data: []byte(links)})
	if err != nil || !imported.Complete || len(imported.Snapshot.Endpoints) != 1 {
		t.Fatalf("import generated share link: %v", err)
	}
	endpoint.Connection = imported.Snapshot.Endpoints[0].Connection
	profile.Groups, profile.Rules = nil, nil
	profile.DefaultAction = domain.ActionRef{Kind: "endpoint", Ref: endpoint.ID}
	profile.Runtime.MixedPort = reservation.Addr().(*net.TCPAddr).Port
	result, err := render.DefaultClients().Render(profile, render.Target{AdapterID: "sing-box", Version: target.Version}, render.FullConfig)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(result.Artifacts[0].Content), 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	address := reservation.Addr().String()
	reservation.Close()
	cmd := exec.CommandContext(ctx, binaryPath, "run", "-c", path)
	logPath := filepath.Join(filepath.Dir(path), "core.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	defer func() {
		cancel()
		<-done
		if t.Failed() {
			logs, _ := os.ReadFile(logPath)
			t.Log(string(logs))
		}
	}()
	for {
		conn, err := net.DialTimeout("tcp4", address, 50*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		select {
		case <-done:
			logs, _ := os.ReadFile(logPath)
			if strings.Contains(string(logs), "netlink") && strings.Contains(string(logs), "operation not permitted") {
				t.Skip("host denies stock sing-box netlink startup")
			}
			t.Fatal("sing-box client exited before opening its mixed listener")
		case <-ctx.Done():
			t.Fatal("sing-box client did not open its mixed listener")
		case <-time.After(20 * time.Millisecond):
		}
	}

	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: address})}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get("http://" + host + ":18080/")
	if err != nil {
		select {
		case fixtureErr := <-upstreamResult:
			t.Fatalf("HTTP flow failed: %v, upstream: %v", err, fixtureErr)
		default:
			t.Fatal(err)
		}
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != http.StatusOK || string(body) != "roundtrip" {
		t.Fatalf("HTTP response: %d %q %v", response.StatusCode, body, err)
	}
	if err := <-upstreamResult; err != nil {
		t.Fatal(err)
	}
}

func serveSOCKS4ShareFixture(conn net.Conn, protocol, host string) error {
	reader := bufio.NewReader(conn)
	var header [8]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return err
	}
	user, err := reader.ReadString(0)
	if err != nil {
		return err
	}
	if header[0] != 4 || header[1] != 1 || binary.BigEndian.Uint16(header[2:4]) != 18080 || user != "fixture-user\x00" {
		return fmt.Errorf("unexpected SOCKS4 command or user ID")
	}
	if protocol == "socks4a" {
		domain, err := reader.ReadString(0)
		if err != nil || header[4] != 0 || header[5] != 0 || header[6] != 0 || header[7] == 0 || domain != host+"\x00" {
			return fmt.Errorf("SOCKS4a did not pass the destination hostname: %q %v", domain, err)
		}
	} else if net.IP(header[4:]).String() != host {
		return fmt.Errorf("SOCKS4 did not pass the destination IPv4 address")
	}
	if _, err := conn.Write([]byte{0, 90, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}
	request, err := http.ReadRequest(reader)
	if err != nil {
		return err
	}
	defer request.Body.Close()
	_, err = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 9\r\nConnection: close\r\n\r\nroundtrip")
	return err
}
