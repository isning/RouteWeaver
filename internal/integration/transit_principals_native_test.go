//go:build linux

package integration_test

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"routeweaver/internal/agent"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// Authenticated transit must authenticate each edge independently and must
// stop forwarding after the account's principals are removed from every hop.
func TestNativeThreeHopXrayTransitUsesPerHopCredentials(t *testing.T) {
	binary := os.Getenv("ROUTEWEAVER_MANAGED_XRAY_BIN")
	if binary == "" || !strings.Contains(","+os.Getenv("ROUTEWEAVER_NATIVE_PROCESS_TESTS")+",", ",xray,") {
		t.Skip("requires explicit managed Xray binary and local Xray process opt-in")
	}
	if _, err := os.Stat(binary); err != nil {
		t.Skipf("managed Xray binary unavailable: %v", err)
	}
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	freePort := func() int {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		return listener.Addr().(*net.TCPAddr).Port
	}
	entryPort, middlePort, exitPort := freePort(), freePort(), freePort()
	entryUUID := "00000000-0000-4000-8000-000000000101"
	middleUUID := "00000000-0000-4000-8000-000000000102"
	exitUUID := "00000000-0000-4000-8000-000000000103"
	entryListener := domain.ManagedEndpoint{ID: "entry-listener", InstanceID: "entry-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: entryPort}}
	middleListener := domain.ManagedEndpoint{ID: "middle-listener", InstanceID: "middle-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: middlePort}}
	exitListener := domain.ManagedEndpoint{ID: "exit-listener", InstanceID: "exit-core", Authentication: "principals", Connection: domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: exitPort}}
	entryToMiddle := domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: middlePort, UUID: middleUUID}
	middleToExit := domain.Connection{Protocol: "vless", Host: "127.0.0.1", Port: exitPort, UUID: exitUUID}
	principal := func(uuid string, action domain.ActionRef) domain.ServerPrincipal {
		return domain.ServerPrincipal{SubjectID: "account-one", AccountID: "account-one", RouteID: "three-hop-route", CredentialVersion: "v1", PolicyRevision: "policy-1", CycleID: "cycle-1", Credential: domain.PrincipalCredential{UUID: uuid}, Action: action}
	}
	programs := []domain.ServerProgram{
		{
			Instance: domain.CoreInstance{ID: "entry-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
			Listener: entryListener, DefaultAction: domain.ActionRef{Kind: "reject"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			Connectors:        []domain.ServerConnector{{ID: "transit-account-one-middle", Connection: entryToMiddle}},
			Principals:        []domain.ServerPrincipal{principal(entryUUID, domain.ActionRef{Kind: "forward", Ref: "transit-account-one-middle"})},
		},
		{
			Instance: domain.CoreInstance{ID: "middle-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
			Listener: middleListener, DefaultAction: domain.ActionRef{Kind: "reject"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			Connectors:        []domain.ServerConnector{{ID: "transit-account-one-exit", Connection: middleToExit}},
			Principals:        []domain.ServerPrincipal{principal(middleUUID, domain.ActionRef{Kind: "forward", Ref: "transit-account-one-exit"})},
		},
		{
			Instance: domain.CoreInstance{ID: "exit-core", HostID: "local-host", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
			Listener: exitListener, DefaultAction: domain.ActionRef{Kind: "direct"},
			DestinationPolicy: &domain.DestinationPolicy{AllowCIDRs: []string{"127.0.0.1/32"}},
			Principals:        []domain.ServerPrincipal{principal(exitUUID, domain.ActionRef{Kind: "direct"})},
		},
	}
	appliers := make(map[string]func(uint64, []domain.Artifact) (agent.State, error), len(programs))
	for _, program := range programs {
		apply, _ := openOwnedFixtureCore(t, program.Instance.ID, program.Instance.AdapterID, program.Instance.Version, binary)
		appliers[program.Instance.ID] = apply
	}
	applyPrograms := func(generation uint64) {
		t.Helper()
		artifacts, err := renderNativeServer(domain.ServerDeploymentIR{
			SchemaVersion: "1.0", ID: "three-hop-transit", TopologyRevision: fmt.Sprintf("revision-%d", generation), Programs: programs,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, program := range programs {
			var material []domain.Artifact
			prefix := program.Instance.ID + "/"
			for _, artifact := range artifacts {
				if strings.HasPrefix(artifact.Path, prefix) {
					artifact.Path = strings.TrimPrefix(artifact.Path, prefix)
					material = append(material, artifact)
				}
			}
			state, err := appliers[program.Instance.ID](generation, material)
			requireOwnedActivation(t, program.Instance.ID, state, err)
		}
	}
	applyPrograms(1)
	entryAddress := fmt.Sprintf("127.0.0.1:%d", entryPort)
	if conn, err := dialPrincipalProof(entryAddress, echo.Addr().(*net.TCPAddr).Port, entryUUID); err != nil {
		t.Fatalf("three-hop authenticated request: %v", err)
	} else {
		_ = conn.Close()
	}
	if conn, err := dialPrincipalProof(entryAddress, echo.Addr().(*net.TCPAddr).Port, "00000000-0000-4000-8000-000000000199"); err == nil {
		_ = conn.Close()
		t.Fatal("unissued entry credential traversed the authenticated path")
	}
	replacementUUIDs := []string{
		"00000000-0000-4000-8000-000000000201",
		"00000000-0000-4000-8000-000000000202",
		"00000000-0000-4000-8000-000000000203",
	}
	for i := range programs {
		programs[i].Principals[0].SubjectID = "account-two"
		programs[i].Principals[0].AccountID = "account-two"
		programs[i].Principals[0].Credential.UUID = replacementUUIDs[i]
		programs[i].Principals[0].Action = domain.ActionRef{Kind: "direct"}
	}
	applyPrograms(2)
	if conn, err := dialPrincipalProof(entryAddress, echo.Addr().(*net.TCPAddr).Port, entryUUID); err == nil {
		_ = conn.Close()
		t.Fatal("revoked account continued through the three-hop route")
	}
}
