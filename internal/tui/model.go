package tui

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/danielmschmidt/go-jest/internal/config"
	"github.com/danielmschmidt/go-jest/internal/discovery"
	"github.com/danielmschmidt/go-jest/internal/runner"
	"github.com/danielmschmidt/go-jest/internal/watch"
)

type Model struct {
	root             string
	cfg              config.Config
	discovery        *discovery.Discovery
	cache            discovery.Cache
	packages         []discovery.Package
	tests            []string
	testsByPkg       map[string][]string
	mode             runner.Mode
	failing          []string
	selected         map[string]struct{}
	running          bool
	listing          bool
	initialDone      bool
	lastRun          runner.RunResult
	lastOutputs      map[string][]string
	errorList        []string
	errorCursor      int
	displayPrefix    string
	expanded         map[string]bool
	statuses         map[string]status
	statusHistory    map[string]status
	baseFailures     []string
	preserveFailures bool
	focusTests       []string
	runningSingle    bool
	runningTarget    string
	runningOutputs   map[string][]string
	spinner          spinner.Model
	progressCh       <-chan progressMsg
	runCh            <-chan runMsg
	outputCh         <-chan outputMsg
	observedCh       <-chan observedMsg
	passedCount      int
	failedCount      int
	outputLines      []string
	lastCommand      string
	info             string
	err              error
	list             list.Model
	inSelect         bool
	runner           *runner.Runner
	watch            *watch.Watcher
	watchEvents      <-chan watch.Event
	width            int
	height           int
}

type status int

const (
	statusIdle status = iota
	statusRunning
	statusPassing
	statusFailing
)

type runMsg struct {
	result runner.RunResult
	err    error
}

type progressMsg struct {
	passed int
	failed int
}

type outputMsg struct {
	line string
}

type observedMsg struct {
	full string
}

type refreshMsg struct {
	tests      []string
	testsByPkg map[string][]string
	cache      discovery.Cache
	packages   []discovery.Package
	cfg        config.Config
	err        error
}

