package render_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"routeweaver/internal/domain"
	"routeweaver/internal/importer"
	"routeweaver/internal/render"
)

func TestNativeSingBoxSSHOutbound(t *testing.T) {
	key := append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"), make([]byte, 32)...)
	connection := domain.Connection{Protocol: "ssh", Host: "127.0.0.1", Port: 22, Username: "fixture", Password: "fixture-only",
		SSHHostKey: "ssh-ed25519 " + base64.StdEncoding.EncodeToString(key)}
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	ir.Programs[0].Egress = []domain.Connection{connection}
	artifacts, err := renderNativeServer(ir)
	if err != nil {
		t.Fatal(err)
	}
	nativeManagedServerTargets()[1].checkArtifacts(t, artifacts)
}

func TestSSHNodesRoundtrip(t *testing.T) {
	profile := clientProfile()
	key := append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"), make([]byte, 32)...)
	connection := domain.Connection{Protocol: "ssh", Host: "proxy.example", Port: 2222, Username: "fixture", Password: "fixture-only",
		SSHHostKey: "ssh-ed25519 " + base64.StdEncoding.EncodeToString(key)}
	key[len(key)-1] = 1
	connection.SSHHostKey += " primary key\nssh-ed25519 " + base64.StdEncoding.EncodeToString(key) + " backup key"
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	connection.SSHPrivateKeyPassphrase = "fixture-passphrase"
	block, err := ssh.MarshalPrivateKeyWithPassphrase(privateKey, "", []byte(connection.SSHPrivateKeyPassphrase))
	if err != nil {
		t.Fatal(err)
	}
	connection.SSHPrivateKey = string(pem.EncodeToMemory(block))
	connection.SSHAlgorithms = &domain.SSHAlgorithms{
		HostKeyAlgorithms: []string{"ssh-ed25519"}, Ciphers: []string{"aes128-ctr", "aes256-ctr"},
		MACs: []string{"hmac-sha2-256"}, KeyExchanges: []string{"curve25519-sha256"}, ClientVersion: "SSH-2.0-RouteWeaver_Fixture",
	}
	profile.Endpoints[1].Connection = connection
	target := render.Target{AdapterID: "sing-box", Version: render.ClientSingBoxVersion}
	result, err := render.DefaultClients().Render(profile, target, render.NodesOnly)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := render.InspectNodesOnly(target, render.NodesOnly, result.Artifacts, result.NameAllocations)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(nodes[1].ProtectedStrings(), []string{connection.Password, connection.SSHPrivateKey, connection.SSHPrivateKeyPassphrase}) {
		t.Fatal("SSH password, private key and passphrase must be protected during node inspection")
	}
	request := importer.Request{SourceID: "ssh", OwnerID: "u", SnapshotID: "snapshot", Format: "sing-box",
		Data: []byte(result.Artifacts[0].Content)}
	snapshot, err := importer.Parse(request)
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshot.Snapshot.Endpoints[1].Connection; !reflect.DeepEqual(got, connection) {
		t.Fatal("SSH connection settings changed after export and re-import")
	}
	var native struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(request.Data, &native); err != nil {
		t.Fatal(err)
	}
	outbound := native.Outbounds[1]
	hostKey, _, _ := strings.Cut(connection.SSHHostKey, "\n")
	outbound["host_key"] = hostKey
	outbound["host_key_algorithms"] = connection.SSHAlgorithms.HostKeyAlgorithms[0]
	outbound["mac"] = connection.SSHAlgorithms.MACs[0]
	outbound["kex_algorithm"] = connection.SSHAlgorithms.KeyExchanges[0]
	outbound["private_key"] = strings.Split(connection.SSHPrivateKey, "\n")
	alternate := request
	alternate.Data, err = json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err = importer.Parse(alternate)
	if err != nil {
		t.Fatal(err)
	}
	connection.SSHHostKey = hostKey
	if got := snapshot.Snapshot.Endpoints[1].Connection; !reflect.DeepEqual(got, connection) {
		t.Fatal("native SSH scalar and multiline representations changed connection settings")
	}
	delete(outbound, "server_port")
	delete(outbound, "user")
	alternate.Data, err = json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err = importer.Parse(alternate)
	if err != nil {
		t.Fatal(err)
	}
	connection.Port, connection.Username = 22, "root"
	if got := snapshot.Snapshot.Endpoints[1].Connection; !reflect.DeepEqual(got, connection) {
		t.Fatal("SSH defaults or explicitly configured connection settings changed")
	}
	for _, malformed := range []any{true, []any{"aes128-ctr", nil}, []int{1}} {
		outbound["cipher"] = malformed
		alternate.Data, err = json.Marshal(native)
		if err != nil {
			t.Fatal(err)
		}
		if parsed, err := importer.Parse(alternate); err == nil && len(parsed.Snapshot.Endpoints) != 1 {
			t.Fatal("SSH import accepted a non-string cipher entry")
		}
	}
	outbound["private_key_path"] = "/fixture/private-key"
	outbound["cipher"] = "aes128-ctr"
	alternate.Data, err = json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := importer.Parse(alternate); !errors.Is(err, importer.ErrSSHPrivateKeyPath) || strings.Contains(err.Error(), "/fixture/private-key") {
		t.Fatal("SSH file reference must be rejected without exposing the path")
	}
	delete(outbound, "private_key_path")
	const malformedKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AA=="
	for _, invalidKey := range []string{malformedKey, "command=fixture " + hostKey, "ssh-rsa " + strings.Fields(hostKey)[1]} {
		outbound["host_key"] = invalidKey
		outbound["cipher"] = "aes128-ctr"
		alternate.Data, err = json.Marshal(native)
		if err != nil {
			t.Fatal(err)
		}
		if parsed, err := importer.Parse(alternate); err == nil && len(parsed.Snapshot.Endpoints) != 1 {
			t.Fatal("SSH import accepted a malformed or option-prefixed host key")
		}
	}
	request.Data = []byte(strings.Replace(string(request.Data), `"host_key":`, `"detour": "upstream", "host_key":`, 1))
	if parsed, err := importer.Parse(request); err == nil && len(parsed.Snapshot.Endpoints) != 1 {
		t.Fatal("SSH import silently discarded the outbound detour")
	}
}

