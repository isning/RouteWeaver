package importer

import (
	"strings"
	"testing"
)

func TestParseXrayProfileImportsSingleDNSUpstream(t *testing.T) {
	content := `{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}}],"dns":{"servers":["tcp://1.1.1.1:5353"]}}`
	profile, warnings, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-dns-import", Name: "DNS", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) != 1 || profile.Runtime.DNS.Servers[0].Type != "tcp" || profile.Runtime.DNS.Servers[0].Address != "1.1.1.1" || profile.Runtime.DNS.Servers[0].Port != 5353 || profile.Runtime.DNS.Final != profile.Runtime.DNS.Servers[0].ID {
		t.Fatalf("Xray DNS upstream was not preserved: %+v", profile.Runtime.DNS)
	}
	for _, warning := range warnings {
		for _, section := range warning.Sections {
			if section == "DNS" {
				t.Fatalf("imported DNS was still reported as omitted: %+v", warnings)
			}
		}
	}
}

func TestParseXrayProfileRejectsDNSSelectionItCannotPreserve(t *testing.T) {
	multi := `{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}}],"dns":{"servers":["1.1.1.1","8.8.8.8"]}}`
	profile, _, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-dns-import", Name: "DNS", OwnerID: "alice", Revision: "r1", Content: []byte(multi),
	})
	if err != nil || profile.Runtime.DNS == nil || len(profile.Runtime.DNS.Servers) == 0 || profile.Runtime.DNS.Servers[0].Address != "1.1.1.1" {
		t.Fatalf("expected multi-server Xray DNS to take first server as primary: err=%v runtime=%+v", err, profile.Runtime)
	}
	cases := []struct {
		name, config string
	}{
		{"domain selector", `{"servers":[{"address":"1.1.1.1","domains":["domain:example.org"]}]}`},
		{"response IP selector", `{"servers":[{"address":"1.1.1.1","expectedIPs":["geoip:private"]}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content := `{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}}],"dns":` + tc.config + `}`
			_, _, err := ParseXrayProfile(ClientProfileImportRequest{
				ProfileID: "xray-dns-import", Name: "DNS", OwnerID: "alice", Revision: "r1", Content: []byte(content),
			})
			if err == nil || !strings.Contains(err.Error(), "DNS") {
				t.Fatalf("accepted unrepresentable Xray DNS behavior: %v", err)
			}
		})
	}
}

func TestParseXrayProfileRejectsDNSBootstrapHostname(t *testing.T) {
	content := `{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}}],"dns":{"servers":["dns.example.org"]}}`
	_, _, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-dns-import", Name: "DNS", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err == nil || !strings.Contains(err.Error(), "IP literal") {
		t.Fatalf("accepted an Xray DNS bootstrap hostname: %v", err)
	}
}

func TestParseXrayProfileRejectsUnsupportedDNSTransport(t *testing.T) {
	content := `{"outbounds":[{"tag":"direct","protocol":"freedom","settings":{}}],"dns":{"servers":["tls://1.1.1.1"]}}`
	_, _, err := ParseXrayProfile(ClientProfileImportRequest{
		ProfileID: "xray-dns-import", Name: "DNS", OwnerID: "alice", Revision: "r1", Content: []byte(content),
	})
	if err == nil || !strings.Contains(err.Error(), "DNS transport") {
		t.Fatalf("accepted DNS transport unsupported by target Xray renderer: %v", err)
	}
}