func NewModel(root string, cfg config.Config, disc *discovery.Discovery, cache discovery.Cache, packages []discovery.Package, tests []string, testsByPkg map[string][]string, testRunner *runner.Runner, watcher *watch.Watcher) Model {
	selected := map[string]struct{}{}
	listModel := list.New([]list.Item{}, testItemDelegate{selected: selected}, 0, 0)
	listModel.Title = "Select Tests"
	listModel.SetFilteringEnabled(true)
	listModel.SetShowFilter(true)
	listModel.Filter = substringFilter
	listModel.SetShowHelp(false)
	listModel.SetShowStatusBar(true)
	listModel.FilterInput.Prompt = "Search> "

	spin := spinner.New()
	spin.Spinner = spinner.Line

	return Model{
		root:           root,
		cfg:            cfg,
		discovery:      disc,
		cache:          cache,
		packages:       packages,
		tests:          tests,
		testsByPkg:     testsByPkg,
		mode:           runner.ModeAll,
		selected:       selected,
		list:           listModel,
		runner:         testRunner,
		watch:          watcher,
		watchEvents:    watcher.Events(),
		running:        false,
		listing:        true,
		lastOutputs:    map[string][]string{},
		errorList:      []string{},
		errorCursor:    0,
		expanded:       map[string]bool{},
		statuses:       map[string]status{},
		spinner:        spin,
		runningOutputs: map[string][]string{},
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.refreshCmd(), m.watchCmd(), m.spinner.Tick)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch typed := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = typed.Width
		m.height = typed.Height
		m.list.SetSize(typed.Width, typed.Height-8)
	case tea.KeyMsg:
		if m.inSelect {
			return m.handleSelectKeys(typed)
		}
		switch typed.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "a":
			m.mode = runner.ModeAll
			m.info = "running all tests"
			m.preserveFailures = false
			return m, m.startRun(m.mode)
		case "o":
			if len(m.failing) == 0 {
				m.info = "no failing tests to rerun"
				return m, nil
			}
			m.mode = runner.ModeOnlyFailing
			m.info = "running failing tests"
			return m, m.startRun(m.mode)
		case "f":
			m.inSelect = true
			m.info = ""
			m.clearSelected()
			m.list.SetItems(toItems(m.tests))
			m.list.ResetFilter()
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
			return m, cmd
		case "up", "k":
			m.moveCursor(-1)
			return m, nil
		case "down", "j":
			m.moveCursor(1)
			return m, nil
		case "r", "R":
			if len(m.errorList) == 0 {
				m.info = "no failing tests to rerun"
				return m, nil
			}
			m.info = "rerunning selected failing test"
			return m, m.startSingleRun(m.errorList[m.errorCursor])
		case "x", "X":
			if len(m.errorList) == 0 {
				m.info = "no failing tests to remove"
				return m, nil
			}
			m.removeFailure(m.errorList[m.errorCursor])
			return m, nil
		case "enter":
			m.toggleExpanded()
			return m, nil
		}
	case runMsg:
		m.running = false
		m.err = typed.err
		wasSingle := m.runningSingle
		m.lastRun = typed.result
		m.lastOutputs = typed.result.TestOutputs
		m.failing = filterIgnored(typed.result.FailedTests, m.cfg.IgnoreTests)
		if m.preserveFailures && len(m.baseFailures) > 0 {
			m.displayPrefix = commonSlashPrefix(m.baseFailures)
		} else {
			m.displayPrefix = commonSlashPrefix(m.failing)
		}
		m.passedCount = typed.result.PassedCount
		m.failedCount = typed.result.FailedCount
		m.mergeObservedTests(typed.result.ObservedTests)
		if m.mode == runner.ModeAll && !m.preserveFailures && !wasSingle {
			m.reconcileObservedTests(typed.result.ObservedTests)
			m.baseFailures = append([]string(nil), m.failing...)
		}
		m.updateStatusHistory(typed.result.ObservedTests, m.failing)
		m.outputLines = nil
		m.runningSingle = false
		m.runningTarget = ""
		m.updateStatuses()
		m.initialDone = true
		return m, nil
	case runStartMsg:
		m.progressCh = typed.progressCh
		m.runCh = typed.runCh
		m.outputCh = typed.outputCh
		m.observedCh = typed.observedCh
		return m, tea.Batch(m.waitProgressCmd(), m.waitRunCmd(), m.waitOutputCmd(), m.waitObservedCmd())
	case progressMsg:
		m.passedCount = typed.passed
		m.failedCount = typed.failed
		return m, m.waitProgressCmd()
	case outputMsg:
		if m.runningSingle {
			m.appendTestOutput(m.runningTarget, typed.line)
		} else {
			m.appendOutputLine(typed.line)
		}
		return m, m.waitOutputCmd()
	case observedMsg:
		m.mergeObservedTests([]string{typed.full})
		return m, m.waitObservedCmd()
	case refreshMsg:
		if typed.err != nil {
			m.err = typed.err
			return m, nil
		}
		m.listing = false
		m.cfg = typed.cfg
		m.discovery.Config = typed.cfg
		m.runner.Config = typed.cfg
		m.tests = typed.tests
		m.testsByPkg = typed.testsByPkg
		m.cache = typed.cache
		m.packages = typed.packages
		return m, m.startRun(m.mode)
	case watch.Event:
		if !m.initialDone {
			return m, m.watchCmd()
		}
		m.listing = true
		return m, tea.Batch(m.refreshCmd(), m.watchCmd())
	case list.FilterMatchesMsg:
		if m.inSelect {
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(typed)
			return m, cmd
		}
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(typed)
		if m.running || m.listing {
			return m, cmd
		}
		return m, nil
	}
	return m, nil
}

func (m Model) View() string {
	if m.inSelect {
		return m.list.View() + "\n" + "Type to filter, enter to apply filter/run, space to toggle, X remove, esc to close"
	}

	var lines []string
	lines = append(lines, m.renderTopBar())
	lines = append(lines, "")
	lines = append(lines, "")
	lines = append(lines, m.renderBody()...)
	lines = append(lines, "")
	lines = append(lines, m.renderBottomBar())

	return strings.Join(lines, "\n")
}

