//go:build linux

package agent

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Only hand off the engine's default, revision-local cache file. DNS settings
// and remote rule sources must match before their cached data can be reused.
func singBoxCacheKey(d Desired) string {
	if d.AdapterID != ManagedSingBoxID {
		return ""
	}
	for _, artifact := range d.Artifacts {
		if artifact.Path != d.EntryFile {
			continue
		}
		var config struct {
			DNS          any
			Outbounds    any
			Experimental struct {
				Cache map[string]any `json:"cache_file"`
			}
			Route struct {
				Sets     any `json:"rule_set"`
				Resolver any `json:"default_domain_resolver"`
			}
		}
		if json.Unmarshal([]byte(artifact.Content), &config) != nil {
			return ""
		}
		cache := config.Experimental.Cache
		if cache["enabled"] != true || cache["path"] != nil && cache["path"] != "" {
			return ""
		}
		data, err := json.Marshal([]any{d.Scope, d.CoreVersion, config.DNS, config.Outbounds, config.Route, cache})
		if err != nil {
			return ""
		}
		return fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return ""
}

func copySingBoxCache(previous, next string) {
	const limit = 64 << 20
	if info, err := os.Lstat(previous); err != nil || !info.IsDir() {
		return
	}
	handle, err := unix.Open(filepath.Join(previous, "cache.db"), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	source := os.NewFile(uintptr(handle), "cache.db")
	defer source.Close()
	info, err := source.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return
	}
	temp, err := os.CreateTemp(next, ".cache-")
	if err != nil {
		return
	}
	defer os.Remove(temp.Name())
	n, copyErr := io.Copy(temp, io.LimitReader(source, limit+1))
	closeErr := temp.Close()
	if copyErr == nil && closeErr == nil && n == info.Size() {
		// A declared artifact or an existing cache takes precedence.
		_ = os.Link(temp.Name(), filepath.Join(next, "cache.db"))
	}
}
