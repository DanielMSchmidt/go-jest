package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/danielmschmidt/go-jest/internal/config"
	"github.com/danielmschmidt/go-jest/internal/discovery"
	"github.com/danielmschmidt/go-jest/internal/runner"
)

func TestDiscoveryAgainstRepo(t *testing.T) {
	root := findRepoRoot(t)
	if !hasModuleName(t, root, "github.com/danielmschmidt/go-jest") {
		t.Skip("unexpected module name")
	}

	disc := discovery.New(root, config.Config{})
	cache, err := disc.LoadCache()
	if err != nil {
		t.Fatalf("load cache: %v", err)
	}

	packages, err := disc.ListPackages()
	if err != nil {
		t.Fatalf("list packages: %v", err)
	}

	cache, tests, _, err := disc.RefreshCache(packages, cache)
	if err != nil {
		t.Fatalf("refresh cache: %v", err)
	}

	if err := disc.SaveCache(cache); err != nil {
		t.Fatalf("save cache: %v", err)
	}

	if len(packages) == 0 {
		t.Fatalf("expected packages")
	}
	if len(tests) == 0 {
		t.Fatalf("expected tests")
	}

	if !contains(tests, "github.com/danielmschmidt/go-jest/internal/config.TestMatchesAny") {
		t.Fatalf("expected config test in discovery")
	}
}

func TestRunnerFocusedAgainstRepo(t *testing.T) {
	root := findRepoRoot(t)
	if !hasModuleName(t, root, "github.com/danielmschmidt/go-jest") {
		t.Skip("unexpected module name")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	testRunner := runner.New(root, config.Config{})
	testsByPkg := map[string][]string{
		"github.com/danielmschmidt/go-jest/internal/config": {"TestMatchesAny"},
	}

	result, err := testRunner.RunPackages(ctx, runner.ModeFocused, testsByPkg)
	if err != nil {
		t.Fatalf("run packages: %v", err)
	}

	if result.FailedCount != 0 || len(result.FailedTests) != 0 {
		t.Fatalf("expected no failures, got %v", result.FailedTests)
	}
}

func findRepoRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find repo root")
		}
		dir = parent
	}
}

func hasModuleName(t *testing.T, root string, expected string) bool {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module ")) == expected
		}
	}

	return false
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