func (m Model) handleSelectKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.list.SettingFilter() {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		if msg.String() == "esc" && m.list.FilterValue() == "" && !m.list.SettingFilter() {
			m.inSelect = false
		}
		return m, cmd
	}

	switch msg.String() {
	case "esc":
		m.inSelect = false
		return m, nil
	case " ":
		if item, ok := m.list.SelectedItem().(testItem); ok {
			if _, exists := m.selected[item.title]; exists {
				delete(m.selected, item.title)
			} else {
				m.selected[item.title] = struct{}{}
			}
		}
		return m, nil
	case "ctrl+c", "q":
		m.inSelect = false
		return m, tea.Quit
	case "enter":
		m.inSelect = false
		if len(m.selected) == 0 {
			m.info = "no tests selected"
			return m, nil
		}
		m.mode = runner.ModeFocused
		m.preserveFailures = false
		m.focusTests = keys(m.selected)
		m.info = fmt.Sprintf("running %d selected tests", len(m.selected))
		return m, m.startRun(m.mode)
	case "R":
		item, ok := m.list.SelectedItem().(testItem)
		if !ok {
			return m, nil
		}
		m.inSelect = false
		m.info = "rerunning selected test"
		return m, m.startSingleRun(item.title)
	case "X":
		item, ok := m.list.SelectedItem().(testItem)
		if !ok {
			return m, nil
		}
		delete(m.selected, item.title)
		m.list.SetItems(removeListItem(m.list.Items(), item.title))
		return m, nil
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) runCmd(mode runner.Mode) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		progressCh := make(chan progressMsg, 16)
		outputCh := make(chan outputMsg, 64)
		observedCh := make(chan observedMsg, 64)
		resultCh := make(chan runMsg, 1)

		go func() {
			var result runner.RunResult
			var err error
			switch mode {
			case runner.ModeAll:
				result, err = m.runner.RunAllWithProgress(ctx, func(update runner.ProgressUpdate) {
					progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
				}, func(update runner.OutputUpdate) {
					outputCh <- outputMsg{line: update.Line}
				}, func(update runner.ObservedUpdate) {
					observedCh <- observedMsg{full: update.Test}
				})
			case runner.ModeOnlyFailing:
				if len(m.failing) == 0 {
					err = fmt.Errorf("no failing tests")
					break
				}
				testsByPkg := groupByPackage(m.failing)
				result, err = m.runner.RunPackagesWithProgress(ctx, mode, testsByPkg, func(update runner.ProgressUpdate) {
					progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
				}, func(update runner.OutputUpdate) {
					outputCh <- outputMsg{line: update.Line}
				}, func(update runner.ObservedUpdate) {
					observedCh <- observedMsg{full: update.Test}
				})
			case runner.ModeFocused:
				testsByPkg := groupByPackage(keys(m.selected))
				result, err = m.runner.RunPackagesWithProgress(ctx, mode, testsByPkg, func(update runner.ProgressUpdate) {
					progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
				}, func(update runner.OutputUpdate) {
					outputCh <- outputMsg{line: update.Line}
				}, func(update runner.ObservedUpdate) {
					observedCh <- observedMsg{full: update.Test}
				})
			default:
				err = fmt.Errorf("unknown mode")
			}
			resultCh <- runMsg{result: result, err: err}
			close(progressCh)
			close(outputCh)
			close(observedCh)
		}()

		return runStartMsg{progressCh: progressCh, runCh: resultCh, outputCh: outputCh, observedCh: observedCh}
	}
}

func (m Model) runCmdForTests(tests []string) tea.Cmd {
	return func() tea.Msg {
		if len(tests) == 0 {
			return runMsg{err: fmt.Errorf("no tests provided")}
		}
		ctx := context.Background()
		progressCh := make(chan progressMsg, 16)
		outputCh := make(chan outputMsg, 64)
		observedCh := make(chan observedMsg, 64)
		resultCh := make(chan runMsg, 1)

		go func() {
			result, err := m.runner.RunPackagesWithProgress(ctx, runner.ModeFocused, groupByPackage(tests), func(update runner.ProgressUpdate) {
				progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
			}, func(update runner.OutputUpdate) {
				outputCh <- outputMsg{line: update.Line}
			}, func(update runner.ObservedUpdate) {
				observedCh <- observedMsg{full: update.Test}
			})
			resultCh <- runMsg{result: result, err: err}
			close(progressCh)
			close(outputCh)
			close(observedCh)
		}()

		return runStartMsg{progressCh: progressCh, runCh: resultCh, outputCh: outputCh, observedCh: observedCh}
	}
}

func (m *Model) startRun(mode runner.Mode) tea.Cmd {
	m.running = true
	m.runningSingle = false
	m.runningTarget = ""
	m.passedCount = 0
	m.failedCount = 0
	m.outputLines = nil
	m.lastCommand = m.buildCommandForMode(mode)
	if mode != runner.ModeFocused {
		m.focusTests = nil
	}
	m.prepareRun(mode)
	return m.runCmd(mode)
}

