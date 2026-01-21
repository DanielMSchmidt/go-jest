package watch

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

func TestIsIgnored(t *testing.T) {
	root := t.TempDir()
	watcher, err := New(root, 10*time.Millisecond, []string{"vendor/**", "internal/**"})
	if err != nil {
		t.Fatalf("new watcher: %v", err)
	}
	watcher.Start()
	defer watcher.Close()

	if !watcher.isIgnored(filepath.Join(root, "vendor", "mod")) {
		t.Fatalf("expected vendor path ignored")
	}
	if watcher.isIgnored(filepath.Join(root, "cmd", "main.go")) {
		t.Fatalf("did not expect cmd/main.go ignored")
	}
}

func TestDebounceEmitsSingleEvent(t *testing.T) {
	root := t.TempDir()
	watcher, err := New(root, 15*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("new watcher: %v", err)
	}
	defer watcher.Close()

	watcher.Start()
	path := filepath.Join(root, "file.go")
	go func() {
		watcher.watcher.Events <- fsnotify.Event{Name: path}
		watcher.watcher.Events <- fsnotify.Event{Name: path}
	}()

	select {
	case <-watcher.Events():
	case <-time.After(200 * time.Millisecond):
		t.Fatalf("expected debounced event")
	}

	select {
	case <-watcher.Events():
		t.Fatalf("unexpected extra event")
	case <-time.After(30 * time.Millisecond):
	}
}