func TestSingBoxSSHKeyFilesAreScopedToEachListener(t *testing.T) {
	ir := serverIR(render.ServerAdapterManagedSingBox, render.ManagedSingBoxVersion)
	first := ir.Programs[0]
	first.Egress = nil
	key := append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"), make([]byte, 32)...)
	for i, id := range []string{"entry", "sibling"} {
		_, privateKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		block, err := ssh.MarshalPrivateKey(privateKey, "")
		if err != nil {
			t.Fatal(err)
		}
		program := first
		program.Listener.ID = id
		program.Listener.Connection.Port += i
		setTestListenerPrincipal(&program, domain.PrincipalCredential{Username: "u-" + id, Password: "pw-1"})
		program.Principals[0].SubjectID = "u-" + id
		program.Connectors = []domain.ServerConnector{{ID: "ssh", Connection: domain.Connection{
			Host: "127.0.0.1", Port: 22, Protocol: "ssh", Username: "fixture",
			SSHHostKey: "ssh-ed25519 " + base64.StdEncoding.EncodeToString(key), SSHPrivateKey: string(pem.EncodeToMemory(block)),
		}}}
		program.DefaultAction = domain.ActionRef{Kind: "forward", Ref: "ssh"}
		if i == 0 {
			ir.Programs[0] = program
		} else {
			ir.Programs = append(ir.Programs, program)
		}
	}
	files, err := render.DefaultServers().Render(ir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 4 || strings.Contains(files[0].Content, "BEGIN OPENSSH PRIVATE KEY") {
		t.Fatalf("expected config, entry-policy, and two separately packaged SSH keys, got %d files", len(files))
	}
	for _, program := range ir.Programs {
		path := "ssh-keys/" + program.Listener.ID + "/ssh.pem"
		expectedPath := program.Instance.ID + "/" + path
		found := false
		for _, f := range files {
			if f.Path == expectedPath && f.Content == program.Connectors[0].Connection.SSHPrivateKey {
				found = true
				break
			}
		}
		if !found || !strings.Contains(files[0].Content, `"private_key_path": "`+path+`"`) {
			t.Fatalf("listener %s did not retain its own SSH key file", program.Listener.ID)
		}
	}
}