func (m *Model) startSingleRun(full string) tea.Cmd {
	if full == "" {
		return nil
	}
	m.running = true
	m.runningSingle = true
	m.runningTarget = full
	m.passedCount = 0
	m.failedCount = 0
	m.outputLines = nil
	m.lastCommand = m.buildCommandForTests([]string{full})
	m.preserveFailures = true
	if len(m.baseFailures) == 0 && len(m.errorList) > 0 {
		m.baseFailures = append([]string(nil), m.errorList...)
	}
	if m.runningOutputs == nil {
		m.runningOutputs = map[string][]string{}
	}
	m.runningOutputs[full] = nil
	m.lastOutputs[full] = nil
	m.expanded[full] = true
	if len(m.errorList) == 0 && len(m.baseFailures) > 0 {
		m.errorList = append([]string(nil), m.baseFailures...)
	}
	m.prepareRunForTests([]string{full})
	return m.runCmdForTests([]string{full})
}

func (m Model) waitProgressCmd() tea.Cmd {
	return func() tea.Msg {
		if m.progressCh == nil {
			return nil
		}
		msg, ok := <-m.progressCh
		if !ok {
			return nil
		}
		return msg
	}
}

func (m Model) waitRunCmd() tea.Cmd {
	return func() tea.Msg {
		if m.runCh == nil {
			return nil
		}
		msg, ok := <-m.runCh
		if !ok {
			return nil
		}
		return msg
	}
}

func (m Model) waitOutputCmd() tea.Cmd {
	return func() tea.Msg {
		if m.outputCh == nil {
			return nil
		}
		msg, ok := <-m.outputCh
		if !ok {
			return nil
		}
		return msg
	}
}

func (m Model) waitObservedCmd() tea.Cmd {
	return func() tea.Msg {
		if m.observedCh == nil {
			return nil
		}
		msg, ok := <-m.observedCh
		if !ok {
			return nil
		}
		return msg
	}
}

type runStartMsg struct {
	progressCh <-chan progressMsg
	runCh      <-chan runMsg
	outputCh   <-chan outputMsg
	observedCh <-chan observedMsg
}

func (m Model) refreshCmd() tea.Cmd {
	return func() tea.Msg {
		cfg, err := config.Load(m.root)
		if err != nil {
			return refreshMsg{err: err}
		}
		cache, err := m.discovery.LoadCache()
		if err != nil {
			return refreshMsg{err: err}
		}
		packages, err := m.discovery.ListPackages()
		if err != nil {
			return refreshMsg{err: err}
		}
		cache, tests, testsByPkg, err := m.discovery.RefreshCache(packages, cache)
		if err != nil {
			return refreshMsg{err: err}
		}
		_ = m.discovery.SaveCache(cache)
		return refreshMsg{tests: tests, testsByPkg: testsByPkg, cache: cache, packages: packages, cfg: cfg}
	}
}

func (m Model) watchCmd() tea.Cmd {
	return func() tea.Msg {
		if m.watchEvents == nil {
			return nil
		}
		event := <-m.watchEvents
		return event
	}
}

func groupByPackage(fullNames []string) map[string][]string {
	grouped := map[string][]string{}
	for _, full := range fullNames {
		idx := strings.LastIndex(full, ".")
		if idx == -1 {
			continue
		}
		pkg := full[:idx]
		testName := full[idx+1:]
		grouped[pkg] = append(grouped[pkg], testName)
	}
	for pkg := range grouped {
		sort.Strings(grouped[pkg])
	}
	return grouped
}

func keys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func toItems(tests []string) []list.Item {
	items := make([]list.Item, 0, len(tests))
	for _, test := range tests {
		items = append(items, testItem{title: test})
	}
	return items
}

func filterIgnored(tests []string, ignore []string) []string {
	var filtered []string
	for _, test := range tests {
		if config.MatchesAny(ignore, test) {
			continue
		}
		filtered = append(filtered, test)
	}
	return filtered
}

func limitLines(lines []string, max int) []string {
	if len(lines) <= max {
		return lines
	}
	return lines[:max]
}

func stringSliceContains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func uniqueStrings(values []string) []string {
	if len(values) == 0 {
		return values
	}
	seen := map[string]struct{}{}
	unique := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	return unique
}

func removeString(values []string, target string) []string {
	if len(values) == 0 {
		return values
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == target {
			continue
		}
		result = append(result, value)
	}
	return result
}

func removeListItem(items []list.Item, title string) []list.Item {
	if len(items) == 0 {
		return items
	}
	result := make([]list.Item, 0, len(items))
	for _, item := range items {
		test, ok := item.(testItem)
		if !ok || test.title != title {
			result = append(result, item)
		}
	}
	return result
}

func substringFilter(term string, targets []string) []list.Rank {
	term = strings.ToLower(term)
	if term == "" {
		return nil
	}
	ranks := make([]list.Rank, 0, len(targets))
	for idx, target := range targets {
		if strings.Contains(strings.ToLower(target), term) {
			ranks = append(ranks, list.Rank{Index: idx})
		}
	}
	return ranks
}

