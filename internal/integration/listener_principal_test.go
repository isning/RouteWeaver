package integration_test

import (
	"fmt"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
)

// renderNativeServer converts legacy one-user test fixtures into the current
// per-user principal representation while preserving their effective action.
func renderNativeServer(ir domain.ServerDeploymentIR) ([]domain.Artifact, error) {
	for i := range ir.Programs {
		program := &ir.Programs[i]
		connection := &program.Listener.Connection
		for j := range program.Principals {
			if program.Principals[j].PolicyRevision == "" {
				program.Principals[j].PolicyRevision = "policy-1"
			}
			if program.Principals[j].CycleID == "" {
				program.Principals[j].CycleID = "cycle-1"
			}
		}
		// Snell's listener PSK is endpoint material; the user key is already
		// represented by the explicit principal in these fixtures.
		if connection.Protocol == "snell" {
			continue
		}
		credential := domain.PrincipalCredential{UUID: connection.UUID, Username: connection.Username, Password: connection.Password, Flow: connection.Flow}
		if connection.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(connection.Method) > 0 {
			credential.Password = ""
		}
		if (connection.Protocol == "redirect" || connection.Protocol == "tproxy" || connection.Protocol == "port-forward") && len(program.Principals) == 0 {
			program.Listener.Authentication = ""
		}
		if credential.UUID == "" && credential.Username == "" && credential.Password == "" && credential.Flow == "" {
			continue
		}
		action := program.DefaultAction
		if action.Kind == "" && len(program.Egress) > 0 {
			action = domain.ActionRef{Kind: "forward", Ref: fmt.Sprintf("egress-%d", len(program.Egress))}
		}
		if action.Kind == "" {
			action = domain.ActionRef{Kind: "direct"}
		}
		subjectID := "fixture-subject"
		if credential.Username != "" {
			subjectID = credential.Username
		}
		program.Listener.Authentication = "principals"
		program.Principals = append(program.Principals, domain.ServerPrincipal{
			SubjectID: subjectID, AccountID: "fixture-account", RouteID: "fixture-route", CredentialVersion: "fixture-v1",
			PolicyRevision: "policy-1", CycleID: "cycle-1",
			Credential: credential, Action: action,
		})
		connection.UUID, connection.Username, connection.Password, connection.Flow = "", "", "", ""
	}
	return render.DefaultServers().Render(ir)
}
