package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"

	"routeweaver/internal/controlprotocol"
	"routeweaver/internal/resources"
)

func TestLoadXrayGeoDataFromPinnedHTTPS(t *testing.T) {
	body := []byte{1, 2, 3}
	source := xrayGeoDataSource{name: "geosite.dat", url: "https://example.test/geosite.dat", sha256: fmt.Sprintf("%x", sha256.Sum256(body))}
	fetch := func(_ context.Context, url string) (resources.Result, error) {
		if url != source.url {
			t.Fatalf("unexpected source %q", url)
		}
		return resources.Result{Body: body}, nil
	}
	want, err := controlprotocol.EncodeGeoDataArtifact(source.name, body)
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadXrayGeoData(context.Background(), fetch, []xrayGeoDataSource{source})
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("unexpected downloadable artifact: %v", err)
	}
	changed := source
	changed.sha256 = fmt.Sprintf("%x", sha256.Sum256([]byte("changed")))
	got, err = loadXrayGeoData(context.Background(), fetch, []xrayGeoDataSource{source, changed})
	if err == nil || len(got) != 0 {
		t.Fatal("a checksum mismatch did not reject the entire geodata package")
	}
	got, err = loadXrayGeoData(context.Background(), func(context.Context, string) (resources.Result, error) {
		return resources.Result{}, resources.ErrFetch
	}, []xrayGeoDataSource{source})
	if err == nil || len(got) != 0 {
		t.Fatal("a failed download produced a geodata artifact")
	}
}