func commonSlashPrefix(values []string) string {
	if len(values) < 2 {
		return ""
	}
	common := values[0]
	for _, value := range values[1:] {
		common = sharedPrefix(common, value)
		if common == "" {
			return ""
		}
	}
	idx := strings.LastIndex(common, "/")
	if idx == -1 {
		return ""
	}
	return common[:idx+1]
}

func sharedPrefix(a string, b string) string {
	max := len(a)
	if len(b) < max {
		max = len(b)
	}
	idx := 0
	for idx < max && a[idx] == b[idx] {
		idx++
	}
	return a[:idx]
}

func (m Model) displayName(full string) string {
	if m.displayPrefix == "" {
		return full
	}
	return strings.TrimPrefix(full, m.displayPrefix)
}

func (m Model) modeLabel() string {
	if m.runningSingle {
		return "single"
	}
	switch m.mode {
	case runner.ModeAll:
		return "all"
	case runner.ModeOnlyFailing:
		return "only failing"
	case runner.ModeFocused:
		return "focused"
	default:
		return string(m.mode)
	}
}

func (m *Model) prepareRun(mode runner.Mode) {
	if mode == runner.ModeFocused && len(m.focusTests) > 0 {
		m.errorList = append([]string(nil), m.focusTests...)
	} else {
		m.errorList = append([]string(nil), m.failing...)
	}
	m.statuses = map[string]status{}
	for _, name := range m.errorList {
		m.statuses[name] = statusRunning
	}
	m.errorCursor = clamp(m.errorCursor, len(m.errorList))
	m.pruneExpanded()
}

func (m *Model) prepareRunForTests(tests []string) {
	if len(tests) == 0 {
		return
	}
	if m.statuses == nil {
		m.statuses = map[string]status{}
	}
	for _, name := range m.errorList {
		if statusValue, ok := m.statusHistory[name]; ok {
			m.statuses[name] = statusValue
		} else {
			m.statuses[name] = statusIdle
		}
	}
	for _, name := range tests {
		m.statuses[name] = statusRunning
	}
}

func (m *Model) updateStatuses() {
	if m.mode == runner.ModeFocused && len(m.focusTests) > 0 {
		m.errorList = append([]string(nil), m.focusTests...)
	} else if m.preserveFailures && len(m.baseFailures) > 0 {
		m.errorList = append([]string(nil), m.baseFailures...)
	} else if len(m.baseFailures) > 0 && m.mode != runner.ModeAll {
		m.errorList = append([]string(nil), m.baseFailures...)
	} else if m.mode != runner.ModeOnlyFailing {
		m.errorList = append([]string(nil), m.failing...)
	} else if len(m.baseFailures) == 0 {
		m.errorList = append([]string(nil), m.failing...)
	}

	m.displayPrefix = commonSlashPrefix(m.errorList)

	m.statuses = map[string]status{}
	for _, name := range m.errorList {
		if statusValue, ok := m.statusHistory[name]; ok {
			m.statuses[name] = statusValue
			continue
		}
		m.statuses[name] = statusIdle
	}
	if m.runningSingle && m.runningTarget != "" {
		m.statuses[m.runningTarget] = statusRunning
	}
	m.errorCursor = clamp(m.errorCursor, len(m.errorList))
	m.pruneExpanded()
}

func (m *Model) updateStatusHistory(observed []string, failing []string) {
	if m.statusHistory == nil || (m.mode == runner.ModeAll && !m.preserveFailures) {
		m.statusHistory = map[string]status{}
	}
	failedSet := map[string]struct{}{}
	for _, name := range failing {
		failedSet[name] = struct{}{}
	}
	for _, name := range observed {
		if _, ok := failedSet[name]; ok {
			m.statusHistory[name] = statusFailing
		} else {
			m.statusHistory[name] = statusPassing
		}
	}
}

func (m *Model) removeFailure(name string) {
	if name == "" {
		return
	}
	m.baseFailures = removeString(m.baseFailures, name)
	m.errorList = removeString(m.errorList, name)
	delete(m.statusHistory, name)
	delete(m.statuses, name)
	delete(m.expanded, name)
	if len(m.errorList) == 0 {
		m.errorCursor = 0
		return
	}
	if m.errorCursor >= len(m.errorList) {
		m.errorCursor = clamp(len(m.errorList)-1, len(m.errorList))
	}
}

func (m *Model) clearSelected() {
	for key := range m.selected {
		delete(m.selected, key)
	}
}

