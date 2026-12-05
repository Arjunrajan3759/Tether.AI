package devmode

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tether-ai/tether/internal/skills"
)

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("watcher did not publish the expected snapshot")
}

func writeSkillFile(t *testing.T, root, folder, name, description string) string {
	t.Helper()
	dir := filepath.Join(root, folder)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "skill.yaml")
	if err := os.WriteFile(path, []byte("name: "+name+"\ndescription: "+description+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSkillWatcherEditsAtomicSavesAndDirectoryChanges(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skills")
	file := writeSkillFile(t, root, "echo", "echo", "original")
	library, err := skills.NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := NewSkillWatcher(root, library)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watcher.Watch(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("watcher did not exit on cancellation")
		}
	})
	writeSkillFile(t, root, "echo", "echo", "edited")
	waitFor(t, func() bool { skill, ok := library.Get("echo"); return ok && skill.Description == "edited" })
	swap := filepath.Join(filepath.Dir(file), "swap.yaml")
	if err := os.WriteFile(swap, []byte("name: echo\ndescription: atomic-save\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(swap, file); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { skill, ok := library.Get("echo"); return ok && skill.Description == "atomic-save" })
	writeSkillFile(t, root, "new", "second", "new folder")
	waitFor(t, func() bool { _, ok := library.Get("second"); return ok })
	if err := os.Rename(filepath.Join(root, "new"), filepath.Join(root, "renamed")); err != nil {
		t.Fatal(err)
	}
	writeSkillFile(t, root, "renamed", "second", "renamed folder")
	waitFor(t, func() bool { skill, ok := library.Get("second"); return ok && skill.Description == "renamed folder" })
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, ok := library.Get("echo"); return !ok })
	if err := os.WriteFile(file, []byte("name: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, ok := library.Get("echo"); ok {
		t.Fatal("malformed skill appeared")
	}
	writeSkillFile(t, root, "echo", "echo", "repaired")
	waitFor(t, func() bool { skill, ok := library.Get("echo"); return ok && skill.Description == "repaired" })
}

func TestSkillWatcherMissingAndReplacedRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "skills")
	library, err := skills.NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := NewSkillWatcher(root, library)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- watcher.Watch(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("watcher did not close")
		}
	})
	writeSkillFile(t, root, "first", "first", "created root")
	waitFor(t, func() bool { _, ok := library.Get("first"); return ok })
	// Windows cannot rename an ancestor with open watches in child directories.
	// Remove the child first and wait for its watch to be released.
	if err := os.Remove(filepath.Join(root, "first", "skill.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "first")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		if len(library.Snapshot()) != 0 {
			return false
		}
		for _, path := range watcher.backend.WatchList() {
			if path == filepath.Join(root, "first") {
				return false
			}
		}
		return true
	})
	var renameErr error
	for deadline := time.Now().Add(2 * time.Second); ; {
		renameErr = os.Rename(root, filepath.Join(parent, "old-skills"))
		if renameErr == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if renameErr != nil {
		t.Fatal(renameErr)
	}
	waitFor(t, func() bool { return len(library.Snapshot()) == 0 })
	writeSkillFile(t, root, "second", "second", "replaced root")
	waitFor(t, func() bool { _, ok := library.Get("second"); return ok && len(library.Snapshot()) == 1 })
}

func TestSkillWatcherValidationAndClose(t *testing.T) {
	if watcher, err := NewSkillWatcher("relative", nil); err == nil {
		watcher.Close()
		t.Fatal("invalid watcher configuration accepted")
	}
	root := t.TempDir()
	library, err := skills.NewRegistry(root)
	if err != nil {
		t.Fatal(err)
	}
	watcher, err := NewSkillWatcher(root, library)
	if err != nil {
		t.Fatal(err)
	}
	if err := watcher.Close(); err != nil {
		t.Fatal(err)
	}
	if err := watcher.Watch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := watcher.Watch(context.Background()); err == nil {
		t.Fatal("watcher could be started twice")
	}
}
