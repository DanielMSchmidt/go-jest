package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/danielmschmidt/go-jest/internal/config"
	"github.com/danielmschmidt/go-jest/internal/discovery"
	"github.com/danielmschmidt/go-jest/internal/runner"
	"github.com/danielmschmidt/go-jest/internal/tui"
	"github.com/danielmschmidt/go-jest/internal/watch"
)

func main() {
	root, err := resolveRoot(os.Args[1:])
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}

	cfg, err := config.Load(root)
	if err != nil {
		fmt.Println("failed to load config:", err)
		os.Exit(1)
	}

	disc := discovery.New(root, cfg)
	cache := discovery.Cache{Packages: map[string]discovery.CacheEntry{}}
	var packages []discovery.Package
	var tests []string
	testsByPkg := map[string][]string{}

	testRunner := runner.New(root, cfg)

	ignore := append([]string{
		".git",
		".git/**",
		"vendor",
		"vendor/**",
		"node_modules",
		"node_modules/**",
		".go-jest-cache.json",
	}, cfg.WatchIgnore...)

	watcher, err := watch.New(root, 350*time.Millisecond, ignore)
	if err != nil {
		fmt.Println("failed to initialize watcher:", err)
		os.Exit(1)
	}
	if err := watcher.AddRecursive(root); err != nil {
		fmt.Println("failed to watch files:", err)
		os.Exit(1)
	}
	watcher.Start()
	defer watcher.Close()

	model := tui.NewModel(root, cfg, disc, cache, packages, tests, testsByPkg, testRunner, watcher)
	program := tea.NewProgram(model, tea.WithAltScreen())
	if _, err := program.Run(); err != nil {
		fmt.Println("program error:", err)
		os.Exit(1)
	}
}

func resolveRoot(args []string) (string, error) {
	if len(args) > 0 {
		return filepath.Abs(args[0])
	}

	root, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get working directory: %w", err)
	}

	return root, nil
}
