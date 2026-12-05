package devmode

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

type Watcher interface{ Watch(context.Context) error }
type Reloader interface{ Reload() error }

// SkillWatcher watches directories rather than files so atomic editor saves
// are observed. It uses only the already-resolved SkillsDir from config.
type SkillWatcher struct {
	dir       string
	reloader  Reloader
	backend   *fsnotify.Watcher
	started   atomic.Bool
	closed    atomic.Bool
	closeOnce sync.Once
}

func NewSkillWatcher(dir string, reloader Reloader) (*SkillWatcher, error) {
	if !filepath.IsAbs(dir) || reloader == nil {
		return nil, fmt.Errorf("watcher requires a resolved absolute skills directory and a reloader")
	}
	backend, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("create skills watcher: %w", err)
	}
	watcher := &SkillWatcher{dir: filepath.Clean(dir), reloader: reloader, backend: backend}
	if err := watcher.syncDirectories(); err != nil {
		_ = backend.Close()
		return nil, err
	}
	return watcher, nil
}

func (w *SkillWatcher) Close() error {
	var err error
	w.closeOnce.Do(func() { w.closed.Store(true); err = w.backend.Close() })
	return err
}

func (w *SkillWatcher) syncDirectories() error {
	// The parent observes root-directory replacement. Only root/skill directories
	// are required: this matches the loader's one-directory-per-skill format.
	wanted := map[string]bool{filepath.Dir(w.dir): true}
	entries, err := os.ReadDir(w.dir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read watched skill directories: %w", err)
	}
	if err == nil {
		wanted[w.dir] = true
		for _, entry := range entries {
			if entry.IsDir() {
				wanted[filepath.Join(w.dir, entry.Name())] = true
			}
		}
	}
	existing := map[string]bool{}
	for _, path := range w.backend.WatchList() {
		existing[path] = true
		if !wanted[path] {
			_ = w.backend.Remove(path)
		}
	}
	for path := range wanted {
		if !existing[path] {
			if err := w.backend.Add(path); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return fmt.Errorf("watch skills directory %q: %w", path, err)
			}
		}
	}
	return nil
}

func (w *SkillWatcher) relevant(path string) bool {
	relative, err := filepath.Rel(w.dir, path)
	return err == nil && filepath.IsLocal(relative)
}

func (w *SkillWatcher) Watch(ctx context.Context) error {
	if !w.started.CompareAndSwap(false, true) {
		return fmt.Errorf("skills watcher already started")
	}
	defer w.Close()
	var timer *time.Timer
	var tick <-chan time.Time
	schedule := func() {
		if timer == nil {
			timer = time.NewTimer(100 * time.Millisecond)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(100 * time.Millisecond)
		}
		tick = timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	// Re-read once after watches are armed, closing the load-to-watch startup gap.
	schedule()
	for {
		select {
		case <-ctx.Done():
			return nil
		case event, ok := <-w.backend.Events:
			if !ok {
				if w.closed.Load() || ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("skills watcher event channel closed")
			}
			if w.relevant(event.Name) && event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename|fsnotify.Chmod) != 0 {
				schedule()
			}
		case err, ok := <-w.backend.Errors:
			if !ok {
				if w.closed.Load() || ctx.Err() != nil {
					return nil
				}
				return fmt.Errorf("skills watcher error channel closed")
			}
			slog.Warn("skills watcher event error", "error", err)
			schedule()
		case <-tick:
			tick = nil
			if err := w.syncDirectories(); err != nil {
				slog.Warn("skills watcher rescan failed", "error", err)
				continue
			}
			if err := w.reloader.Reload(); err != nil {
				slog.Warn("skills reload failed; keeping previous snapshot", "error", err)
			}
		}
	}
}
