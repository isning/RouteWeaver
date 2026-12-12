package httpapi_test

import (
	"archive/zip"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/domain"
	"routeweaver/internal/httpapi"
	"routeweaver/internal/render"
)

func TestAdminCanBrowseConfiguredXrayGeoDataCatalog(t *testing.T) {
	s, _ := makeServer(t)
	geoIP, err := controlprotocol.EncodeGeoDataArtifact("geoip.dat", testProtoField(1, testProtoField(1, []byte("private"))))
	if err != nil {
		t.Fatal(err)
	}
	attribute := testProtoField(1, []byte("cn"))
	domainMessage := testProtoField(3, attribute)
	geoSiteEntry := append(testProtoField(1, []byte("google")), testProtoField(2, domainMessage)...)
	geoSite, err := controlprotocol.EncodeGeoDataArtifact("geosite.dat", testProtoField(1, geoSiteEntry))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), httpapi.Options{
		AdminToken: "012345678901234567890123456789012345", XrayGeoData: []domain.Artifact{geoIP, geoSite},
	}))
	t.Cleanup(srv.Close)
	code, _, body := req(t, operatorClient(), "GET", srv.URL+"/api/admin/server-geodata/catalog", "", nil)
	if code != 200 {
		t.Fatalf("geodata catalog HTTP %d: %s", code, body)
	}
	var catalog struct {
		GeoIP   []string            `json:"geoip"`
		GeoSite []string            `json:"geosite"`
		Attrs   map[string][]string `json:"geositeAttributes"`
	}
	if err := json.Unmarshal([]byte(body), &catalog); err != nil || len(catalog.GeoIP) != 1 || catalog.GeoIP[0] != "private" ||
		len(catalog.GeoSite) != 1 || catalog.GeoSite[0] != "google" || len(catalog.Attrs["google"]) != 1 || catalog.Attrs["google"][0] != "cn" {
		t.Fatalf("unexpected catalog: %+v (%v)", catalog, err)
	}
}

func TestAdminCanBrowseXrayArchiveGeoData(t *testing.T) {
	archivePath := os.Getenv("ROUTEWEAVER_XRAY_ARCHIVE")
	if archivePath == "" {
		t.Skip("set ROUTEWEAVER_XRAY_ARCHIVE to a fixed Xray release archive")
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	assets := make([]domain.Artifact, 0, 2)
	for _, name := range []string{"geoip.dat", "geosite.dat"} {
		var found bool
		for _, file := range archive.File {
			if file.Name != name {
				continue
			}
			reader, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			data, readErr := io.ReadAll(io.LimitReader(reader, 16<<20))
			closeErr := reader.Close()
			if readErr != nil || closeErr != nil {
				t.Fatalf("read %s: %v %v", name, readErr, closeErr)
			}
			asset, err := controlprotocol.EncodeGeoDataArtifact(name, data)
			if err != nil {
				t.Fatalf("encode %s: %v", name, err)
			}
			assets = append(assets, asset)
			found = true
			break
		}
		if !found {
			t.Fatalf("fixed Xray archive does not contain %s", name)
		}
	}
	s, _ := makeServer(t)
	srv := httptest.NewServer(httpapi.NewWithOptions(s, render.Default(), httpapi.Options{
		AdminToken: "012345678901234567890123456789012345", XrayGeoData: assets,
	}))
	t.Cleanup(srv.Close)
	code, _, body := req(t, operatorClient(), "GET", srv.URL+"/api/admin/server-geodata/catalog", "", nil)
	if code != 200 {
		t.Fatalf("stock geodata catalog HTTP %d: %s", code, body)
	}
	var catalog struct {
		GeoIP   []string `json:"geoip"`
		GeoSite []string `json:"geosite"`
	}
	if err := json.Unmarshal([]byte(body), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.GeoIP) == 0 || len(catalog.GeoSite) == 0 || !containsString(catalog.GeoIP, "private") || !containsString(catalog.GeoSite, "google") {
		t.Fatalf("stock Xray archive produced incomplete geodata catalog (GeoIP=%d GeoSite=%d)", len(catalog.GeoIP), len(catalog.GeoSite))
	}
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(value, target) {
			return true
		}
	}
	return false
}

func testProtoField(number int, value []byte) []byte {
	var out []byte
	key := uint64(number<<3 | 2)
	for key >= 0x80 {
		out = append(out, byte(key)|0x80)
		key >>= 7
	}
	out = append(out, byte(key))
	length := uint64(len(value))
	for length >= 0x80 {
		out = append(out, byte(length)|0x80)
		length >>= 7
	}
	out = append(out, byte(length))
	return append(out, value...)
}
