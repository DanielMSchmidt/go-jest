package e2e

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danielmschmidt/go-jest/internal/config"
	"github.com/danielmschmidt/go-jest/internal/runner"
)

func TestRunAllCapturesSubtests(t *testing.T) {
	root, pkg := writeTestModule(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	result, err := runner.New(root, config.Config{}).RunAll(ctx)
	if err != nil {
		t.Fatalf("run all: %v", err)
	}
	if !contains(result.FailedTests, pkg+".TestFail") {
		t.Fatalf("expected failing test in results")
	}
	if !contains(result.ObservedTests, pkg+".TestAdd/case1") {
		t.Fatalf("expected subtest in observed list")
	}
}

func TestFocusedRunOnlyRunsSelectedTests(t *testing.T) {
	root, pkg := writeTestModule(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	result, err := runner.New(root, config.Config{}).RunPackages(ctx, runner.ModeFocused, map[string][]string{
		pkg: {"TestAdd"},
	})
	if err != nil {
		t.Fatalf("focused run: %v", err)
	}
	if len(result.FailedTests) != 0 {
		t.Fatalf("expected no failing tests, got %v", result.FailedTests)
	}
	if contains(result.ObservedTests, pkg+".TestFail") {
		t.Fatalf("did not expect TestFail to run")
	}
}

func TestRunWithProgressCallbacks(t *testing.T) {
	root, pkg := writeTestModule(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	progressCalls := 0
	outputLines := 0
	observed := 0

	_, err := runner.New(root, config.Config{}).RunPackagesWithProgress(ctx, runner.ModeFocused, map[string][]string{
		pkg: {"TestAdd"},
	}, func(update runner.ProgressUpdate) {
		progressCalls++
	}, func(update runner.OutputUpdate) {
		if update.Line != "" {
			outputLines++
		}
	}, func(update runner.ObservedUpdate) {
		if update.Test != "" {
			observed++
		}
	})
	if err != nil {
		t.Fatalf("run with progress: %v", err)
	}
	if progressCalls == 0 {
		t.Fatalf("expected progress callbacks")
	}
	if outputLines == 0 {
		t.Fatalf("expected output callbacks")
	}
	if observed == 0 {
		t.Fatalf("expected observed callbacks")
	}
}

func writeTestModule(t *testing.T) (string, string) {
	t.Helper()

	root := t.TempDir()
	module := "example.com/e2e"
	goMod := "module " + module + "\n\n" + "go 1.21\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}

	pkgDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatalf("mkdir pkg: %v", err)
	}

	testFile := `package pkg

import "testing"

func TestAdd(t *testing.T) {
	t.Run("case1", func(t *testing.T) {})
}

func TestFail(t *testing.T) {
	t.Fatalf("boom")
}
`
	if err := os.WriteFile(filepath.Join(pkgDir, "pkg_test.go"), []byte(testFile), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}

	return root, module + "/pkg"
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
