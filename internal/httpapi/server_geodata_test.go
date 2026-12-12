package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"testing"
)

func TestXrayGeoCatalogReadsGeoIPAndGeoSiteCodes(t *testing.T) {
	if !validGeoCode("BYTEDANCE-AI-!CN") || validGeoCode("!") {
		t.Fatal("geodata codes must allow meaningful exclamation-mark categories")
	}
	geoIP := protoMessage(protoBytes(1, protoBytes(1, []byte("private"))))
	geoSiteEntry := protoBytes(1, []byte("google"))
	geoSiteEntry = append(geoSiteEntry, protoBytes(2, protoBytes(3, protoBytes(1, []byte("cn"))))...)
	geoSite := protoMessage(protoBytes(1, geoSiteEntry))
	geoIPCodes, err := xrayGeoCodes(geoIP)
	if err != nil || len(geoIPCodes) != 1 || geoIPCodes[0] != "private" {
		t.Fatalf("GeoIP categories: %v, %v", geoIPCodes, err)
	}
	geoSiteCodes, attrs, err := xrayGeoSiteCodes(geoSite)
	if err != nil || len(geoSiteCodes) != 1 || geoSiteCodes[0] != "google" || !bytes.Equal([]byte(attrs["google"][0]), []byte("cn")) {
		t.Fatalf("GeoSite categories: %v %v, %v", geoSiteCodes, attrs, err)
	}
}

func TestXrayGeoCatalogRejectsMalformedAndOversizedCategories(t *testing.T) {
	for _, data := range [][]byte{{0}, protoMessage(protoBytes(1, protoBytes(1, []byte("bad code"))))} {
		if _, err := xrayGeoCodes(data); err == nil {
			t.Fatalf("accepted invalid geodata %x", data)
		}
	}
	var oversized []byte
	for index := 0; index <= 20000; index++ {
		oversized = append(oversized, protoBytes(1, protoBytes(1, []byte(fmt.Sprintf("code%d", index))))...)
	}
	if _, err := xrayGeoCodes(oversized); err == nil {
		t.Fatal("accepted more than 20,000 geodata categories")
	}
}

func protoMessage(fields ...[]byte) []byte {
	var out []byte
	for _, field := range fields {
		out = append(out, field...)
	}
	return out
}

func protoBytes(number int, value []byte) []byte {
	var out []byte
	out = appendProtoVarint(out, uint64(number<<3|2))
	out = appendProtoVarint(out, uint64(len(value)))
	return append(out, value...)
}

func appendProtoVarint(out []byte, value uint64) []byte {
	for value >= 0x80 {
		out = append(out, byte(value)|0x80)
		value >>= 7
	}
	return append(out, byte(value))
}

func TestManagedXrayGeoDataDeploymentAndDesiredValidation(t *testing.T) {
	geoIP := protoMessage(protoBytes(1, protoBytes(1, []byte("cn"))))
	geoArtifact, err := controlprotocol.EncodeGeoDataArtifact("geoip.dat", geoIP)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{opts: Options{XrayGeoData: []domain.Artifact{geoArtifact}}}
	ir := domain.ServerDeploymentIR{
		SchemaVersion:    "1.0",
		ID:               "dep-geo",
		TopologyRevision: "r1",
		Programs: []domain.ServerProgram{{
			Instance: domain.CoreInstance{ID: "core-mx", HostID: "host-1", AdapterID: render.ServerAdapterManagedXray, Version: render.ManagedXrayVersion},
			Listener: domain.ManagedEndpoint{ID: "entry-1", InstanceID: "core-mx", Authentication: "principals", Connection: domain.Connection{Host: "127.0.0.1", Port: 18443, Protocol: "vless"}},
			Rules:    []domain.PolicyRule{{ID: "geo", Match: domain.MatchExpression{Op: "geoip", Value: "cn"}, Action: domain.ActionRef{Kind: "direct"}}},
		}},
	}
	geoMap, err := s.xrayGeoDataForDeployment(ir)
	if err != nil || len(geoMap["core-mx"]) != 1 || geoMap["core-mx"][0].Path != "geoip.dat" {
		t.Fatalf("expected managed-xray geoip.dat artifact, got %+v err=%v", geoMap, err)
	}
	cfgArtifact := domain.Artifact{Path: "config.json", Content: `{}`}
	policyArtifact := domain.Artifact{Path: "entry-policy.json", Content: `{}`}
	scope := controlprotocol.Scope{NodeID: "host-1", InstanceID: "core-mx", EnrollmentEpoch: "epoch"}
	artifacts := []domain.Artifact{cfgArtifact, policyArtifact, geoArtifact}
	digest, err := controlprotocol.ArtifactDigest(artifacts)
	if err != nil {
		t.Fatal(err)
	}
	desired := controlprotocol.Desired{
		Scope:       scope,
		AdapterID:   render.ServerAdapterManagedXray,
		CoreVersion: render.ManagedXrayVersion,
		Generation:  1,
		RevisionID:  "rev-1",
		OperationID: "op-1",
		EntryFile:   "config.json",
		Artifacts:   artifacts,
		Digest:      digest,
	}
	if err := controlprotocol.ValidateDesired(desired, scope); err != nil {
		t.Fatalf("managed-xray desired validation rejected encoded geodata: %v", err)
	}
}

func TestServerGeoDataCatalogCachesStaticGeodata(t *testing.T) {
	geoIP := protoMessage(protoBytes(1, protoBytes(1, []byte("cn"))))
	geoSiteEntry := protoBytes(1, []byte("google"))
	geoSiteEntry = append(geoSiteEntry, protoBytes(2, protoBytes(3, protoBytes(1, []byte("cn"))))...)
	geoSite := protoMessage(protoBytes(1, geoSiteEntry))
	geoIPArt, err := controlprotocol.EncodeGeoDataArtifact("geoip.dat", geoIP)
	if err != nil {
		t.Fatal(err)
	}
	geoSiteArt, err := controlprotocol.EncodeGeoDataArtifact("geosite.dat", geoSite)
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithOptions(subscriptionTestStore(t), render.Default(), Options{
		AdminToken:  subscriptionTestAdmin,
		XrayGeoData: []domain.Artifact{geoIPArt, geoSiteArt},
	})
	for range 2 {
		r := httptest.NewRequest(http.MethodGet, "/api/admin/server-geodata/catalog", nil)
		r.Header.Set("Authorization", "Bearer "+subscriptionTestAdmin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("catalog status: %d %s", w.Code, w.Body.String())
		}
		var cat xrayGeoCatalog
		if err := json.Unmarshal(w.Body.Bytes(), &cat); err != nil {
			t.Fatal(err)
		}
		if len(cat.GeoIP) != 1 || cat.GeoIP[0] != "cn" || len(cat.GeoSite) != 1 || cat.GeoSite[0] != "google" || len(cat.Attrs["google"]) != 1 || cat.Attrs["google"][0] != "cn" {
			t.Fatalf("unexpected cached catalog: %+v", cat)
		}
	}
}
