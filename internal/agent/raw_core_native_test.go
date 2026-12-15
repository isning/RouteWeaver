//go:build linux

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/diagnostics"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

func TestRawCoreLogsOwnedNativeProcessOutput(t *testing.T) {
	for _, tc := range []struct{ name, id, version, rawVersion, envVar string }{
		{"xray", ManagedXrayID, ManagedXrayVersion, "26.10.31", "ROUTEWEAVER_MANAGED_XRAY_BIN"},
		{"sing-box", ManagedSingBoxID, ManagedSingBoxVersion, "1.14.4", "ROUTEWEAVER_MANAGED_SINGBOX_BIN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binary := os.Getenv(tc.envVar)
			if binary == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ","+tc.name+",") {
				t.Skip("explicit managed native binary required")
			}
			port := freeLoopbackPort(t)
			var config string
			if tc.id == ManagedXrayID {
				config = fmt.Sprintf(`{"log":{"loglevel":"info"},"inbounds":[{"tag":"entry","listen":"127.0.0.1","port":%d,"protocol":"vless","settings":{"decryption":"none","clients":[{"id":"00112233-4455-6677-8899-aabbccddeeff","email":"subject"}]},"streamSettings":{"network":"tcp","security":"none"}}],"outbounds":[{"protocol":"freedom","tag":"direct"}]}`, port)
			} else {
				config = fmt.Sprintf(`{"log":{"level":"info"},"inbounds":[{"type":"vless","tag":"entry","listen":"127.0.0.1","listen_port":%d,"users":[{"name":"subject","uuid":"00112233-4455-6677-8899-aabbccddeeff"}]}],"outbounds":[{"type":"direct","tag":"direct"}],"route":{"final":"direct"}}`, port)
			}
			policy := entrypolicy.Descriptor{
				SchemaVersion:     entrypolicy.SchemaVersion,
				AdapterID:         tc.id,
				RuntimeVersion:    tc.version,
				CoreVersion:       tc.rawVersion,
				DestinationPolicy: entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
				Bindings: []entrypolicy.Binding{{
					SubjectID: "subject", AccountID: "account", RouteID: "route",
					EntryID: "entry", InboundTag: "entry", CredentialVersion: "v1",
					PolicyRevision: "p1", CycleID: "c1",
				}},
			}
			policyBytes, e := json.Marshal(policy)
			if e != nil {
				t.Fatal(e)
			}
			d := nativeDesired(t, tc.id, tc.version)
			d.Artifacts = []domain.Artifact{
				{Path: "config.json", Content: config},
				{Path: "entry-policy.json", Content: string(policyBytes)},
			}
			d.Digest, _ = ArtifactDigest(d.Artifacts)
			capture, e := OpenRawCoreLogs(d.Scope)
			if e != nil {
				t.Fatal(e)
			}
			defer capture.Close()
			recv := &rawReceiver{settings: &diagnostics.RawCoreSettings{InstanceID: d.Scope.InstanceID, Enabled: true, RetentionSeconds: 3600, Revision: "native-policy", HistoryLimit: 128, LineBytesLimit: 4096}}
			primeRawCollector(t, capture, recv)
			checker, e := NewNativeChecker(tc.id, tc.version, binary, 5*time.Second)
			if e != nil {
				t.Fatal(e)
			}
			supervisor, e := NewProcessSupervisor(checker, SupervisorOptions{RawCoreLogs: capture, AllowLocalProcess: true, StartupGrace: 200 * time.Millisecond, StopTimeout: time.Second})
			if e != nil {
				t.Fatal(e)
			}
			root := t.TempDir()
			if e := os.Chmod(root, 0700); e != nil {
				t.Fatal(e)
			}
			broker, e := StartAdmissionBroker(root, brokerAuthority{})
			if e != nil {
				t.Fatal(e)
			}
			defer broker.Close()
			r := openTest(t, root, supervisor)
			defer supervisor.Stop(context.Background(), root)
			state, submitErr := r.Submit(context.Background(), d)
			// A sandbox-denied sing-box netlink startup is real failure output, not success.
			if tc.name == "xray" && (submitErr != nil || state.Observed == nil) {
				t.Fatalf("xray startup: %v %+v", submitErr, state)
			}
			if e = capture.Flush(context.Background(), recv); e != nil {
				t.Fatal(e)
			}
			found := false
			for _, event := range recv.reports[0].Events {
				if event.AdapterID == tc.id && (strings.Contains(event.Text, "started") || strings.Contains(event.Text, "netlink") || strings.Contains(event.Text, "Xray") || strings.Contains(event.Text, "sing-box")) {
					found = true
				}
			}
			if !found {
				t.Fatalf("no actual startup output; state=%s err=%v reports=%+v", state.Phase, submitErr, recv.reports)
			}
		})
	}
}
