package httpapi_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
)

func makeServerWithAgentDist(t *testing.T, distDir, publicOrigin string) (*store.Store, *httptest.Server) {
	t.Helper()
	s, e := store.Open(filepath.Join(t.TempDir(), "db"), bytes.Repeat([]byte{11}, 32))
	if e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), httpapi.Options{
		AdminToken:   "012345678901234567890123456789012345",
		AgentDistDir: distDir,
		PublicOrigin: publicOrigin,
	}))
	t.Cleanup(func() { srv.Close(); s.Close() })
	return s, srv
}

func writeFakeAgentBundle(t *testing.T, dir string, prefix string) map[string][]byte {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for _, name := range []string{"routeweaver-node-agent", "routeweaver-xray", "routeweaver-sing-box"} {
		data := []byte(prefix + ":" + name + ":binary-payload")
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	return files
}

func rawHostRequest(t *testing.T, url, token, node, epoch string) (int, http.Header, []byte) {
	t.Helper()
	r, err := http.NewRequest("GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if node != "" {
		r.Header.Set("X-RouteWeaver-Node", node)
	}
	if epoch != "" {
		r.Header.Set("X-RouteWeaver-Enrollment", epoch)
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, body
}

func TestValidateAgentDistDir(t *testing.T) {
	emptyDir := t.TempDir()
	if err := httpapi.ValidateAgentDistDir(emptyDir); err == nil {
		t.Fatal("expected empty directory validation error")
	}
	if err := httpapi.ValidateAgentDistDir(filepath.Join(emptyDir, "missing")); err == nil {
		t.Fatal("expected missing directory validation error")
	}

	partialDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(partialDir, "routeweaver-node-agent"), []byte("partial"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := httpapi.ValidateAgentDistDir(partialDir); err == nil {
		t.Fatal("expected incomplete bundle error")
	}

	multiDir := t.TempDir()
	writeFakeAgentBundle(t, filepath.Join(multiDir, "linux", "arm64"), "arm64")
	if err := httpapi.ValidateAgentDistDir(multiDir); err != nil {
		t.Fatalf("expected valid multi-arch bundle: %v", err)
	}

	if runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64") {
		flatDir := t.TempDir()
		writeFakeAgentBundle(t, flatDir, "flat")
		if err := httpapi.ValidateAgentDistDir(flatDir); err != nil {
			t.Fatalf("expected valid flat bundle: %v", err)
		}
	}
}

func TestHostAgentArtifactsCatalogAuthAndDownloads(t *testing.T) {
	distDir := t.TempDir()
	amd64Files := writeFakeAgentBundle(t, filepath.Join(distDir, "linux", "amd64"), "amd64")
	arm64Files := writeFakeAgentBundle(t, filepath.Join(distDir, "linux", "arm64"), "arm64")

	// Add a symlink inside a third unsupported/disallowed place and ensure it cannot replace binaries.
	realFile := filepath.Join(t.TempDir(), "real")
	if err := os.WriteFile(realFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realFile, filepath.Join(distDir, "linux", "amd64", "unrelated-link")); err != nil {
		t.Fatal(err)
	}

	s, srv := makeServerWithAgentDist(t, distDir, "https://panel.example.com")
	admin := operatorClient()
	member := inviteClient(t, s, srv, "artifact-member")

	if code, _, _ := req(t, member.c, "GET", srv.URL+"/api/agent/artifacts", "", nil); code != 403 {
		t.Fatalf("member read artifacts catalog: got %d, want 403", code)
	}

	code, _, catalogRaw := req(t, admin, "GET", srv.URL+"/api/agent/artifacts", "", nil)
	if code != 200 {
		t.Fatalf("admin read artifacts catalog: got %d (%s)", code, catalogRaw)
	}
	var catalog struct {
		ConfiguredOrigin string `json:"configuredOrigin"`
		Targets          []struct {
			OS       string `json:"os"`
			Arch     string `json:"arch"`
			Binaries []struct {
				Name      string `json:"name"`
				SHA256    string `json:"sha256"`
				SizeBytes int64  `json:"sizeBytes"`
			} `json:"binaries"`
		} `json:"targets"`
	}
	if err := json.Unmarshal([]byte(catalogRaw), &catalog); err != nil {
		t.Fatalf("decode catalog: %v", err)
	}
	if catalog.ConfiguredOrigin != "https://panel.example.com" {
		t.Fatalf("configuredOrigin = %q", catalog.ConfiguredOrigin)
	}
	if len(catalog.Targets) != 2 || catalog.Targets[0].Arch != "amd64" || catalog.Targets[1].Arch != "arm64" {
		t.Fatalf("unexpected targets: %+v", catalog.Targets)
	}

	hostA := domain.Host{ID: "host-art-a", Name: "Host Art A", Address: "192.0.2.10"}
	hostB := domain.Host{ID: "host-art-b", Name: "Host Art B", Address: "192.0.2.11"}
	for _, h := range []domain.Host{hostA, hostB} {
		if c, _, _ := req(t, admin, "POST", srv.URL+"/api/hosts", "", h); c != 200 {
			t.Fatalf("create host %s: %d", h.ID, c)
		}
	}
	c, out, _ := req(t, admin, "POST", srv.URL+"/api/agent/hosts/enrollments", "", map[string]any{
		"nodeId":    hostA.ID,
		"expiresAt": time.Now().Add(time.Hour),
	})
	if c != 201 {
		t.Fatalf("enroll hostA: %d", c)
	}
	token := out["token"].(string)
	epoch := out["scope"].(map[string]any)["enrollmentEpoch"].(string)

	// Unauthenticated or cross-host requests must be rejected.
	if status, _, _ := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/install.sh", "", hostA.ID, epoch); status != 401 {
		t.Fatalf("unauthenticated install.sh: %d", status)
	}
	if status, _, _ := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostB.ID+"/install.sh", token, hostB.ID, epoch); status != 401 {
		t.Fatalf("cross-host install.sh: %d", status)
	}
	if status, _, _ := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/artifacts/linux/amd64/routeweaver-node-agent", "", hostA.ID, epoch); status != 401 {
		t.Fatalf("unauthenticated binary download: %d", status)
	}

	// Authenticated install.sh must omit raw bearer token and keep strict SHA-256 verification.
	status, hdr, scriptBytes := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/install.sh", token, hostA.ID, epoch)
	if status != 200 {
		t.Fatalf("install.sh status = %d", status)
	}
	if !strings.Contains(hdr.Get("Content-Type"), "text/x-shellscript") {
		t.Fatalf("unexpected content-type: %s", hdr.Get("Content-Type"))
	}
	script := string(scriptBytes)
	if strings.Contains(script, token) {
		t.Fatal("install.sh must not embed raw bearer token")
	}
	for _, want := range []string{
		"NODE_ID='" + hostA.ID + "'",
		"ENROLLMENT_EPOCH='" + epoch + "'",
		"sha256sum -c",
		"systemctl enable --now routeweaver-agent.service",
		"--managed-xray-binary /usr/local/bin/routeweaver-xray",
		"--managed-sing-box-binary /usr/local/bin/routeweaver-sing-box",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("install.sh missing %q", want)
		}
	}

	// SHA-256 checksum manifest format.
	status, _, sumsBody := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/artifacts/linux/amd64?format=sha256", token, hostA.ID, epoch)
	if status != 200 {
		t.Fatalf("sha256 manifest status = %d", status)
	}
	for _, name := range []string{"routeweaver-node-agent", "routeweaver-xray", "routeweaver-sing-box"} {
		expected := sha256.Sum256(amd64Files[name])
		expectedLine := hex.EncodeToString(expected[:]) + "  " + name
		if !strings.Contains(string(sumsBody), expectedLine) {
			t.Fatalf("manifest missing %q in:\n%s", expectedLine, sumsBody)
		}
	}

	// Download verified binary.
	status, hdr, binBody := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/artifacts/linux/arm64/routeweaver-sing-box", token, hostA.ID, epoch)
	if status != 200 {
		t.Fatalf("download arm64 binary status = %d", status)
	}
	if !bytes.Equal(binBody, arm64Files["routeweaver-sing-box"]) {
		t.Fatalf("downloaded binary mismatch: got %q", binBody)
	}
	wantSum := sha256.Sum256(arm64Files["routeweaver-sing-box"])
	if got := hdr.Get("X-RouteWeaver-SHA256"); got != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("X-RouteWeaver-SHA256 = %q, want %x", got, wantSum)
	}

	// Unknown names or unsupported targets fail closed.
	for _, bad := range []string{
		"/api/agent/hosts/" + hostA.ID + "/artifacts/linux/amd64/unrelated-link",
		"/api/agent/hosts/" + hostA.ID + "/artifacts/linux/amd64/routeweaver-control-plane",
		"/api/agent/hosts/" + hostA.ID + "/artifacts/windows/amd64/routeweaver-node-agent",
	} {
		if sCode, _, _ := rawHostRequest(t, srv.URL+bad, token, hostA.ID, epoch); sCode != 404 {
			t.Fatalf("%s returned %d, want 404", bad, sCode)
		}
	}

	// Symlink replacement of an already-scanned binary must fail closed.
	symlinkTarget := filepath.Join(distDir, "linux", "arm64", "routeweaver-xray")
	_ = os.Remove(symlinkTarget)
	if err := os.Symlink(realFile, symlinkTarget); err != nil {
		t.Fatal(err)
	}
	if sCode, _, _ := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/artifacts/linux/arm64/routeweaver-xray", token, hostA.ID, epoch); sCode != 404 {
		t.Fatalf("symlink artifact returned %d, want 404", sCode)
	}

	// Revoking host enrollment invalidates artifact access immediately.
	if c, _, _ := req(t, admin, "POST", srv.URL+"/api/agent/hosts/"+hostA.ID+"/revoke", "", map[string]any{}); c != 200 {
		t.Fatalf("revoke failed: %d", c)
	}
	if status, _, _ := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+hostA.ID+"/install.sh", token, hostA.ID, epoch); status != 401 {
		t.Fatalf("revoked token still fetched install.sh: %d", status)
	}
}

