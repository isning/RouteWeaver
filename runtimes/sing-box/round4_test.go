package managedsingbox

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestValidateCompiledOptionsRejectsLogOutputAndCacheFilePath(t *testing.T) {
	t.Run("log output", func(t *testing.T) {
		opts := option.Options{
			Log: &option.LogOptions{Output: "/tmp/sing-box.log", Level: "warn"},
		}
		if err := validateCompiledOptions(opts); err == nil {
			t.Fatal("expected validateCompiledOptions to reject non-empty log.output")
		}
	})

	t.Run("cache_file path", func(t *testing.T) {
		opts := option.Options{
			Experimental: &option.ExperimentalOptions{
				CacheFile: &option.CacheFileOptions{Enabled: true, Path: "/tmp/cache.db"},
			},
		}
		if err := validateCompiledOptions(opts); err == nil {
			t.Fatal("expected validateCompiledOptions to reject non-empty experimental.cache_file.path")
		}
	})

	t.Run("empty cache_file path allowed", func(t *testing.T) {
		opts := option.Options{
			Log: &option.LogOptions{Level: "warn"},
			Experimental: &option.ExperimentalOptions{
				CacheFile: &option.CacheFileOptions{Enabled: true, Path: ""},
			},
		}
		if err := validateCompiledOptions(opts); err != nil {
			t.Fatalf("expected empty cache_file.path and log.output to pass, got %v", err)
		}
	})
}

func TestSafeLogOptionsForcesEmptyOutput(t *testing.T) {
	in := &option.LogOptions{Disabled: false, Output: "/tmp/leak.log", Level: "info"}
	out := safeLogOptions(in)
	if out.Output != "" {
		t.Fatalf("expected safeLogOptions to force empty Output, got %q", out.Output)
	}
	if out.Level != "info" {
		t.Fatalf("expected safeLogOptions to preserve Level, got %q", out.Level)
	}
	if in.Output != "/tmp/leak.log" {
		t.Fatal("expected safeLogOptions not to mutate input")
	}
}
