package tui

import "testing"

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
