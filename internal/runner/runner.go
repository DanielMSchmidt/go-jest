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
	"sync"
	"time"

	"github.com/danielmschmidt/go-jest/internal/config"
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
	Mode          Mode
	StartedAt     time.Time
	FinishedAt    time.Time
	FailedTests   []string
	PackageFails  []string
	PassedCount   int
	FailedCount   int
	Output        []string
	TestOutputs   map[string][]string
	ObservedTests []string
	FocusedTests  []string
	OnlyFailing   bool
}

type ProgressUpdate struct {
	Passed int
	Failed int
}

type OutputUpdate struct {
	Line string
}

type ObservedUpdate struct {
	Test string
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

func (r *Runner) RunAllWithProgress(ctx context.Context, progress func(ProgressUpdate), output func(OutputUpdate), observed func(ObservedUpdate)) (RunResult, error) {
	return r.runWithProgress(ctx, ModeAll, []string{"./..."}, nil, progress, output, observed)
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

func (r *Runner) RunPackagesWithProgress(ctx context.Context, mode Mode, testsByPackage map[string][]string, progress func(ProgressUpdate), output func(OutputUpdate), observed func(ObservedUpdate)) (RunResult, error) {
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
		}, output, observed)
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
	args := append([]string{"test", "-json", "-v"}, packages...)
	if regex != nil {
		args = append(args, "-run", regex.String())
	}

	res := RunResult{Mode: mode, StartedAt: time.Now()}
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = r.Root
	output, err := cmd.CombinedOutput()
	res.Output = parseOutput(output)
	failedTests, pkgFails, passedCount, failedCount, testOutputs, observedTests := parseTestEvents(res.Output)
	res.FailedTests = failedTests
	res.PackageFails = pkgFails
	res.PassedCount = passedCount
	res.FailedCount = failedCount
	res.TestOutputs = testOutputs
	res.ObservedTests = observedTests
	res.FinishedAt = time.Now()

	if err != nil {
		if errors.Is(err, context.Canceled) {
			return res, err
		}
		if res.FailedCount > 0 {
			return res, nil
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

func parseTestEvents(lines []string) ([]string, []string, int, int, map[string][]string, []string) {
	parser := newEventParser()
	for _, line := range lines {
		parser.ProcessLine(line)
	}

	failedTests, pkgFails, passedCount, failedCount, outputs, observedTests := parser.Results()
	return failedTests, pkgFails, passedCount, failedCount, outputs, observedTests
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
	hasSubtests map[string]struct{}
	observed    map[string]struct{}
	outputs     map[string][]string
}

func newEventParser() *eventParser {
	return &eventParser{
		failedTests: map[string]struct{}{},
		pkgFails:    map[string]struct{}{},
		lastRunning: map[string]string{},
		passedTests: map[string]struct{}{},
		hasSubtests: map[string]struct{}{},
		observed:    map[string]struct{}{},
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
		if event.Package != "" {
			p.observed[event.Package+"."+event.Test] = struct{}{}
			if parent, ok := parentTestName(event.Test); ok {
				p.hasSubtests[parent] = struct{}{}
			}
		}
	}

	if event.Output != "" {
		output := strings.TrimSpace(event.Output)
		if strings.HasPrefix(output, "=== RUN") {
			parts := strings.Fields(output)
			if len(parts) >= 3 {
				p.lastRunning[event.Package] = parts[2]
				if event.Package != "" {
					p.observed[event.Package+"."+parts[2]] = struct{}{}
					if parent, ok := parentTestName(parts[2]); ok {
						p.hasSubtests[parent] = struct{}{}
					}
				}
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
				p.markFailed(event.Package, testName)
			} else if event.Package != "" {
				p.pkgFails[event.Package] = struct{}{}
			}
		}
	}

	if event.Action == "pass" && event.Test != "" {
		p.markPassed(event.Package, event.Test)
	}

	if event.Action == "fail" {
		if event.Test != "" {
			p.markFailed(event.Package, event.Test)
		} else if event.Package != "" {
			p.pkgFails[event.Package] = struct{}{}
		}
	}
}

func (p *eventParser) Results() ([]string, []string, int, int, map[string][]string, []string) {
	return keys(p.failedTests), keys(p.pkgFails), len(p.passedTests), len(p.failedTests), p.outputs, keys(p.observed)
}

func (p *eventParser) markPassed(pkg string, testName string) {
	if pkg == "" || testName == "" {
		return
	}

	key := pkg + "." + testName
	if _, ok := p.failedTests[key]; ok {
		return
	}
	if _, ok := p.hasSubtests[testName]; ok {
		return
	}
	p.passedTests[key] = struct{}{}

	if parent, ok := parentTestName(testName); ok {
		p.hasSubtests[parent] = struct{}{}
		parentKey := pkg + "." + parent
		if _, failed := p.failedTests[parentKey]; !failed {
			p.passedTests[parentKey] = struct{}{}
		}
	}
}

func (p *eventParser) markFailed(pkg string, testName string) {
	if pkg == "" || testName == "" {
		return
	}
	key := pkg + "." + testName
	p.failedTests[key] = struct{}{}
	delete(p.passedTests, key)

	if parent, ok := parentTestName(testName); ok {
		p.hasSubtests[parent] = struct{}{}
		parentKey := pkg + "." + parent
		delete(p.passedTests, parentKey)
	}
}

func parentTestName(name string) (string, bool) {
	idx := strings.Index(name, "/")
	if idx <= 0 {
		return "", false
	}
	return name[:idx], true
}

func (r *Runner) runWithProgress(ctx context.Context, mode Mode, packages []string, regex *regexp.Regexp, progress func(ProgressUpdate), output func(OutputUpdate), observed func(ObservedUpdate)) (RunResult, error) {
	args := append([]string{"test", "-json", "-v"}, packages...)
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

	var wg sync.WaitGroup
	wg.Add(2)
	go scanPipe(stdout, linesCh, &wg)
	go scanPipe(stderr, linesCh, &wg)

	waitCh := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		wg.Wait()
		close(linesCh)
		waitCh <- err
	}()

	lastPassed := -1
	lastFailed := -1
	seenObserved := map[string]struct{}{}
	for line := range linesCh {
		if line == "" {
			continue
		}
		lines = append(lines, line)
		emitted := emitOutputLine(line, output)
		parser.ProcessLine(line)
		if event, ok := decodeEvent(line); ok {
			if !emitted && output != nil {
				emitOutputFromEvent(event, output)
			}
			emitObservedFromEvent(event, observed, seenObserved)
			if event.Action == "output" {
				emitObservedFromOutput(event, observed, seenObserved)
			}
		}
		_, _, passedCount, failedCount, _, _ := parser.Results()
		if progress != nil && (passedCount != lastPassed || failedCount != lastFailed) {
			progress(ProgressUpdate{Passed: passedCount, Failed: failedCount})
			lastPassed = passedCount
			lastFailed = failedCount
		}
	}

	err = <-waitCh

	failedTests, pkgFails, passedCount, failedCount, testOutputs, observedTests := parser.Results()
	res.Output = lines
	res.FailedTests = failedTests
	res.PackageFails = pkgFails
	res.PassedCount = passedCount
	res.FailedCount = failedCount
	res.TestOutputs = testOutputs
	res.ObservedTests = observedTests
	res.FinishedAt = time.Now()

	if err != nil {
		if errors.Is(err, context.Canceled) {
			return res, err
		}
		if res.FailedCount > 0 {
			return res, nil
		}
		return res, fmt.Errorf("go test failed: %w", err)
	}

	return res, nil
}

func scanPipe(reader io.Reader, linesCh chan<- string, wg *sync.WaitGroup) {
	defer wg.Done()
	scanner := bufio.NewScanner(reader)
	for scanner.Scan() {
		linesCh <- scanner.Text()
	}
}

func decodeEvent(line string) (testEvent, bool) {
	var event testEvent
	if err := json.Unmarshal([]byte(line), &event); err != nil {
		return testEvent{}, false
	}
	return event, true
}

func emitOutputLine(line string, output func(OutputUpdate)) bool {
	if output == nil {
		return false
	}
	if _, ok := decodeEvent(line); ok {
		return false
	}
	output(OutputUpdate{Line: line})
	return true
}

func emitOutputFromEvent(event testEvent, output func(OutputUpdate)) {
	if output == nil {
		return
	}
	if event.Output == "" {
		return
	}
	for _, line := range strings.Split(strings.TrimRight(event.Output, "\n"), "\n") {
		if line == "" {
			continue
		}
		output(OutputUpdate{Line: line})
	}
}

func emitObservedFromEvent(event testEvent, observed func(ObservedUpdate), seen map[string]struct{}) {
	if observed == nil || event.Package == "" || event.Test == "" {
		return
	}
	full := event.Package + "." + event.Test
	if _, ok := seen[full]; ok {
		return
	}
	seen[full] = struct{}{}
	observed(ObservedUpdate{Test: full})
}

func emitObservedFromOutput(event testEvent, observed func(ObservedUpdate), seen map[string]struct{}) {
	if observed == nil || event.Package == "" || event.Output == "" {
		return
	}
	output := strings.TrimSpace(event.Output)
	if !strings.HasPrefix(output, "=== RUN") {
		return
	}
	parts := strings.Fields(output)
	if len(parts) < 3 {
		return
	}
	full := event.Package + "." + parts[2]
	if _, ok := seen[full]; ok {
		return
	}
	seen[full] = struct{}{}
	observed(ObservedUpdate{Test: full})
}
