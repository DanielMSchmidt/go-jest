package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"go-jest/internal/config"
	"go-jest/internal/discovery"
	"go-jest/internal/runner"
	"go-jest/internal/watch"
)

type Model struct {
	root        string
	cfg         config.Config
	discovery   *discovery.Discovery
	cache       discovery.Cache
	packages    []discovery.Package
	tests       []string
	testsByPkg  map[string][]string
	mode        runner.Mode
	failing     []string
	selected    map[string]struct{}
	running     bool
	listing     bool
	lastRun     runner.RunResult
	lastOutputs map[string][]string
	errorList   []string
	errorCursor int
	expanded    map[string]bool
	statuses    map[string]status
	spinner     spinner.Model
	progressCh  <-chan progressMsg
	runCh       <-chan runMsg
	passedCount int
	failedCount int
	info        string
	err         error
	list        list.Model
	inSelect    bool
	runner      *runner.Runner
	watch       *watch.Watcher
	watchEvents <-chan watch.Event
	width       int
	height      int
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
	listModel.SetShowHelp(false)

	spin := spinner.New()
	spin.Spinner = spinner.Line

	return Model{
		root:        root,
		cfg:         cfg,
		discovery:   disc,
		cache:       cache,
		packages:    packages,
		tests:       tests,
		testsByPkg:  testsByPkg,
		mode:        runner.ModeAll,
		selected:    selected,
		list:        listModel,
		runner:      testRunner,
		watch:       watcher,
		watchEvents: watcher.Events(),
		running:     false,
		listing:     true,
		lastOutputs: map[string][]string{},
		errorList:   []string{},
		errorCursor: 0,
		expanded:    map[string]bool{},
		statuses:    map[string]status{},
		spinner:     spin,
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
			m.list.SetItems(toItems(m.tests))
			return m, nil
		case "up", "k":
			m.moveCursor(-1)
			return m, nil
		case "down", "j":
			m.moveCursor(1)
			return m, nil
		case "enter":
			m.toggleExpanded()
			return m, nil
		}
	case runMsg:
		m.running = false
		m.err = typed.err
		if typed.err == nil {
			m.lastRun = typed.result
			m.lastOutputs = typed.result.TestOutputs
			m.failing = filterIgnored(typed.result.FailedTests, m.cfg.IgnoreTests)
			m.passedCount = typed.result.PassedCount
			m.failedCount = typed.result.FailedCount
			m.mergeObservedTests(typed.result.ObservedTests)
			m.updateStatuses()
		}
		return m, nil
	case runStartMsg:
		m.progressCh = typed.progressCh
		m.runCh = typed.runCh
		return m, tea.Batch(m.waitProgressCmd(), m.waitRunCmd())
	case progressMsg:
		m.passedCount = typed.passed
		m.failedCount = typed.failed
		return m, m.waitProgressCmd()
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
		m.listing = true
		return m, tea.Batch(m.refreshCmd(), m.watchCmd())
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
		return m.list.View()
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
	case "enter":
		m.inSelect = false
		if len(m.selected) == 0 {
			m.info = "no tests selected"
			return m, nil
		}
		m.mode = runner.ModeFocused
		m.info = fmt.Sprintf("running %d selected tests", len(m.selected))
		return m, m.startRun(m.mode)
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) runCmd(mode runner.Mode) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		progressCh := make(chan progressMsg, 16)
		resultCh := make(chan runMsg, 1)

		go func() {
			var result runner.RunResult
			var err error
			switch mode {
			case runner.ModeAll:
				result, err = m.runner.RunAllWithProgress(ctx, func(update runner.ProgressUpdate) {
					progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
				})
			case runner.ModeOnlyFailing:
				if len(m.failing) == 0 {
					err = fmt.Errorf("no failing tests")
					break
				}
				testsByPkg := groupByPackage(m.failing)
				result, err = m.runner.RunPackagesWithProgress(ctx, mode, testsByPkg, func(update runner.ProgressUpdate) {
					progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
				})
			case runner.ModeFocused:
				testsByPkg := groupByPackage(keys(m.selected))
				result, err = m.runner.RunPackagesWithProgress(ctx, mode, testsByPkg, func(update runner.ProgressUpdate) {
					progressCh <- progressMsg{passed: update.Passed, failed: update.Failed}
				})
			default:
				err = fmt.Errorf("unknown mode")
			}
			resultCh <- runMsg{result: result, err: err}
			close(progressCh)
		}()

		return runStartMsg{progressCh: progressCh, runCh: resultCh}
	}
}

func (m *Model) startRun(mode runner.Mode) tea.Cmd {
	m.running = true
	m.passedCount = 0
	m.failedCount = 0
	m.prepareRun(mode)
	return m.runCmd(mode)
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

type runStartMsg struct {
	progressCh <-chan progressMsg
	runCh      <-chan runMsg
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

func (m *Model) prepareRun(mode runner.Mode) {
	m.errorList = append([]string(nil), m.failing...)
	m.statuses = map[string]status{}
	for _, name := range m.errorList {
		m.statuses[name] = statusRunning
	}
	m.errorCursor = clamp(m.errorCursor, len(m.errorList))
	m.pruneExpanded()
}

func (m *Model) updateStatuses() {
	failingSet := map[string]struct{}{}
	for _, name := range m.failing {
		failingSet[name] = struct{}{}
	}

	if m.mode != runner.ModeOnlyFailing {
		m.errorList = append([]string(nil), m.failing...)
	}

	m.statuses = map[string]status{}
	for _, name := range m.errorList {
		if _, ok := failingSet[name]; ok {
			m.statuses[name] = statusFailing
		} else {
			m.statuses[name] = statusPassing
		}
	}
	m.errorCursor = clamp(m.errorCursor, len(m.errorList))
	m.pruneExpanded()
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
		fmt.Sprintf("mode:%s", m.mode),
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
	help := "a all  o only-failing  f filter  enter expand  q quit"
	if m.info != "" {
		help = fmt.Sprintf("%s  |  %s", help, m.info)
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Background(lipgloss.Color("238")).Padding(0, 1)
	return style.Width(maxWidth(m.width)).Render(help)
}

func (m Model) renderBody() []string {
	var lines []string

	if m.running {
		lines = append(lines, fmt.Sprintf("%s Running tests...", m.spinner.View()))
		lines = append(lines, "")
	}

	if m.listing {
		lines = append(lines, fmt.Sprintf("%s Listing packages and tests...", m.spinner.View()))
		lines = append(lines, "")
	}

	if m.err != nil {
		lines = append(lines, fmt.Sprintf("error: %v", m.err))
		lines = append(lines, "")
	}

	if len(m.errorList) == 0 {
		if !m.running && !m.listing {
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
		lines = append(lines, fmt.Sprintf("%s %s %s", cursor, m.statusIndicator(name), name))
		if m.expanded[name] {
			output := m.lastOutputs[name]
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

	passed := m.passedCount
	failed := m.failedCount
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

func maxWidth(width int) int {
	if width <= 0 {
		return 80
	}
	return width
}
