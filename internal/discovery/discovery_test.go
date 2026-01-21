package discovery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/danielmschmidt/go-jest/internal/config"
)

func TestHashPackageChangesOnFileUpdate(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.sum"), []byte("example\n"), 0o644); err != nil {
		t.Fatalf("write go.sum: %v", err)
	}

	pkgDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	filePath := filepath.Join(pkgDir, "sample_test.go")
	if err := os.WriteFile(filePath, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	disc := New(root, config.Config{})
	hash1, err := disc.hashPackage(Package{ImportPath: "example/pkg", Dir: pkgDir})
	if err != nil {
		t.Fatalf("hash package: %v", err)
	}

	if err := os.WriteFile(filePath, []byte("package pkg\n\nconst A = 1\n"), 0o644); err != nil {
		t.Fatalf("update file: %v", err)
	}

	hash2, err := disc.hashPackage(Package{ImportPath: "example/pkg", Dir: pkgDir})
	if err != nil {
		t.Fatalf("hash package: %v", err)
	}

	if hash1 == hash2 {
		t.Fatalf("expected hash to change")
	}
}

func TestListPackagesIgnoresConfig(t *testing.T) {
	disc := New("/tmp", config.Config{IgnorePackages: []string{"example/skip"}})
	disc.runCmd = func(dir string, name string, args ...string) ([]byte, error) {
		output := "example/pkg::/tmp/pkg\nexample/skip::/tmp/skip\n"
		return []byte(output), nil
	}

	pkgs, err := disc.ListPackages()
	if err != nil {
		t.Fatalf("list packages: %v", err)
	}
	if len(pkgs) != 1 || pkgs[0].ImportPath != "example/pkg" {
		t.Fatalf("unexpected packages: %+v", pkgs)
	}
}

func TestDiscoverTestsParsesListOutput(t *testing.T) {
	disc := New("/tmp", config.Config{})
	disc.runCmd = func(dir string, name string, args ...string) ([]byte, error) {
		output := "TestOne\nFuzzThing\nExampleFoo\nok example/pkg 0.01s\n"
		return []byte(output), nil
	}

	tests, err := disc.discoverTests(Package{ImportPath: "example/pkg"})
	if err != nil {
		t.Fatalf("discover tests: %v", err)
	}
	if len(tests) != 3 {
		t.Fatalf("expected 3 tests, got %v", tests)
	}
}

func TestRefreshCacheUsesCachedTests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.sum"), []byte("example\n"), 0o644); err != nil {
		t.Fatalf("write go.sum: %v", err)
	}

	pkgDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "sample_test.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	disc := New(root, config.Config{})
	hash, err := disc.hashPackage(Package{ImportPath: "example/pkg", Dir: pkgDir})
	if err != nil {
		t.Fatalf("hash package: %v", err)
	}

	callCount := 0
	disc.runCmd = func(dir string, name string, args ...string) ([]byte, error) {
		callCount++
		return []byte("TestOne\n"), nil
	}

	cache := Cache{Packages: map[string]CacheEntry{"example/pkg": {Hash: hash, Tests: []string{"TestOne"}}}}
	pkgs := []Package{{ImportPath: "example/pkg", Dir: pkgDir}}
	_, tests, _, err := disc.RefreshCache(pkgs, cache)
	if err != nil {
		t.Fatalf("refresh cache: %v", err)
	}
	if callCount != 0 {
		t.Fatalf("expected no discovery calls, got %d", callCount)
	}
	if len(tests) != 1 || tests[0] != "example/pkg.TestOne" {
		t.Fatalf("unexpected tests: %v", tests)
	}
}

func TestRefreshCacheUpdatesStaleTests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.sum"), []byte("example\n"), 0o644); err != nil {
		t.Fatalf("write go.sum: %v", err)
	}

	pkgDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "sample_test.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	disc := New(root, config.Config{})
	callCount := 0
	disc.runCmd = func(dir string, name string, args ...string) ([]byte, error) {
		callCount++
		return []byte("TestOne\n"), nil
	}

	cache := Cache{Packages: map[string]CacheEntry{"example/pkg": {Hash: "old", Tests: []string{"TestOld"}}}}
	pkgs := []Package{{ImportPath: "example/pkg", Dir: pkgDir}}
	cache, tests, _, err := disc.RefreshCache(pkgs, cache)
	if err != nil {
		t.Fatalf("refresh cache: %v", err)
	}
	if callCount != 1 {
		t.Fatalf("expected discovery call, got %d", callCount)
	}
	if len(tests) != 1 || tests[0] != "example/pkg.TestOne" {
		t.Fatalf("unexpected tests: %v", tests)
	}
	if cache.Packages["example/pkg"].Tests[0] != "TestOne" {
		t.Fatalf("expected cache updated")
	}
}