func (m *Model) mergeObservedTests(observed []string) {
	if len(observed) == 0 {
		return
	}
	if m.testsByPkg == nil {
		m.testsByPkg = map[string][]string{}
	}
	if m.cache.Packages == nil {
		m.cache.Packages = map[string]discovery.CacheEntry{}
	}

	known := map[string]struct{}{}
	for _, test := range m.tests {
		known[test] = struct{}{}
	}

	updated := false
	for _, full := range observed {
		if config.MatchesAny(m.cfg.IgnoreTests, full) {
			continue
		}
		if _, ok := known[full]; ok {
			continue
		}
		known[full] = struct{}{}
		m.tests = append(m.tests, full)

		idx := strings.LastIndex(full, ".")
		if idx == -1 {
			continue
		}
		pkg := full[:idx]
		name := full[idx+1:]
		m.testsByPkg[pkg] = append(m.testsByPkg[pkg], name)
		entry := m.cache.Packages[pkg]
		if !stringSliceContains(entry.Tests, name) {
			entry.Tests = append(entry.Tests, name)
			m.cache.Packages[pkg] = entry
			updated = true
		}
	}

	if len(m.tests) > 1 {
		sort.Strings(m.tests)
	}
	if updated {
		_ = m.discovery.SaveCache(m.cache)
	}
}

func (m *Model) reconcileObservedTests(observed []string) {
	if len(observed) == 0 {
		return
	}
	seen := map[string]struct{}{}
	testsByPkg := map[string][]string{}
	for _, full := range observed {
		if config.MatchesAny(m.cfg.IgnoreTests, full) {
			continue
		}
		if _, ok := seen[full]; ok {
			continue
		}
		seen[full] = struct{}{}
		idx := strings.LastIndex(full, ".")
		if idx == -1 {
			continue
		}
		pkg := full[:idx]
		name := full[idx+1:]
		testsByPkg[pkg] = append(testsByPkg[pkg], name)
	}

	var tests []string
	for pkg, names := range testsByPkg {
		sort.Strings(names)
		testsByPkg[pkg] = uniqueStrings(names)
		for _, name := range testsByPkg[pkg] {
			tests = append(tests, pkg+"."+name)
		}
	}
	sort.Strings(tests)
	m.tests = tests
	m.testsByPkg = testsByPkg

	if m.cache.Packages == nil {
		m.cache.Packages = map[string]discovery.CacheEntry{}
	}
	updatedAt := time.Now()
	for pkg, names := range testsByPkg {
		entry := m.cache.Packages[pkg]
		entry.Tests = append([]string(nil), names...)
		entry.UpdatedAt = updatedAt
		m.cache.Packages[pkg] = entry
	}
	for pkg, entry := range m.cache.Packages {
		if _, ok := testsByPkg[pkg]; ok {
			continue
		}
		if len(entry.Tests) == 0 {
			continue
		}
		entry.Tests = nil
		entry.UpdatedAt = updatedAt
		m.cache.Packages[pkg] = entry
	}
	_ = m.discovery.SaveCache(m.cache)
}

func (m *Model) appendOutputLine(line string) {
	if line == "" {
		return
	}
	const maxLines = 200
	m.outputLines = append(m.outputLines, line)
	if len(m.outputLines) > maxLines {
		m.outputLines = m.outputLines[len(m.outputLines)-maxLines:]
	}
}

func (m *Model) appendTestOutput(name string, line string) {
	if line == "" || name == "" {
		return
	}
	if m.runningOutputs == nil {
		m.runningOutputs = map[string][]string{}
	}
	const maxLines = 200
	m.runningOutputs[name] = append(m.runningOutputs[name], line)
	if len(m.runningOutputs[name]) > maxLines {
		m.runningOutputs[name] = m.runningOutputs[name][len(m.runningOutputs[name])-maxLines:]
	}
}

func (m *Model) moveCursor(delta int) {
	if len(m.errorList) == 0 {
		return
	}
	m.errorCursor = clamp(m.errorCursor+delta, len(m.errorList))
}

func (m *Model) toggleExpanded() {
	if len(m.errorList) == 0 {
		return
	}
	name := m.errorList[m.errorCursor]
	m.expanded[name] = !m.expanded[name]
}

func (m *Model) pruneExpanded() {
	allowed := map[string]struct{}{}
	for _, name := range m.errorList {
		allowed[name] = struct{}{}
	}
	for name := range m.expanded {
		if _, ok := allowed[name]; !ok {
			delete(m.expanded, name)
		}
	}
}

