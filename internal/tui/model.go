package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"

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
	lastRun     runner.RunResult
	info        string
	err         error
	list        list.Model
	inSelect    bool
	runner      *runner.Runner
	watch       *watch.Watcher
	watchEvents <-chan watch.Event
}

type runMsg struct {
	result runner.RunResult
	err    error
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
		running:     true,
	}
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.runCmd(m.mode), m.watchCmd())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch typed := msg.(type) {
	case tea.WindowSizeMsg:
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
			m.running = true
			return m, m.runCmd(m.mode)
		case "o":
			if len(m.failing) == 0 {
				m.info = "no failing tests to rerun"
				return m, nil
			}
			m.mode = runner.ModeOnlyFailing
			m.info = "running failing tests"
			m.running = true
			return m, m.runCmd(m.mode)
		case "f":
			m.inSelect = true
			m.info = ""
			m.list.SetItems(toItems(m.tests))
			return m, nil
		}
	case runMsg:
		m.running = false
		m.err = typed.err
		if typed.err == nil {
			m.lastRun = typed.result
			m.failing = filterIgnored(typed.result.FailedTests, m.cfg.IgnoreTests)
		}
		return m, nil
	case refreshMsg:
		if typed.err != nil {
			m.err = typed.err
			return m, nil
		}
		m.cfg = typed.cfg
		m.discovery.Config = typed.cfg
		m.runner.Config = typed.cfg
		m.tests = typed.tests
		m.testsByPkg = typed.testsByPkg
		m.cache = typed.cache
		m.packages = typed.packages
		m.running = true
		return m, m.runCmd(m.mode)
	case watch.Event:
		return m, tea.Batch(m.refreshCmd(), m.watchCmd())
	}
	return m, nil
}

func (m Model) View() string {
	if m.inSelect {
		return m.list.View()
	}

	status := "idle"
	if m.running {
		status = "running"
	}
	summary := fmt.Sprintf("mode: %s | status: %s | tests: %d | failing: %d", m.mode, status, len(m.tests), len(m.failing))
	if m.lastRun.FinishedAt.After(m.lastRun.StartedAt) {
		summary += fmt.Sprintf(" | last run: %s", m.lastRun.FinishedAt.Format(time.Kitchen))
	}

	var lines []string
	lines = append(lines, summary)
	if m.info != "" {
		lines = append(lines, m.info)
	}
	if m.err != nil {
		lines = append(lines, fmt.Sprintf("error: %v", m.err))
	}

	if len(m.failing) > 0 {
		lines = append(lines, "Failing tests:")
		lines = append(lines, limitLines(m.failing, 8)...)
	}
	if len(m.lastRun.Output) > 0 {
		lines = append(lines, "Output:")
		lines = append(lines, limitLines(m.lastRun.Output, 8)...)
	}

	lines = append(lines, "Keys: a=all, o=only failing, f=filter, q=quit")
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
		m.running = true
		return m, m.runCmd(m.mode)
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m Model) runCmd(mode runner.Mode) tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		switch mode {
		case runner.ModeAll:
			result, err := m.runner.RunAll(ctx)
			return runMsg{result: result, err: err}
		case runner.ModeOnlyFailing:
			if len(m.failing) == 0 {
				return runMsg{err: fmt.Errorf("no failing tests")}
			}
			testsByPkg := groupByPackage(m.failing)
			result, err := m.runner.RunPackages(ctx, mode, testsByPkg)
			return runMsg{result: result, err: err}
		case runner.ModeFocused:
			testsByPkg := groupByPackage(keys(m.selected))
			result, err := m.runner.RunPackages(ctx, mode, testsByPkg)
			return runMsg{result: result, err: err}
		default:
			return runMsg{err: fmt.Errorf("unknown mode")}
		}
	}
}

func (m Model) refreshCmd() tea.Cmd {
	return func() tea.Msg {
		cfg, err := config.Load(m.root)
		if err != nil {
			return refreshMsg{err: err}
		}
		packages, err := m.discovery.ListPackages()
		if err != nil {
			return refreshMsg{err: err}
		}
		cache, tests, testsByPkg, err := m.discovery.RefreshCache(packages, m.cache)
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
