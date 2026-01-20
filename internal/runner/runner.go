package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"go-jest/internal/config"
)

type Mode string

const (
	ModeAll         Mode = "all"
	ModeOnlyFailing Mode = "onlyFailing"
	ModeFocused     Mode = "focused"
)

type Runner struct {
	Root   string
	Config config.Config
}

type RunResult struct {
	Mode         Mode
	StartedAt    time.Time
	FinishedAt   time.Time
	FailedTests  []string
	PackageFails []string
	PassedCount  int
	FailedCount  int
	Output       []string
	FocusedTests []string
	OnlyFailing  bool
}

type testEvent struct {
	Action  string  `json:"Action"`
	Package string  `json:"Package"`
	Test    string  `json:"Test"`
	Output  string  `json:"Output"`
	Elapsed float64 `json:"Elapsed"`
}

func New(root string, cfg config.Config) *Runner {
	return &Runner{Root: root, Config: cfg}
}

func (r *Runner) RunAll(ctx context.Context) (RunResult, error) {
	return r.run(ctx, ModeAll, []string{"./..."}, nil)
}

func (r *Runner) RunPackages(ctx context.Context, mode Mode, testsByPackage map[string][]string) (RunResult, error) {
	var results RunResult
	results.Mode = mode
	results.StartedAt = time.Now()
	results.FocusedTests = flattenTests(testsByPackage)

	failedSet := map[string]struct{}{}
	pkgFailSet := map[string]struct{}{}

	for pkg, tests := range testsByPackage {
		if len(tests) == 0 {
			continue
		}
		regex := buildRegex(tests)
		res, err := r.run(ctx, mode, []string{pkg}, regex)
		if err != nil {
			results.Output = append(results.Output, res.Output...)
			return results, err
		}
		for _, test := range res.FailedTests {
			failedSet[test] = struct{}{}
		}
		for _, pkgFail := range res.PackageFails {
			pkgFailSet[pkgFail] = struct{}{}
		}
		results.PassedCount += res.PassedCount
		results.FailedCount += res.FailedCount
		results.Output = append(results.Output, res.Output...)
	}

	results.FinishedAt = time.Now()
	results.FailedTests = keys(failedSet)
	results.PackageFails = keys(pkgFailSet)
	sort.Strings(results.FailedTests)
	sort.Strings(results.PackageFails)
	return results, nil
}

func (r *Runner) run(ctx context.Context, mode Mode, packages []string, regex *regexp.Regexp) (RunResult, error) {
	args := append([]string{"test", "-json"}, packages...)
	if regex != nil {
		args = append(args, "-run", regex.String())
	}

	res := RunResult{Mode: mode, StartedAt: time.Now()}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = r.Root
	output, err := cmd.CombinedOutput()
	res.Output = parseOutput(output)
	failedTests, pkgFails, passedCount, failedCount := parseTestEvents(res.Output)
	res.FailedTests = failedTests
	res.PackageFails = pkgFails
	res.PassedCount = passedCount
	res.FailedCount = failedCount
	res.FinishedAt = time.Now()

	if err != nil {
		if errors.Is(err, context.Canceled) {
			return res, err
		}
		return res, fmt.Errorf("go test failed: %w", err)
	}

	return res, nil
}

func parseOutput(output []byte) []string {
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}

func parseTestEvents(lines []string) ([]string, []string, int, int) {
	failedTests := map[string]struct{}{}
	pkgFails := map[string]struct{}{}
	lastRunning := map[string]string{}
	passedCount := 0
	failedCount := 0

	for _, line := range lines {
		var event testEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}

		if event.Action == "run" && event.Test != "" {
			lastRunning[event.Package] = event.Test
		}

		if event.Output != "" {
			output := strings.TrimSpace(event.Output)
			if strings.HasPrefix(output, "=== RUN") {
				parts := strings.Fields(output)
				if len(parts) >= 3 {
					lastRunning[event.Package] = parts[2]
				}
			}

			if strings.Contains(output, "panic:") || strings.Contains(output, "fatal error") {
				testName := event.Test
				if testName == "" {
					testName = lastRunning[event.Package]
				}
				if testName != "" {
					failedTests[event.Package+"."+testName] = struct{}{}
					failedCount++
				} else if event.Package != "" {
					pkgFails[event.Package] = struct{}{}
				}
			}
		}

		if event.Action == "pass" && event.Test != "" {
			passedCount++
		}

		if event.Action == "fail" {
			if event.Test != "" {
				failedTests[event.Package+"."+event.Test] = struct{}{}
				failedCount++
			} else if event.Package != "" {
				pkgFails[event.Package] = struct{}{}
			}
		}
	}

	return keys(failedTests), keys(pkgFails), passedCount, failedCount
}

func buildRegex(tests []string) *regexp.Regexp {
	if len(tests) == 0 {
		return nil
	}
	escaped := make([]string, 0, len(tests))
	for _, test := range tests {
		escaped = append(escaped, regexp.QuoteMeta(test))
	}
	return regexp.MustCompile(strings.Join(escaped, "|"))
}

func flattenTests(testsByPackage map[string][]string) []string {
	var out []string
	for _, tests := range testsByPackage {
		out = append(out, tests...)
	}
	sort.Strings(out)
	return out
}

func keys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
