//go:build linux

package agent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSingBoxCacheCompatibility(t *testing.T) {
	d := testDesired(t, 1)
	d.AdapterID, d.CoreVersion = ManagedSingBoxID, ManagedSingBoxVersion
	const config = `{"inbounds":[{"tag":"entry"}],"dns":{"final":"system"},"route":{"rule_set":[{"tag":"first"}]},"experimental":{"cache_file":{"enabled":true,"store_dns":true}}}`
	d.Artifacts[0].Content = config
	key := singBoxCacheKey(d)
	if key == "" {
		t.Fatal("default enabled cache is not eligible")
	}
	d.Generation++
	d.Artifacts[0].Content = strings.Replace(config, `"tag":"entry"`, `"tag":"new-entry"`, 1)
	if singBoxCacheKey(d) != key {
		t.Fatal("an unrelated listener edit discarded a compatible cache")
	}
	for _, tc := range []struct{ name, from, to string }{
		{"DNS resolver", `"final":"system"`, `"final":"other"`},
		{"rule resource", `"tag":"first"`, `"tag":"second"`},
		{"cache identifier", `"enabled":true`, `"enabled":true,"cache_id":"new-cache"`},
		{"cache policy", `"store_dns":true`, `"store_dns":false`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.Artifacts[0].Content = strings.Replace(config, tc.from, tc.to, 1)
			if candidate := singBoxCacheKey(d); candidate == "" || candidate == key {
				t.Fatal("changed setting did not create a distinct cache key")
			}
		})
	}
	for _, cache := range []string{`{"enabled":false}`, `{"enabled":true,"path":"custom.db"}`} {
		d.Artifacts[0].Content = `{"experimental":{"cache_file":` + cache + `}}`
		if singBoxCacheKey(d) != "" {
			t.Fatalf("ineligible cache policy %s produced a key", cache)
		}
	}
	d.Artifacts[0].Content = config
	d.CoreVersion = "1.14.3"
	if singBoxCacheKey(d) == key {
		t.Fatal("a different core version reused the cache key")
	}
	d.CoreVersion = "1.14.4"
	d.Scope.EnrollmentEpoch = "new-enrollment"
	if singBoxCacheKey(d) == key {
		t.Fatal("a different enrollment reused the cache key")
	}
}

func TestSingBoxCacheHandoffDoesNotOverwriteOrFollowLinks(t *testing.T) {
	prior, next := t.TempDir(), t.TempDir()
	source := filepath.Join(prior, "cache.db")
	destination := filepath.Join(next, "cache.db")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, want string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != want {
			t.Fatalf("cache content %q: %v", data, err)
		}
	}
	write(source, "original")
	copySingBoxCache(prior, next)
	check(destination, "original")
	write(source, "changed")
	copySingBoxCache(prior, next)
	check(destination, "original")
	check(source, "changed")

	linkedStage, cleanStage := t.TempDir(), t.TempDir()
	if err := os.Symlink(source, filepath.Join(linkedStage, "cache.db")); err != nil {
		t.Fatal(err)
	}
	copySingBoxCache(linkedStage, cleanStage)
	if _, err := os.Lstat(filepath.Join(cleanStage, "cache.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("symlink source was copied: %v", err)
	}
}
