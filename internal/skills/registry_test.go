package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/tether-ai/tether/internal/config"
	examples "github.com/tether-ai/tether/skills"
)

func writeSkill(t *testing.T, dir, name, text string) {
	t.Helper()
	folder := filepath.Join(dir, name)
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "skill.yaml"), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestExampleBootstrapAndMissingLibrary(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	library, err := NewRegistry(paths.SkillsDir)
	if err != nil || len(library.Snapshot()) != 0 {
		t.Fatalf("missing library: %v", err)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(paths.SkillsDir, examples.Files); err != nil {
		t.Fatal(err)
	}
	if err := library.Reload(); err != nil {
		t.Fatal(err)
	}
	skill, ok := library.Get("example-echo")
	if !ok || !skill.Enabled || skill.System == "" || skill.Runner != "none" {
		t.Fatalf("example: %+v", skill)
	}
	path := filepath.Join(paths.SkillsDir, "example-echo", "skill.yaml")
	custom := []byte("name: edited\ndescription: Keep local edits\n")
	if err := os.WriteFile(path, custom, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(paths.SkillsDir, examples.Files); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != string(custom) {
		t.Fatal("bootstrap overwrote existing data")
	}
}

func TestSnapshotDeepCopyAndSkipInvalid(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "valid", "name: echo\ndescription: Echo\nsystem: Keep it short\ntools:\n  - name: echo\n    description: Echo text\n    parameters:\n      type: object\n      properties:\n        text:\n          type: string\n      required: [text]\n")
	writeSkill(t, dir, "bad", "name: [\n")
	writeSkill(t, dir, "unknown", "name: unknown\ndescription: Bad\nunknown: true\n")
	writeSkill(t, dir, "non-json", "name: incompatible\ndescription: Bad nested map\ntools:\n  - name: bad\n    description: Invalid schema\n    parameters:\n      properties:\n        ? [one, two]\n        : value\n")
	registry, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := registry.Snapshot()
	if len(snapshot) != 1 {
		t.Fatalf("invalid skills not skipped: %+v", snapshot)
	}
	snapshot[0].Tools[0].Parameters["properties"].(map[string]any)["text"].(map[string]any)["type"] = "mutated"
	snapshot[0].Tools[0].Parameters["required"].([]any)[0] = "mutated"
	fresh, _ := registry.Get("echo")
	if fresh.Tools[0].Parameters["properties"].(map[string]any)["text"].(map[string]any)["type"] != "string" || fresh.Tools[0].Parameters["required"].([]any)[0] != "text" {
		t.Fatal("nested snapshot mutation reached registry")
	}
}

func TestConcurrentSnapshotsDuringReload(t *testing.T) {
	dir := t.TempDir()
	publish := func(generation int) {
		for _, name := range []string{"first", "second"} {
			writeSkill(t, dir, name, fmt.Sprintf("name: %s\ndescription: Valid\nsystem: generation-%d\n", name, generation))
		}
	}
	publish(0)
	registry, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	failures := make(chan string, 8)
	var readers sync.WaitGroup
	for i := 0; i < 8; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snapshot := registry.Snapshot()
				if len(snapshot) != 2 || snapshot[0].System != snapshot[1].System {
					select {
					case failures <- "torn snapshot":
					default:
					}
					return
				}
				snapshot[0].System = "reader mutation"
			}
		}()
	}
	for generation := 1; generation <= 30; generation++ {
		publish(generation)
		if err := registry.Reload(); err != nil {
			close(stop)
			readers.Wait()
			t.Fatal(err)
		}
	}
	close(stop)
	readers.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
	if snapshot := registry.Snapshot(); snapshot[0].System != "generation-30" {
		t.Fatalf("reload not published: %+v", snapshot)
	}
}

func TestSkillsHomeRelocation(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"first", "second"} {
		t.Setenv("TETHER_HOME", filepath.Join(root, name))
		paths, err := config.ResolvePaths("")
		if err != nil {
			t.Fatal(err)
		}
		writeSkill(t, paths.SkillsDir, name, fmt.Sprintf("name: %s\ndescription: Local library\n", name))
		library, err := NewRegistry(paths.SkillsDir)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := library.Snapshot()
		if len(snapshot) != 1 || snapshot[0].Name != name {
			t.Fatalf("wrong home skills: %+v", snapshot)
		}
	}
}
