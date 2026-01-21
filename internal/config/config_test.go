package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMatchesAny(t *testing.T) {
	patterns := []string{"internal/**", "cmd/*"}
	if !MatchesAny(patterns, "internal/foo/bar") {
		t.Fatalf("expected match for internal/**")
	}
	if MatchesAny(patterns, "pkg/foo") {
		t.Fatalf("did not expect match for pkg/foo")
	}
	if !MatchesAny(patterns, "cmd/main") {
		t.Fatalf("expected match for cmd/*")
	}
}

func TestLoadMissingConfig(t *testing.T) {
	root := t.TempDir()
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(cfg.IgnorePackages) != 0 || len(cfg.IgnoreTests) != 0 || len(cfg.WatchIgnore) != 0 {
		t.Fatalf("expected empty config")
	}
}

func TestLoadInvalidConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, FileName), []byte("{bad json"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := Load(root); err == nil {
		t.Fatalf("expected error for invalid json")
	}
}

func TestLoadValidConfig(t *testing.T) {
	root := t.TempDir()
	data := `{"ignorePackages":["internal/**"],"ignoreTests":["pkg.TestFoo"],"watchIgnore":["dist/**"]}`
	if err := os.WriteFile(filepath.Join(root, FileName), []byte(data), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := Load(root)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if len(cfg.IgnorePackages) != 1 || cfg.IgnorePackages[0] != "internal/**" {
		t.Fatalf("unexpected ignore packages: %v", cfg.IgnorePackages)
	}
	if len(cfg.IgnoreTests) != 1 || cfg.IgnoreTests[0] != "pkg.TestFoo" {
		t.Fatalf("unexpected ignore tests: %v", cfg.IgnoreTests)
	}
	if len(cfg.WatchIgnore) != 1 || cfg.WatchIgnore[0] != "dist/**" {
		t.Fatalf("unexpected watch ignore: %v", cfg.WatchIgnore)
	}
}
