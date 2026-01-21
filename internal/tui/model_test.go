package tui

import (
	"strings"
	"testing"

	"github.com/danielmschmidt/go-jest/internal/runner"
)

func TestRenderProgressBarClampsCounts(t *testing.T) {
	model := Model{
		tests:       make([]string, 5),
		passedCount: 7,
		failedCount: 3,
		width:       40,
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("renderProgressBar panicked: %v", recovered)
		}
	}()

	output := model.renderProgressBar(40)
	if output == "" {
		t.Fatalf("expected progress bar output")
	}
}

func TestRenderProgressBarZeroTests(t *testing.T) {
	model := Model{width: 20}
	output := model.renderProgressBar(20)
	if output == "" {
		t.Fatalf("expected output for zero tests")
	}
}

func TestRenderProgressBarSmallWidth(t *testing.T) {
	model := Model{
		tests:       make([]string, 3),
		passedCount: 1,
		failedCount: 1,
		width:       8,
	}

	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("renderProgressBar panicked: %v", recovered)
		}
	}()

	output := model.renderProgressBar(8)
	if output == "" {
		t.Fatalf("expected output for small width")
	}
}

func TestSubstringFilter(t *testing.T) {
	term := "add"
	targets := []string{"testAddWithSimpleNumbers", "TestSubtract"}
	ranks := substringFilter(term, targets)
	if len(ranks) != 1 {
		t.Fatalf("expected 1 match, got %d", len(ranks))
	}
	if ranks[0].Index != 0 {
		t.Fatalf("expected first target to match")
	}
}

func TestSubstringFilterCaseInsensitive(t *testing.T) {
	term := "ADD"
	targets := []string{"testaddwithsimpleNumbers", "other"}
	ranks := substringFilter(term, targets)
	if len(ranks) != 1 {
		t.Fatalf("expected 1 match, got %d", len(ranks))
	}
	if ranks[0].Index != 0 {
		t.Fatalf("expected first target to match")
	}
}

func TestModeLabel(t *testing.T) {
	model := Model{mode: runner.ModeAll}
	if model.modeLabel() != "all" {
		t.Fatalf("unexpected label: %s", model.modeLabel())
	}
	model.runningSingle = true
	if model.modeLabel() != "single" {
		t.Fatalf("expected single label")
	}
}

func TestProgressCountsFocused(t *testing.T) {
	model := Model{
		mode:       runner.ModeFocused,
		focusTests: []string{"pkg.TestOne", "pkg.TestTwo"},
		statusHistory: map[string]status{
			"pkg.TestOne": statusPassing,
			"pkg.TestTwo": statusFailing,
		},
	}
	passed, failed, total := model.progressCounts()
	if passed != 1 || failed != 1 || total != 2 {
		t.Fatalf("unexpected counts: %d %d %d", passed, failed, total)
	}
}

func TestBuildCommandForTests(t *testing.T) {
	model := Model{}
	command := model.buildCommandForTests([]string{"example/pkg.TestOne", "example/other.TestTwo"})
	if command == "" {
		t.Fatalf("expected command")
	}
	if !strings.Contains(command, "go test -json -v example/pkg") {
		t.Fatalf("expected package command, got %s", command)
	}
}

func TestRemoveFailure(t *testing.T) {
	model := Model{
		baseFailures:  []string{"pkg.TestOne", "pkg.TestTwo"},
		errorList:     []string{"pkg.TestOne", "pkg.TestTwo"},
		expanded:      map[string]bool{"pkg.TestOne": true},
		statuses:      map[string]status{"pkg.TestOne": statusFailing},
		statusHistory: map[string]status{"pkg.TestOne": statusFailing},
		errorCursor:   1,
	}
	model.removeFailure("pkg.TestTwo")
	if len(model.errorList) != 1 || model.errorList[0] != "pkg.TestOne" {
		t.Fatalf("unexpected error list: %v", model.errorList)
	}
}
