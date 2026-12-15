package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

func fakeCore(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fixture-core")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return p
}
func nativeDesired(t *testing.T, id, version string) Desired {
	d := testDesired(t, 1)
	d.AdapterID = id
	d.CoreVersion = version
	return d
}
func managedPolicyJSON(id, runtimeVersion, coreVersion string, bindings ...entrypolicy.Binding) string {
	if len(bindings) == 0 {
		bindings = []entrypolicy.Binding{{
			SubjectID: "subject", AccountID: "account", RouteID: "route",
			EntryID: "entry", InboundTag: "entry", CredentialVersion: "v1",
			PolicyRevision: "p1", CycleID: "c1",
		}}
	}
	raw, _ := json.Marshal(entrypolicy.Descriptor{
		SchemaVersion:     entrypolicy.SchemaVersion,
		AdapterID:         id,
		RuntimeVersion:    runtimeVersion,
		CoreVersion:       coreVersion,
		DestinationPolicy: entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		Bindings:          bindings,
	})
	return string(raw)
}
func TestNativeCheckIsNotRuntimeApplication(t *testing.T) {
	binary := fakeCore(t, `if [ "$1" = "version" ]; then echo "RouteWeaver managed-xray `+ManagedXrayVersion+` Xray 26.10.31"; exit 0; fi
[ "$1" = "check" ] && [ "$2" = "--config" ] && [ -f "$3" ] && [ "$4" = "--policy" ] && [ -f "$5" ] || exit 5`)
	a, err := NewManagedXrayChecker(binary, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	r := openTest(t, t.TempDir(), a)
	d := nativeDesired(t, ManagedXrayID, ManagedXrayVersion)
	d.Artifacts = []domain.Artifact{
		{Path: d.EntryFile, Content: `{}`},
		{Path: "entry-policy.json", Content: managedPolicyJSON(ManagedXrayID, ManagedXrayVersion, "26.10.31")},
	}
	d.Digest, _ = ArtifactDigest(d.Artifacts)
	st, err := r.Submit(context.Background(), d)
	if !errors.Is(err, ErrUnsupportedActivation) || !st.NativeChecked || st.Observed != nil || st.Phase != Blocked {
		t.Fatalf("native validation falsely applied: %+v %v", st, err)
	}
	if _, err = os.Lstat(filepath.Join(r.Root(), "current")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("validation switched active pointer: %v", err)
	}
}
func TestNativeVersionFailureAndOutputAreBounded(t *testing.T) {
	const ver = "RouteWeaver managed-sing-box " + ManagedSingBoxVersion + " sing-box 1.14.4"
	cases := []struct {
		name, script string
		timeout      time.Duration
	}{
		{"version_mismatch", `echo "RouteWeaver managed-sing-box 999 sing-box 1.14.4"`, time.Second},
		{"timeout", `if [ "$1" = "version" ]; then echo "` + ver + `"; else exec sleep 5; fi`, 30 * time.Millisecond},
		{"output_limit", `if [ "$1" = "version" ]; then echo "` + ver + `"; else head -c 100000 /dev/zero; fi`, time.Second},
		{"secret_error", `if [ "$1" = "version" ]; then echo "` + ver + `"; else echo SECRET_FIXTURE_PASSWORD >&2; exit 1; fi`, time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := NewManagedSingBoxChecker(fakeCore(t, tc.script), tc.timeout)
			if err != nil {
				t.Fatal(err)
			}
			r := openTest(t, t.TempDir(), a)
			start := time.Now()
			d := nativeDesired(t, ManagedSingBoxID, ManagedSingBoxVersion)
			d.Artifacts = []domain.Artifact{
				{Path: d.EntryFile, Content: `{}`},
				{Path: "entry-policy.json", Content: managedPolicyJSON(ManagedSingBoxID, ManagedSingBoxVersion, "1.14.4")},
			}
			d.Digest, _ = ArtifactDigest(d.Artifacts)
			st, err := r.Submit(context.Background(), d)
			if err == nil || st.Phase != ValidationFailed || strings.Contains(err.Error(), "SECRET_FIXTURE") {
				t.Fatalf("bad failure: %+v %v", st, err)
			}
			if time.Since(start) > 2*time.Second {
				t.Fatal("command was not bounded")
			}
		})
	}
}
func TestNativePinnedBinariesWhenExplicitlyAvailable(t *testing.T) {
	for _, tc := range []struct{ name, id, version, rawVersion, envVar, config string }{
		{
			"managed-xray", ManagedXrayID, ManagedXrayVersion, "26.10.31", "ROUTEWEAVER_MANAGED_XRAY_BIN",
			`{"inbounds":[{"tag":"entry","listen":"127.0.0.1","port":10801,"protocol":"vless","settings":{"decryption":"none","clients":[{"id":"00112233-4455-6677-8899-aabbccddeeff","email":"subject"}]},"streamSettings":{"network":"tcp","security":"none"}}],"outbounds":[{"protocol":"freedom","tag":"direct"}]}`,
		},
		{
			"managed-sing-box", ManagedSingBoxID, ManagedSingBoxVersion, "1.14.4", "ROUTEWEAVER_MANAGED_SINGBOX_BIN",
			`{"inbounds":[{"type":"vless","tag":"entry","listen":"127.0.0.1","listen_port":10802,"users":[{"name":"subject","uuid":"00112233-4455-6677-8899-aabbccddeeff"}]}],"outbounds":[{"type":"direct","tag":"direct"}],"route":{"final":"direct"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := os.Getenv(tc.envVar)
			if binary == "" {
				t.Skip("managed native binary not configured; fixture tests are not native-core evidence")
			}
			a, err := NewNativeChecker(tc.id, tc.version, binary, 5*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			r := openTest(t, t.TempDir(), a)
			d := nativeDesired(t, tc.id, tc.version)
			d.Artifacts = []domain.Artifact{
				{Path: d.EntryFile, Content: tc.config},
				{Path: "entry-policy.json", Content: managedPolicyJSON(tc.id, tc.version, tc.rawVersion)},
			}
			d.Digest, _ = ArtifactDigest(d.Artifacts)
			st, err := r.Submit(context.Background(), d)
			if !errors.Is(err, ErrUnsupportedActivation) || !st.NativeChecked || st.Observed != nil {
				t.Fatalf("native check: %+v %v", st, err)
			}
		})
	}
}

func TestNativeXrayGeoDataPackagedBinary(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	if binary == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires local managed Xray binary")
	}
	dataDir := os.Getenv("ROUTEWEAVER_XRAY_GEODATA_TEST_DIR")
	if dataDir == "" {
		t.Skip("requires ROUTEWEAVER_XRAY_GEODATA_TEST_DIR with geoip.dat and geosite.dat")
	}
	openData := func(name string) (fs.File, error) {
		return os.Open(filepath.Join(dataDir, name))
	}
	d := nativeDesired(t, ManagedXrayID, ManagedXrayVersion)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "local backend")
	}))
	t.Cleanup(backend.Close)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	control, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		reserved.Close()
		t.Fatal(err)
	}
	port := reserved.Addr().(*net.TCPAddr).Port
	controlPort := control.Addr().(*net.TCPAddr).Port
	reserved.Close()
	control.Close()
	d.Artifacts[0].Content = fmt.Sprintf(`{
		"inbounds":[
			{"listen":"127.0.0.1","port":%d,"protocol":"http","tag":"filtered","settings":{"accounts":[{"user":"filtered-user","pass":"fixture-pass"}]}},
			{"listen":"127.0.0.1","port":%d,"protocol":"http","tag":"control","settings":{"accounts":[{"user":"control-user","pass":"fixture-pass"}]}}
		],
		"outbounds":[{"protocol":"freedom","tag":"direct"},{"protocol":"blackhole","tag":"blocked"}],
		"routing":{"rules":[
			{"type":"field","inboundTag":["filtered"],"ip":["geoip:private"],"outboundTag":"blocked"},
			{"type":"field","inboundTag":["filtered"],"domain":["geosite:google@cn"],"outboundTag":"blocked"},
			{"type":"field","inboundTag":["control"],"ip":["geoip:!private"],"outboundTag":"blocked"},
			{"type":"field","inboundTag":["control"],"domain":["geosite:google@cn@telemetry"],"outboundTag":"blocked"}
		]}
	}`, port, controlPort)
	policyBytes, err := json.Marshal(entrypolicy.Descriptor{
		SchemaVersion:     entrypolicy.SchemaVersion,
		AdapterID:         ManagedXrayID,
		RuntimeVersion:    ManagedXrayVersion,
		CoreVersion:       "26.10.31",
		DestinationPolicy: entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
		Bindings: []entrypolicy.Binding{
			{SubjectID: "filtered-user", AccountID: "a1", RouteID: "r1", EntryID: "e1", InboundTag: "filtered", CredentialVersion: "v1", PolicyRevision: "p1", CycleID: "c1"},
			{SubjectID: "control-user", AccountID: "a2", RouteID: "r2", EntryID: "e2", InboundTag: "control", CredentialVersion: "v1", PolicyRevision: "p1", CycleID: "c1"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	d.Artifacts = append(d.Artifacts, domain.Artifact{Path: "entry-policy.json", Content: string(policyBytes)})
	originals := make(map[string][]byte)
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		file, err := openData(name)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(io.LimitReader(file, controlprotocol.MaxGeoDataFileBytes+1))
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		asset, err := controlprotocol.EncodeGeoDataArtifact(name, data)
		if err != nil {
			t.Fatal(err)
		}
		originals[name] = data
		d.Artifacts = append(d.Artifacts, asset)
	}
	d.Digest, err = ArtifactDigest(d.Artifacts)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var restored Desired
	if err := json.Unmarshal(wire, &restored); err != nil {
		t.Fatal(err)
	}
	checker, err := NewManagedXrayChecker(binary, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	supervisor, err := NewProcessSupervisor(checker, SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	broker, err := StartAdmissionBroker(root, brokerAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { broker.Close() })
	reconciler := openTest(t, root, supervisor)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Stop(ctx, root); err != nil {
			t.Error(err)
		}
	})
	state, err := reconciler.Submit(context.Background(), restored)
	if err != nil || !state.NativeChecked || state.Phase != ObservedConformant {
		t.Fatalf("native managed Xray did not start with packaged geodata pair: %+v, %v", state, err)
	}
	stage, err := stageFiles(root, restored)
	if err != nil {
		t.Fatal(err)
	}
	for name, original := range originals {
		data, err := os.ReadFile(filepath.Join(root, stage, name))
		if err != nil || !bytes.Equal(data, original) {
			t.Fatalf("staged %s bytes differ from the original file", name)
		}
	}
	proxyURL, _ := url.Parse(fmt.Sprintf("http://filtered-user:fixture-pass@127.0.0.1:%d", port))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}, Timeout: time.Second}
	controlURL, _ := url.Parse(fmt.Sprintf("http://control-user:fixture-pass@127.0.0.1:%d", controlPort))
	controlClient := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(controlURL), DisableKeepAlives: true}, Timeout: time.Second}

	controlResponse, err := controlClient.Get(backend.URL)
	if err != nil {
		t.Fatalf("unfiltered listener could not forward private target to the local backend: %v", err)
	}
	body, err := io.ReadAll(io.LimitReader(controlResponse.Body, 64))
	controlResponse.Body.Close()
	if err != nil || controlResponse.StatusCode != 200 || string(body) != "local backend" {
		t.Fatalf("control request for private target did not reach the local backend")
	}
	if blockedResp, err := client.Get(backend.URL); err == nil {
		blockedResp.Body.Close()
		if blockedResp.StatusCode == http.StatusOK {
			t.Fatal("geodata rule did not block private target")
		}
	}
	path := filepath.Join(root, stage, "geosite.dat")
	data := bytes.Clone(originals["geosite.dat"])
	if err := verifyStage(root, stage, restored); err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := verifyStage(root, stage, restored); err == nil {
		t.Fatal("modified GeoSite file passed staging integrity check")
	}
}