func TestHostAgentInstallScriptRejectsUnsafeTokenFile(t *testing.T) {
	s, srv := makeServerWithAgentDist(t, t.TempDir(), "https://panel.example.com")
	admin := operatorClient()
	host := domain.Host{ID: "install-script-host", Name: "Install Script Host", Address: "192.0.2.99"}
	if code, _, raw := req(t, admin, "POST", srv.URL+"/api/hosts", "", host); code != 200 {
		t.Fatalf("create host: %d %s", code, raw)
	}
	code, enrolled, raw := req(t, admin, "POST", srv.URL+"/api/agent/hosts/enrollments", "", map[string]any{
		"nodeId": host.ID, "expiresAt": time.Now().Add(time.Hour),
	})
	if code != 201 {
		t.Fatalf("enroll host: %d %s", code, raw)
	}
	scope := enrolled["scope"].(map[string]any)
	status, _, script := rawHostRequest(t, srv.URL+"/api/agent/hosts/"+host.ID+"/install.sh", enrolled["token"].(string), host.ID, scope["enrollmentEpoch"].(string))
	if status != 200 {
		t.Fatalf("fetch install.sh: %d", status)
	}
	scriptPath := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(scriptPath, script, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/tmp/bad'quote", "/tmp/bad\nline", "/tmp/bad\rline", `/tmp/bad\slash`, "/tmp/bad%n"} {
		cmd := exec.Command("/bin/sh", scriptPath, "--control-plane", "https://panel.example.com", "--token-file", bad)
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("install.sh accepted unsafe --token-file %q: %s", bad, out)
		}
		if !strings.Contains(string(out), "invalid --token-file") {
			t.Fatalf("unexpected error for --token-file %q: %s", bad, out)
		}
	}
	_ = s
}
