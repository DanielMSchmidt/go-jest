package watch

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/fsnotify/fsnotify"
)

type Event struct {
	Path string
}

type Watcher struct {
	watcher  *fsnotify.Watcher
	debounce time.Duration
	ignore   []string
	root     string
	events   chan Event
	stop     chan struct{}
	stopped  chan struct{}
}

func New(root string, debounce time.Duration, ignore []string) (*Watcher, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	return &Watcher{
		watcher:  watcher,
		debounce: debounce,
		ignore:   ignore,
		root:     root,
		events:   make(chan Event, 1),
		stop:     make(chan struct{}),
		stopped:  make(chan struct{}),
	}, nil
}

func (w *Watcher) Events() <-chan Event {
	return w.events
}

func (w *Watcher) Start() {
	go func() {
		defer close(w.stopped)
		var timer *time.Timer

		for {
			select {
			case event := <-w.watcher.Events:
				if w.isIgnored(event.Name) {
					continue
				}
				if timer != nil {
					timer.Stop()
				}
				timer = time.AfterFunc(w.debounce, func() {
					w.events <- Event{Path: event.Name}
				})
			case <-w.watcher.Errors:
			case <-w.stop:
				if timer != nil {
					timer.Stop()
				}
				_ = w.watcher.Close()
				return
			}
		}
	}()
}

func (w *Watcher) Close() {
	close(w.stop)
	<-w.stopped
}

func (w *Watcher) AddRecursive(root string) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		if w.isIgnored(path) {
			return filepath.SkipDir
		}
		return w.watcher.Add(path)
	})
}

func (w *Watcher) isIgnored(path string) bool {
	normalized := filepath.ToSlash(path)
	relative := strings.TrimPrefix(normalized, filepath.ToSlash(w.root)+"/")
	for _, pattern := range w.ignore {
		if pattern == "" {
			continue
		}
		if ok, err := doublestar.Match(pattern, relative); err == nil && ok {
			return true
		}
	}
	return false
}
