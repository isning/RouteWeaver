package render_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"routeweaver/internal/privateipc"
	"routeweaver/internal/render"
)

type nativeTarget struct {
	render.Target
	kind, env string
}

func nativeManagedServerTargets() []nativeTarget {
	return []nativeTarget{
		{render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}, "managed-xray", "ROUTEWEAVER_MANAGED_XRAY_BIN"},
		{render.Target{AdapterID: render.ServerAdapterManagedSingBox, Version: render.ManagedSingBoxVersion}, "managed-sing-box", "ROUTEWEAVER_MANAGED_SINGBOX_BIN"},
	}
}

func nativeClientXrayTarget() nativeTarget {
	return nativeTarget{render.Target{AdapterID: "xray", Version: render.HistoricalClientXrayVersion}, "xray", "ROUTEWEAVER_XRAY_BIN"}
}

func nativeProtocolTargets() []nativeTarget {
	return append([]nativeTarget{
		{render.Target{AdapterID: "mihomo", Version: render.MihomoVersion}, "mihomo", "ROUTEWEAVER_MIHOMO_BIN"},
		{render.Target{AdapterID: "sing-box", Version: render.SingBoxVersion}, "sing-box", "ROUTEWEAVER_SINGBOX_BIN"},
	}, nativeManagedServerTargets()...)
}

func (target nativeTarget) isManaged() bool {
	return target.kind == "managed-xray" || target.kind == "managed-sing-box"
}

func (target nativeTarget) binary(t *testing.T) string {
	t.Helper()
	path := os.Getenv(target.env)
	if path == "" {
		t.Skip("native validator not requested: " + target.env + " is unset")
	}
	args := []string{"version"}
	if target.kind == "mihomo" {
		args = []string{"-v"}
	}
	out, err := exec.Command(path, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("native binary %s version failed: %v\n%s", path, err, out)
	}
	versionText := string(out)
	switch target.kind {
	case "managed-xray":
		want := "RouteWeaver managed-xray " + target.Version + " Xray " + render.ManagedXrayCoreVersion
		if strings.TrimSpace(versionText) != want {
			t.Fatalf("managed Xray version mismatch: got %q want %q", strings.TrimSpace(versionText), want)
		}
	case "managed-sing-box":
		want := "RouteWeaver managed-sing-box " + target.Version + " sing-box " + render.ManagedSingBoxCoreVersion
		if strings.TrimSpace(versionText) != want {
			t.Fatalf("managed sing-box version mismatch: got %q want %q", strings.TrimSpace(versionText), want)
		}
	default:
		if !strings.Contains(versionText, target.Version) {
			t.Fatalf("native version mismatch for %s: got %q want %q", target.AdapterID, strings.TrimSpace(versionText), target.Version)
		}
	}
	return path
}