func (m Model) renderTopBar() string {
	status := "idle"
	if m.running {
		status = "running"
	}
	if m.listing {
		status = "listing"
	}

	barText := m.renderTopRow(status)
	if m.lastRun.FinishedAt.After(m.lastRun.StartedAt) {
		barText += fmt.Sprintf("  last:%s", m.lastRun.FinishedAt.Format(time.Kitchen))
	}

	style := lipgloss.NewStyle().Foreground(lipgloss.Color("230")).Background(lipgloss.Color("236")).Padding(0, 1)
	bar := style.Width(maxWidth(m.width)).Render(barText)
	progress := m.renderProgressBar(maxWidth(m.width))
	return bar + "\n" + progress
}

func (m Model) renderTopRow(status string) string {
	items := []string{
		"go-jest",
		fmt.Sprintf("mode:%s", m.modeLabel()),
		fmt.Sprintf("status:%s", status),
	}
	if m.lastRun.FinishedAt.After(m.lastRun.StartedAt) {
		items = append(items, fmt.Sprintf("last:%s", m.lastRun.FinishedAt.Format(time.Kitchen)))
	}

	width := maxWidth(m.width) - 2
	if width < 20 || len(items) == 1 {
		return strings.Join(items, "  ")
	}

	used := 0
	for _, item := range items {
		used += len(item)
	}
	spaces := width - used
	if spaces < len(items)-1 {
		return strings.Join(items, "  ")
	}

	gaps := len(items) - 1
	base := spaces / gaps
	extra := spaces % gaps

	var builder strings.Builder
	for i, item := range items {
		builder.WriteString(item)
		if i == gaps {
			break
		}
		pad := base
		if i < extra {
			pad++
		}
		builder.WriteString(strings.Repeat(" ", pad))
	}

	return builder.String()
}

