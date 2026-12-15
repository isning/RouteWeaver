//go:build linux

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
)

type managedVMessTestAuthority struct{}

func (managedVMessTestAuthority) Acquire(_ context.Context, request entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	account, route := "account-a", "route-account-a"
	if request.SubjectID == "vmess-subject-b" {
		account, route = "account-b", "route-account-b"
	}
	return entrypolicy.Lease{Allowed: true, LeaseID: request.PresenceID, AccountID: account, RouteID: route, ExpiresAt: time.Now().Add(30 * time.Second)}, nil
}

func (managedVMessTestAuthority) Release(context.Context, string) error { return nil }

// This joins the published managed VMess capability to the real Agent-owned
// process/reconciler path, then verifies that a new policy revision revokes
// one account without interrupting the other.
func TestManagedVMessAgentAppliesAndRevokesPerUser(t *testing.T) {
	managedSource := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	clientBinary := os.Getenv("ROUTEWEAVER_XRAY_BIN")
	if managedSource == "" || clientBinary == "" {
		t.Skip("explicit managed and stock Xray executables required")
	}
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	managedBytes, err := os.ReadFile(managedSource)
	if err != nil {
		t.Fatal(err)
	}
	managedPath := filepath.Join(root, "managed-xray")
	if err := os.WriteFile(managedPath, managedBytes, 0700); err != nil {
		t.Fatal(err)
	}
	checker, err := NewManagedXrayChecker(managedPath, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	rawLogs, err := OpenRawCoreLogs(nativeDesired(t, ManagedXrayID, ManagedXrayVersion).Scope)
	if err != nil {
		t.Fatal(err)
	}
	rawLogs.mu.Lock()
	rawLogs.enabled, rawLogs.policyRevision = true, "fixture"
	rawLogs.mu.Unlock()
	supervisor, err := NewProcessSupervisor(checker, SupervisorOptions{AllowLocalProcess: true, StartupGrace: 150 * time.Millisecond, StopTimeout: time.Second, RawCoreLogs: rawLogs})
	if err != nil {
		t.Fatal(err)
	}
	desired := nativeDesired(t, ManagedXrayID, ManagedXrayVersion)
	reconciler, err := Open(root, desired.Scope, NewRegistry(supervisor), Options{MaxLease: 2 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	broker, err := StartAdmissionBroker(root, managedVMessTestAuthority{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = broker.Close()
		_ = rawLogs.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := supervisor.Stop(ctx, root); err != nil {
			t.Errorf("stop owned managed Xray: %v", err)
		}
		if err := reconciler.Close(); err != nil {
			t.Errorf("close VMess reconciler: %v", err)
		}
	})

	entryPort := freeLoopbackPort(t)
	const uuidA = "00112233-4455-6677-8899-aabbccddeeff"
	const uuidB = "10112233-4455-6677-8899-aabbccddeeff"
	const subjectA = "vmess-subject-a"
	const subjectB = "vmess-subject-b"
	makeConfig := func(users ...map[string]any) string {
		clients := make([]map[string]any, 0, len(users))
		for _, user := range users {
			clients = append(clients, user)
		}
		inbound, _ := json.Marshal(map[string]any{"tag": "public", "listen": "127.0.0.1", "port": entryPort, "protocol": "vmess", "settings": map[string]any{"clients": clients}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}})
		return fmt.Sprintf(`{"log":{"loglevel":"debug"},"inbounds":[%s],"outbounds":[{"tag":"direct","protocol":"freedom"}]}`, inbound)
	}
	makePolicy := func(bindings ...entrypolicy.Binding) string {
		policy := entrypolicy.Descriptor{SchemaVersion: 1, AdapterID: ManagedXrayID, RuntimeVersion: ManagedXrayVersion, CoreVersion: "26.10.31", DestinationPolicy: entrypolicy.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}}, Bindings: bindings}
		encoded, err := json.Marshal(policy)
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	setDesired := func(config, policy string) {
		desired.Artifacts = []domain.Artifact{{Path: "config.json", Content: config}, {Path: "entry-policy.json", Content: policy}}
		desired.Digest, err = ArtifactDigest(desired.Artifacts)
		if err != nil {
			t.Fatal(err)
		}
		state, err := reconciler.Submit(context.Background(), desired)
		if err != nil || state.Phase != ObservedConformant {
			t.Fatalf("Agent apply VMess policy: phase=%s err=%v", state.Phase, err)
		}
	}
	binding := func(subject, account string) entrypolicy.Binding {
		return entrypolicy.Binding{SubjectID: subject, AccountID: account, RouteID: "route-" + account, EntryID: "entry", InboundTag: "public", CredentialVersion: "credential-" + account, PolicyRevision: "policy-1", CycleID: "cycle-1"}
	}
	clientA := map[string]any{"id": uuidA, "email": subjectA, "alterId": 0}
	clientB := map[string]any{"id": uuidB, "email": subjectB, "alterId": 0}
	setDesired(makeConfig(clientA, clientB), makePolicy(binding(subjectA, "account-a"), binding(subjectB, "account-b")))

	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	echoDone := make(chan struct{})
	echoAccepted := make(chan struct{}, 4)
	go func() {
		defer close(echoDone)
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			echoAccepted <- struct{}{}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	for _, account := range []struct{ uuid, name string }{{uuidA, "account-a"}, {uuidB, "account-b"}} {
		runManagedVMessClient(t, clientBinary, entryPort, echo.Addr().(*net.TCPAddr).Port, account.uuid, true, echoAccepted, root, func() string { return managedLogText(rawLogs) })
	}

	desired.Generation++
	desired.OperationID, desired.RevisionID = "vmess-revoke-b", "vmess-revision-b"
	setDesired(makeConfig(clientB), makePolicy(binding(subjectB, "account-b")))
	runManagedVMessClient(t, clientBinary, entryPort, echo.Addr().(*net.TCPAddr).Port, uuidA, false, echoAccepted, root, func() string { return managedLogText(rawLogs) })
	runManagedVMessClient(t, clientBinary, entryPort, echo.Addr().(*net.TCPAddr).Port, uuidB, true, echoAccepted, root, func() string { return managedLogText(rawLogs) })

	if err := echo.Close(); err != nil {
		t.Fatal(err)
	}
	<-echoDone
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := supervisor.Stop(ctx, root); err != nil {
		t.Fatal(err)
	}
	observation, err := supervisor.Observe(ctx, root)
	if err != nil || !observation.Known || !observation.Quiescent || observation.Generation != 0 {
		t.Fatalf("Agent-owned VMess process cleanup is unknown: %+v %v", observation, err)
	}
}

func runManagedVMessClient(t *testing.T, binary string, entryPort, destinationPort int, uuid string, wantSuccess bool, echoAccepted <-chan struct{}, agentRoot string, managedLogs func() string) {
	t.Helper()
	root := t.TempDir()
	localPort := freeLoopbackPort(t)
	config, err := json.Marshal(map[string]any{
		"log":       map[string]any{"loglevel": "debug"},
		"inbounds":  []any{map[string]any{"tag": "local", "listen": "127.0.0.1", "port": localPort, "protocol": "socks", "settings": map[string]any{"auth": "noauth", "udp": false}}},
		"outbounds": []any{map[string]any{"tag": "vmess", "protocol": "vmess", "settings": map[string]any{"vnext": []any{map[string]any{"address": "127.0.0.1", "port": entryPort, "users": []any{map[string]any{"id": uuid, "alterId": 0, "security": "auto"}}}}}, "streamSettings": map[string]any{"network": "tcp", "security": "none"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "client.json")
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "run", "-c", configPath)
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	address := fmt.Sprintf("127.0.0.1:%d", localPort)
	deadline := time.Now().Add(5 * time.Second)
	var conn net.Conn
	for time.Now().Before(deadline) {
		conn, err = net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			break
		}
		if cmd.ProcessState != nil {
			t.Fatalf("Xray VMess client exited early: %v %s", err, logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if conn == nil {
		t.Fatalf("Xray VMess client SOCKS listener did not start: %v %s", err, logs.String())
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil || greeting != [2]byte{5, 0} {
		t.Fatalf("VMess client SOCKS greeting: %v %v", greeting, err)
	}
	request := []byte{5, 1, 0, 1, 127, 0, 0, 1, byte(destinationPort >> 8), byte(destinationPort)}
	if _, err := conn.Write(request); err != nil {
		t.Fatal(err)
	}
	var response [10]byte
	_, err = io.ReadFull(conn, response[:])
	connected := err == nil && response[1] == 0
	if wantSuccess && !connected {
		t.Fatalf("authorized VMess principal was not accepted by SOCKS client (response=%v err=%v logs=%s)", response, err, strings.TrimSpace(logs.String()))
	}
	if !wantSuccess {
		if connected {
			// SOCKS/VMess can acknowledge the local outbound before the remote
			// server finishes authentication. Prove revocation at the data plane.
			_, _ = conn.Write([]byte("revoked-vmess-account-must-not-reach-target"))
		}
		select {
		case <-echoAccepted:
			t.Fatal("revoked VMess principal reached the target")
		case <-time.After(time.Second):
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		snapshot, snapshotErr := ReadManagedSnapshot(ctx, agentRoot)
		cancel()
		if snapshotErr != nil || len(snapshot.Counters) != 1 || snapshot.Counters[0].SubjectID != "vmess-subject-b" {
			t.Fatalf("revoked VMess principal remained in the applied policy snapshot: snapshot=%+v err=%v (managed logs: %s)", snapshot, snapshotErr, managedLogs())
		}
		return
	}
	payload := []byte("agent-vmess-principal-payload")
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("VMess principal payload %q: %v (client logs: %s; managed logs: %s)", got, err, strings.TrimSpace(logs.String()), managedLogs())
	}
	select {
	case <-echoAccepted:
	case <-time.After(time.Second):
		t.Fatalf("VMess payload returned without target acceptance (managed logs: %s)", managedLogs())
	}
}

func managedLogText(logs *RawCoreLogs) string {
	logs.mu.Lock()
	defer logs.mu.Unlock()
	lines := make([]string, 0, len(logs.queue))
	for _, event := range logs.queue {
		lines = append(lines, event.Text)
	}
	return strings.Join(lines, "\n")
}
