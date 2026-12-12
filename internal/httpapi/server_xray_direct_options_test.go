package httpapi_test

import (
	"encoding/json"
	"testing"

	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestXrayFreedomDomainStrategyPersistsAndPassesDeploymentReview(t *testing.T) {
	target := render.Target{AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion}
	s, srv := makeServer(t)
	f := fleetFixtureForTarget(t, s, srv, target)
	var deployment httpapi.ServerDeployment
	if err := f.s.Get("server-deployments", f.in.DeploymentID, &deployment); err != nil {
		t.Fatal(err)
	}
	deployment.IR.Programs[0].XrayFreedom = &domain.XrayFreedomOptions{DomainStrategy: "UseIPv4"}
	saved := f.saveDeployment(t, deployment)
	url := f.srv.URL + "/api/server-deployments/" + deployment.ID
	code, rawValue, raw := req(t, operatorClient(), "GET", url, "", nil)
	if code != 200 {
		t.Fatalf("read saved direct outbound settings: %d %s", code, raw)
	}
	encoded, err := json.Marshal(rawValue)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded httpapi.ServerDeployment
	if err = json.Unmarshal(encoded, &reloaded); err != nil {
		t.Fatal(err)
	}
	if got := reloaded.IR.Programs[0].XrayFreedom; got == nil || got.DomainStrategy != "UseIPv4" {
		t.Fatalf("API round-trip changed Xray domain strategy: %+v", got)
	}
	review := requireServerValidation(t, operatorClient(), url, saved["revisionToken"].(string))
	if review["valid"] != true {
		t.Fatalf("valid Xray domain strategy did not pass review: %v", review["diagnostics"])
	}
}
