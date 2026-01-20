package discovery

import (
	"os"
	"path/filepath"
	"testing"

	"go-jest/internal/config"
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
