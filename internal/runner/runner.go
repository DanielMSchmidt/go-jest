package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	TestOutputs  map[string][]string
	FocusedTests []string
	OnlyFailing  bool
}

type ProgressUpdate struct {
	Passed int
	Failed int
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

func (r *Runner) RunAllWithProgress(ctx context.Context, progress func(ProgressUpdate)) (RunResult, error) {
	return r.runWithProgress(ctx, ModeAll, []string{"./..."}, nil, progress)
}

func (r *Runner) RunPackages(ctx context.Context, mode Mode, testsByPackage map[string][]string) (RunResult, error) {
	var results RunResult
	results.Mode = mode
	results.StartedAt = time.Now()
	results.FocusedTests = flattenTests(testsByPackage)
	results.TestOutputs = map[string][]string{}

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
		mergeOutputs(results.TestOutputs, res.TestOutputs)
	}

	results.FinishedAt = time.Now()
	results.FailedTests = keys(failedSet)
	results.PackageFails = keys(pkgFailSet)
	sort.Strings(results.FailedTests)
	sort.Strings(results.PackageFails)
	return results, nil
}

func (r *Runner) RunPackagesWithProgress(ctx context.Context, mode Mode, testsByPackage map[string][]string, progress func(ProgressUpdate)) (RunResult, error) {
	var results RunResult
	results.Mode = mode
	results.StartedAt = time.Now()
	results.FocusedTests = flattenTests(testsByPackage)
	results.TestOutputs = map[string][]string{}

	failedSet := map[string]struct{}{}
	pkgFailSet := map[string]struct{}{}
	passedTotal := 0
	failedTotal := 0

	for pkg, tests := range testsByPackage {
		if len(tests) == 0 {
			continue
		}
		regex := buildRegex(tests)
		res, err := r.runWithProgress(ctx, mode, []string{pkg}, regex, func(update ProgressUpdate) {
			if progress != nil {
				progress(ProgressUpdate{Passed: passedTotal + update.Passed, Failed: failedTotal + update.Failed})
			}
		})
		if err != nil {
			results.Output = append(results.Output, res.Output...)
			mergeOutputs(results.TestOutputs, res.TestOutputs)
			return results, err
		}
		for _, test := range res.FailedTests {
			failedSet[test] = struct{}{}
		}
		for _, pkgFail := range res.PackageFails {
			pkgFailSet[pkgFail] = struct{}{}
		}
		passedTotal += res.PassedCount
		failedTotal += res.FailedCount
		results.PassedCount += res.PassedCount
		results.FailedCount += res.FailedCount
		results.Output = append(results.Output, res.Output...)
		mergeOutputs(results.TestOutputs, res.TestOutputs)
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
	failedTests, pkgFails, passedCount, failedCount, testOutputs := parseTestEvents(res.Output)
	res.FailedTests = failedTests
	res.PackageFails = pkgFails
	res.PassedCount = passedCount
	res.FailedCount = failedCount
	res.TestOutputs = testOutputs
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

func parseTestEvents(lines []string) ([]string, []string, int, int, map[string][]string) {
	parser := newEventParser()
	for _, line := range lines {
		parser.ProcessLine(line)
	}

	failedTests, pkgFails, passedCount, failedCount, outputs := parser.Results()
	return failedTests, pkgFails, passedCount, failedCount, outputs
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

func mergeOutputs(target map[string][]string, source map[string][]string) {
	if target == nil {
		return
	}
	for key, lines := range source {
		target[key] = append(target[key], lines...)
	}
}

type eventParser struct {
	failedTests map[string]struct{}
	pkgFails    map[string]struct{}
	lastRunning map[string]string
	passedTests map[string]struct{}
	passedCount int
	failedCount int
	outputs     map[string][]string
}

func newEventParser() *eventParser {
	return &eventParser{
		failedTests: map[string]struct{}{},
		pkgFails:    map[string]struct{}{},
		lastRunning: map[string]string{},
		passedTests: map[string]struct{}{},
		outputs:     map[string][]string{},
	}
}

func (p *eventParser) ProcessLine(line string) {
	var event testEvent
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return
	}

	if event.Action == "run" && event.Test != "" {
		p.lastRunning[event.Package] = event.Test
	}

	if event.Output != "" {
		output := strings.TrimSpace(event.Output)
		if strings.HasPrefix(output, "=== RUN") {
			parts := strings.Fields(output)
			if len(parts) >= 3 {
				p.lastRunning[event.Package] = parts[2]
			}
		}

		testName := event.Test
		if testName == "" {
			testName = p.lastRunning[event.Package]
		}
		if testName != "" && event.Package != "" {
			key := event.Package + "." + testName
			p.outputs[key] = append(p.outputs[key], output)
		}

		if strings.Contains(output, "panic:") || strings.Contains(output, "fatal error") {
			if testName != "" {
				key := event.Package + "." + testName
				if _, ok := p.failedTests[key]; !ok {
					p.failedTests[key] = struct{}{}
					p.failedCount++
				}
			} else if event.Package != "" {
				p.pkgFails[event.Package] = struct{}{}
			}
		}
	}

	if event.Action == "pass" && event.Test != "" {
		key := event.Package + "." + event.Test
		if _, ok := p.passedTests[key]; !ok {
			p.passedTests[key] = struct{}{}
			p.passedCount++
		}
	}

	if event.Action == "fail" {
		if event.Test != "" {
			key := event.Package + "." + event.Test
			if _, ok := p.failedTests[key]; !ok {
				p.failedTests[key] = struct{}{}
				p.failedCount++
			}
		} else if event.Package != "" {
			p.pkgFails[event.Package] = struct{}{}
		}
	}
}

func (p *eventParser) Results() ([]string, []string, int, int, map[string][]string) {
	return keys(p.failedTests), keys(p.pkgFails), p.passedCount, p.failedCount, p.outputs
}

func (r *Runner) runWithProgress(ctx context.Context, mode Mode, packages []string, regex *regexp.Regexp, progress func(ProgressUpdate)) (RunResult, error) {
	args := append([]string{"test", "-json"}, packages...)
	if regex != nil {
		args = append(args, "-run", regex.String())
	}

	res := RunResult{Mode: mode, StartedAt: time.Now()}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = r.Root

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return res, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return res, err
	}
	if err := cmd.Start(); err != nil {
		return res, err
	}

	linesCh := make(chan string, 64)
	parser := newEventParser()
	var lines []string

	go scanPipe(stdout, linesCh)
	go scanPipe(stderr, linesCh)

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
		close(linesCh)
	}()

	lastPassed := -1
	lastFailed := -1
	for line := range linesCh {
		if line == "" {
			continue
		}
		lines = append(lines, line)
		parser.ProcessLine(line)
		failedTests, _, passedCount, failedCount, _ := parser.Results()
		_ = failedTests
		if progress != nil && (passedCount != lastPassed || failedCount != lastFailed) {
			progress(ProgressUpdate{Passed: passedCount, Failed: failedCount})
			lastPassed = passedCount
			lastFailed = failedCount
		}
	}

	err = <-waitCh

	failedTests, pkgFails, passedCount, failedCount, testOutputs := parser.Results()
	res.Output = lines
	res.FailedTests = failedTests
	res.PackageFails = pkgFails
	res.PassedCount = passedCount
	res.FailedCount = failedCount
	res.TestOutputs = testOutputs
	res.FinishedAt = time.Now()

	if err != nil {
		if errors.Is(err, context.Canceled) {
			return res, err
		}
		return res, fmt.Errorf("go test failed: %w", err)
	}

	return res, nil
}

func scanPipe(reader io.Reader, linesCh chan<- string) {
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		linesCh <- scanner.Text()
	}
}