func writeNativeArtifacts(t *testing.T, dir string, artifacts []domain.Artifact) {
	t.Helper()
	for _, a := range artifacts {
		rel := filepath.FromSlash(a.Path)
		path := filepath.Join(dir, rel)
		cleanDir := filepath.Clean(dir) + string(os.PathSeparator)
		if !strings.HasPrefix(filepath.Clean(path), cleanDir) {
			t.Fatalf("artifact path escapes directory: %q", a.Path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(a.Content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func (target nativeTarget) checkArtifacts(t *testing.T, artifacts []domain.Artifact) {
	t.Helper()
	target.checkArtifactsInDir(t, t.TempDir(), artifacts)
}

func (target nativeTarget) checkArtifactsInDir(t *testing.T, dir string, artifacts []domain.Artifact, extraEnv ...string) {
	t.Helper()
	binary := target.binary(t)
	if len(artifacts) == 0 {
		t.Fatal("cannot check empty artifacts")
	}
	writeNativeArtifacts(t, dir, artifacts)
	if target.isManaged() {
		checked := 0
		for _, a := range artifacts {
			if filepath.Base(filepath.FromSlash(a.Path)) != "config.json" {
				continue
			}
			configPath := filepath.Join(dir, filepath.FromSlash(a.Path))
			policyPath := filepath.Join(filepath.Dir(configPath), "entry-policy.json")
			if _, err := os.Stat(policyPath); err != nil {
				t.Fatalf("managed check missing entry-policy.json next to %s: %v", a.Path, err)
			}
			configDir := filepath.Dir(configPath)
			cmd := exec.Command(binary, "check", "--config", configPath, "--policy", policyPath)
			cmd.Dir = configDir
			cmd.Env = append(append(os.Environ(), "XRAY_LOCATION_CERT="+configDir, "XRAY_LOCATION_ASSET="+configDir), extraEnv...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("native %s check rejected %s: %v\n%s\nconfig:\n%s", target.AdapterID, a.Path, err, out, a.Content)
			}
			checked++
		}
		if checked == 0 {
			t.Fatalf("no config.json found in managed artifacts for %s", target.AdapterID)
		}
		return
	}
	configPath := filepath.Join(dir, filepath.FromSlash(artifacts[0].Path))
	var cmd *exec.Cmd
	switch target.kind {
	case "mihomo":
		cmd = exec.Command(binary, "-t", "-d", dir, "-f", configPath)
	case "sing-box":
		cmd = exec.Command(binary, "check", "-c", configPath)
		cmd.Dir = filepath.Dir(configPath)
	case "xray":
		cmd = exec.Command(binary, "run", "-test", "-config", configPath)
		cmd.Dir = filepath.Dir(configPath)
	default:
		t.Fatalf("unsupported native target kind %q", target.kind)
	}
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native %s parser rejected %s: %v\n%s", target.AdapterID, artifacts[0].Path, err, out)
	}
}

type testAllowAdmission struct {
	bindings map[string]entrypolicy.Binding
	seq      atomic.Uint64
}

func (a *testAllowAdmission) Acquire(_ context.Context, q entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	key := q.EntryID + "\x00" + q.SubjectID + "\x00" + q.CredentialVersion
	binding, ok := a.bindings[key]
	if !ok {
		return entrypolicy.Lease{Allowed: false, Reason: "unknown binding"}, nil
	}
	leaseID := q.PresenceID
	if leaseID == "" {
		leaseID = fmt.Sprintf("test-lease-%d", a.seq.Add(1))
	}
	return entrypolicy.Lease{
		Allowed:   true,
		LeaseID:   leaseID,
		AccountID: binding.AccountID,
		RouteID:   binding.RouteID,
		ExpiresAt: time.Now().Add(30 * time.Second),
	}, nil
}

func (a *testAllowAdmission) Release(context.Context, string) error { return nil }

func findManagedProgramPaths(t *testing.T, dir string, artifacts []domain.Artifact) (string, string) {
	t.Helper()
	var configPath string
	for _, a := range artifacts {
		if filepath.Base(filepath.FromSlash(a.Path)) == "config.json" {
			configPath = filepath.Join(dir, filepath.FromSlash(a.Path))
			break
		}
	}
	if configPath == "" {
		t.Fatal("missing config.json artifact for managed process")
	}
	policyPath := filepath.Join(filepath.Dir(configPath), "entry-policy.json")
	if _, err := os.Stat(policyPath); err != nil {
		t.Fatalf("missing entry-policy.json artifact for managed process: %v", err)
	}
	return configPath, policyPath
}

func startManagedServerProcess(t *testing.T, binary string, artifacts []domain.Artifact, listenAddr string) {
	t.Helper()
	startManagedServerWithCommand(t, binary, t.TempDir(), artifacts, listenAddr, false)
}

func startManagedServerExpectFailure(t *testing.T, binary string, dir string, artifacts []domain.Artifact) (<-chan error, *lockedLogBuffer) {
	t.Helper()
	return startManagedServerWithCommand(t, binary, dir, artifacts, "", true)
}

func startManagedServerWithCommand(t *testing.T, binary string, dir string, artifacts []domain.Artifact, listenAddr string, expectFailure bool, commandPrefix ...string) (<-chan error, *lockedLogBuffer) {
	t.Helper()
	writeNativeArtifacts(t, dir, artifacts)
	configPath, policyPath := findManagedProgramPaths(t, dir, artifacts)
	rawPolicy, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	var desc entrypolicy.Descriptor
	if err := json.Unmarshal(rawPolicy, &desc); err != nil {
		t.Fatalf("decode test entry-policy: %v", err)
	}
	bindings := make(map[string]entrypolicy.Binding, len(desc.Bindings))
	for _, b := range desc.Bindings {
		bindings[b.EntryID+"\x00"+b.SubjectID+"\x00"+b.CredentialVersion] = b
	}
	var files []*os.File
	closeFiles := func(list []*os.File) {
		for _, f := range list {
			_ = f.Close()
		}
	}
	pair := func() (*os.File, *os.File) {
		r, w, err := os.Pipe()
		if err != nil {
			closeFiles(files)
			t.Fatal(err)
		}
		files = append(files, r, w)
		return r, w
	}
	ar, aw := pair()
	rr, rw := pair()
	cr, cw := pair()
	sr, sw := pair()
	admission := privateipc.NewDuplex(ar, rw)
	controlPipe := privateipc.NewDuplex(sr, cw)
	childFiles := []*os.File{rr, aw, cr, sw}

	journalDir := filepath.Join(dir, "journal")
	if err := os.MkdirAll(journalDir, 0700); err != nil {
		closeFiles(files)
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	args := []string{"run", "--config", configPath, "--policy", policyPath, "--ipc", "pipes", "--journal-dir", journalDir}
	exe := binary
	if len(commandPrefix) > 0 {
		exe = commandPrefix[0]
		args = append(append([]string(nil), commandPrefix[1:]...), append([]string{binary}, args...)...)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	configDir := filepath.Dir(configPath)
	cmd.Dir = configDir
	cmd.Env = append(os.Environ(), "XRAY_LOCATION_CERT="+configDir, "XRAY_LOCATION_ASSET="+configDir)
	cmd.ExtraFiles = childFiles
	var output lockedLogBuffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	go privateipc.ServeAdmission(admission, &testAllowAdmission{bindings: bindings})
	if err := cmd.Start(); err != nil {
		closeFiles(files)
		cancel()
		t.Fatalf("start managed server process: %v", err)
	}
	closeFiles(childFiles)
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-waitDone:
		case <-time.After(3 * time.Second):
			_ = admission.Close()
			_ = controlPipe.Close()
			cancel()
			<-waitDone
		}
		_ = admission.Close()
		_ = controlPipe.Close()
		cancel()
	})
	if expectFailure {
		return waitDone, &output
	}
	if listenAddr == "" {
		select {
		case err := <-waitDone:
			t.Fatalf("managed server exited unexpectedly: %v\n%s", err, output.String())
		case <-time.After(250 * time.Millisecond):
		}
		return waitDone, &output
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-waitDone:
			t.Fatalf("managed server exited before listening on %s: %v\n%s", listenAddr, err, output.String())
		default:
		}
		probe, err := net.DialTimeout("tcp", listenAddr, 100*time.Millisecond)
		if err == nil {
			_ = probe.Close()
			return waitDone, &output
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("managed server did not listen on %s\noutput:\n%s", listenAddr, output.String())
	return waitDone, &output
}

func TestNativeVLESSTransportMatrix(t *testing.T) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	privText := base64.RawURLEncoding.EncodeToString(priv.Bytes())
	certificate, key := serverCertificate(t, "localhost")

	type tc struct {
		name      string
		transport *domain.TransportOptions
		tls       *domain.TLSOptions
		serverTLS *domain.ServerTLSOptions
		flow      string
		adapters  []string
	}
	cases := []tc{
		{
			name:      "tcp-tls",
			transport: &domain.TransportOptions{Type: "tcp"},
			tls:       &domain.TLSOptions{Enabled: true, ServerName: "localhost"},
			serverTLS: &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key},
			flow:      "xtls-rprx-vision",
		},
		{
			name:      "tcp-reality",
			transport: &domain.TransportOptions{Type: "tcp"},
			tls:       &domain.TLSOptions{Enabled: true, ServerName: "example.com", Fingerprint: "chrome", Reality: &domain.RealityOptions{PublicKey: pub, ShortID: "01234567"}},
			serverTLS: &domain.ServerTLSOptions{Reality: &domain.ServerRealityOptions{HandshakeServer: "127.0.0.1", HandshakePort: 443, ServerNames: []string{"example.com"}, PrivateKey: privText, ShortIDs: []string{"01234567"}}},
			flow:      "xtls-rprx-vision",
		},
		{
			name:      "ws-tls",
			transport: &domain.TransportOptions{Type: "ws", Path: "/ws", Host: "cdn.example"},
			tls:       &domain.TLSOptions{Enabled: true, ServerName: "localhost"},
			serverTLS: &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key},
		},
		{
			name:      "grpc-tls",
			transport: &domain.TransportOptions{Type: "grpc", ServiceName: "tun"},
			tls:       &domain.TLSOptions{Enabled: true, ServerName: "localhost"},
			serverTLS: &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key},
		},
		{
			name:      "xhttp-tls",
			transport: &domain.TransportOptions{Type: "xhttp", Path: "/xhttp", Host: "cdn.example", Mode: "auto"},
			tls:       &domain.TLSOptions{Enabled: true, ServerName: "localhost"},
			serverTLS: &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key},
			adapters:  []string{render.ServerAdapterManagedXray},
		},
		{
			name:      "httpupgrade-tls",
			transport: &domain.TransportOptions{Type: "httpupgrade", Path: "/up", Host: "cdn.example"},
			tls:       &domain.TLSOptions{Enabled: true, ServerName: "localhost"},
			serverTLS: &domain.ServerTLSOptions{CertificatePath: "tls/cert.pem", KeyPath: "tls/key.pem", CertificatePEM: certificate, PrivateKeyPEM: key},
		},
	}

	for _, target := range nativeManagedServerTargets() {
		for _, item := range cases {
			if len(item.adapters) > 0 && !slices.Contains(item.adapters, target.AdapterID) {
				continue
			}
			t.Run(target.AdapterID+"/"+item.name, func(t *testing.T) {
				p := principalProgram(target.AdapterID, target.Version)
				p.Listener.Connection.Protocol = "vless"
				p.Listener.Connection.UUID = ""
				p.Listener.Connection.Transport = item.transport
				p.Listener.Connection.TLS = item.tls
				p.TLS = item.serverTLS
				p.Egress = nil
				p.DefaultAction = domain.ActionRef{Kind: "direct"}
				for i := range p.Principals {
					p.Principals[i].Credential = domain.PrincipalCredential{
						UUID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1),
						Flow: item.flow,
					}
					p.Principals[i].Action = domain.ActionRef{Kind: "direct"}
				}
				ir := domain.ServerDeploymentIR{SchemaVersion: "1.0", ID: "vless-matrix", TopologyRevision: "1", Programs: []domain.ServerProgram{p}}
				artifacts, err := render.DefaultServers().Render(ir)
				if target.AdapterID == render.ServerAdapterManagedSingBox && item.transport != nil && item.transport.Type == "grpc" {
					if err == nil || !strings.Contains(err.Error(), "MANAGED_TRANSPORT_UNVERIFIED") {
						t.Fatalf("expected MANAGED_TRANSPORT_UNVERIFIED for sing-box gRPC ingress, got %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				target.checkArtifacts(t, artifacts)
			})
		}
	}
}
