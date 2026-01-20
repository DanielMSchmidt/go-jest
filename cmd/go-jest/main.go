package main

import (
	"fmt"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"go-jest/internal/config"
	"go-jest/internal/discovery"
	"go-jest/internal/runner"
	"go-jest/internal/tui"
	"go-jest/internal/watch"
)

func main() {
	root, err := os.Getwd()
	if err != nil {
		fmt.Println("failed to get working directory:", err)
		os.Exit(1)
	}

	cfg, err := config.Load(root)
	if err != nil {
		fmt.Println("failed to load config:", err)
		os.Exit(1)
	}

	disc := discovery.New(root, cfg)
	cache, err := disc.LoadCache()
	if err != nil {
		fmt.Println("failed to load cache:", err)
		os.Exit(1)
	}

	packages, err := disc.ListPackages()
	if err != nil {
		fmt.Println("failed to list packages:", err)
		os.Exit(1)
	}

	cache, tests, testsByPkg, err := disc.RefreshCache(packages, cache)
	if err != nil {
		fmt.Println("failed to discover tests:", err)
		os.Exit(1)
	}
	if err := disc.SaveCache(cache); err != nil {
		fmt.Println("failed to save cache:", err)
	}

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