func (m Model) renderBottomBar() string {
	help := "a all  o only-failing  f filter  r rerun  enter expand  q quit"
	if m.inSelect || len(m.errorList) > 0 {
		help += "  x remove"
	}
	if m.info != "" {
		help = fmt.Sprintf("%s  |  %s", help, m.info)
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Background(lipgloss.Color("238")).Padding(0, 1)
	return style.Width(maxWidth(m.width)).Render(help)
}

func (m Model) renderBody() []string {
	var lines []string

	if m.running && !m.runningSingle {
		lines = append(lines, fmt.Sprintf("%s Running tests...", m.spinner.View()))
		lines = append(lines, "")
		if len(m.outputLines) > 0 {
			lines = append(lines, "Output (tail):")
			lines = append(lines, tailLines(m.outputLines, m.outputWindowSize())...)
		}
		return lines
	}

	if m.runningSingle {
		lines = append(lines, fmt.Sprintf("%s Running selected test...", m.spinner.View()))
		lines = append(lines, "")
	}

	if m.listing {
		lines = append(lines, fmt.Sprintf("%s Listing packages and tests...", m.spinner.View()))
		lines = append(lines, "")
	}

	if m.err != nil {
		lines = append(lines, fmt.Sprintf("error: %v", m.err))
		if m.lastCommand != "" {
			lines = append(lines, "command:")
			lines = append(lines, m.lastCommand)
		}
		lines = append(lines, "")
	}

	if len(m.errorList) == 0 {
		if !m.listing {
			lines = append(lines, "No failing tests.")
		}
		return lines
	}

	lines = append(lines, "Failing tests:")
	for idx, name := range m.errorList {
		cursor := " "
		if idx == m.errorCursor {
			cursor = ">"
		}
		lines = append(lines, fmt.Sprintf("%s %s %s", cursor, m.statusIndicator(name), m.displayName(name)))
		if m.expanded[name] {
			output := m.lastOutputs[name]
			if m.runningSingle && name == m.runningTarget {
				if live, ok := m.runningOutputs[name]; ok {
					output = live
				}
			}
			if len(output) == 0 {
				output = []string{"no failing output captured"}
			}
			for _, line := range limitLines(output, 12) {
				lines = append(lines, "    "+line)
			}
			lines = append(lines, "")
		}
	}
	return lines
}

func (m Model) statusIndicator(name string) string {
	indicatorStyle := lipgloss.NewStyle().Bold(true)
	statusValue, ok := m.statuses[name]
	if !ok {
		statusValue = statusIdle
	}

	switch statusValue {
	case statusFailing:
		return indicatorStyle.Foreground(lipgloss.Color("196")).Render("x")
	case statusPassing:
		return indicatorStyle.Foreground(lipgloss.Color("34")).Render("v")
	case statusRunning:
		return indicatorStyle.Foreground(lipgloss.Color("214")).Render(m.spinner.View())
	default:
		return indicatorStyle.Foreground(lipgloss.Color("244")).Render("-")
	}
}

func (m Model) renderProgressBar(width int) string {
	barWidth := width - 2
	if barWidth < 10 {
		barWidth = 10
	}

	total := len(m.tests)
	if total == 0 {
		style := lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Background(lipgloss.Color("236")).Padding(0, 1)
		return style.Width(width).Render("no tests discovered")
	}

	passed, failed, total := m.progressCounts()
	if passed > total {
		passed = total
	}
	if passed+failed > total {
		failed = total - passed
		if failed < 0 {
			failed = 0
		}
	}

	passedWidth := int(float64(barWidth) * float64(passed) / float64(total))
	failedWidth := int(float64(barWidth) * float64(failed) / float64(total))
	if passedWidth+failedWidth > barWidth {
		failedWidth = barWidth - passedWidth
		if failedWidth < 0 {
			failedWidth = 0
		}
	}
	remainingWidth := barWidth - passedWidth - failedWidth
	if remainingWidth < 0 {
		remainingWidth = 0
	}

	passedSeg := lipgloss.NewStyle().Background(lipgloss.Color("34")).Render(strings.Repeat(" ", passedWidth))
	failedSeg := lipgloss.NewStyle().Background(lipgloss.Color("196")).Render(strings.Repeat(" ", failedWidth))
	remainSeg := lipgloss.NewStyle().Background(lipgloss.Color("239")).Render(strings.Repeat(" ", remainingWidth))

	bar := passedSeg + failedSeg + remainSeg
	label := fmt.Sprintf(" %d/%d passed, %d failed", passed, total, failed)
	style := lipgloss.NewStyle().Background(lipgloss.Color("236")).Foreground(lipgloss.Color("230")).Padding(0, 1)
	return style.Width(width).Render(bar + label)
}

func (m Model) progressCounts() (int, int, int) {
	if m.mode == runner.ModeFocused && len(m.focusTests) > 0 {
		passed, failed := m.statusHistoryCounts(m.focusTests)
		return passed, failed, len(m.focusTests)
	}
	if m.preserveFailures && len(m.baseFailures) > 0 {
		passed, failed := m.statusHistoryCounts(m.baseFailures)
		return passed, failed, len(m.baseFailures)
	}
	if len(m.baseFailures) > 0 && m.mode != runner.ModeAll {
		passed, failed := m.statusHistoryCounts(m.baseFailures)
		return passed, failed, len(m.baseFailures)
	}
	return m.passedCount, m.failedCount, len(m.tests)
}

func (m Model) statusHistoryCounts(names []string) (int, int) {
	passed := 0
	failed := 0
	for _, name := range names {
		switch m.statusHistory[name] {
		case statusPassing:
			passed++
		case statusFailing:
			failed++
		}
	}
	return passed, failed
}

func clamp(value int, length int) int {
	if length == 0 {
		return 0
	}
	if value < 0 {
		return 0
	}
	if value >= length {
		return length - 1
	}
	return value
}

func (m Model) outputWindowSize() int {
	if m.height == 0 {
		return 20
	}
	available := m.height - 12
	if available < 6 {
		return 6
	}
	return available
}

func (m Model) buildCommandForMode(mode runner.Mode) string {
	switch mode {
	case runner.ModeAll:
		return "go test -json -v ./..."
	case runner.ModeOnlyFailing:
		return m.buildCommandForTests(m.baseFailures)
	case runner.ModeFocused:
		return m.buildCommandForTests(keys(m.selected))
	default:
		return ""
	}
}

func (m Model) buildCommandForTests(tests []string) string {
	if len(tests) == 0 {
		return ""
	}
	byPkg := groupByPackage(tests)
	var commands []string
	for pkg, names := range byPkg {
		regex := buildRegexString(names)
		if regex == "" {
			continue
		}
		commands = append(commands, fmt.Sprintf("go test -json -v %s -run %q", pkg, regex))
	}
	sort.Strings(commands)
	return strings.Join(commands, " && ")
}

func buildRegexString(tests []string) string {
	if len(tests) == 0 {
		return ""
	}
	escaped := make([]string, 0, len(tests))
	for _, test := range tests {
		escaped = append(escaped, regexp.QuoteMeta(test))
	}
	return strings.Join(escaped, "|")
}

func tailLines(lines []string, max int) []string {
	if len(lines) <= max {
		return lines
	}
	return lines[len(lines)-max:]
}

func maxWidth(width int) int {
	if width <= 0 {
		return 80
	}
	return width
}
