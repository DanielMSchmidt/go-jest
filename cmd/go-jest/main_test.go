package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveRootUsesArg(t *testing.T) {
	root := t.TempDir()
	resolved, err := resolveRoot([]string{root})
	if err != nil {
		t.Fatalf("resolve root: %v", err)
	}
	resolved, _ = filepath.EvalSymlinks(resolved)
	abs, _ := filepath.EvalSymlinks(root)
	if resolved != abs {
		t.Fatalf("expected %s, got %s", abs, resolved)
	}
}

func TestResolveRootUsesCwd(t *testing.T) {
	root := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() {
		_ = os.Chdir(prev)
	}()
	if err := os.Chdir(root); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	resolved, err := resolveRoot(nil)
	if err != nil {
		t.Fatalf("resolve root: %v", err)
	}
	resolved, _ = filepath.EvalSymlinks(resolved)
	abs, _ := filepath.EvalSymlinks(root)
	if resolved != abs {
		t.Fatalf("expected %s, got %s", abs, resolved)
	}
}
