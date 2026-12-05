package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoaderValidationAndSnapshot(t *testing.T) {
	dir := t.TempDir()
	fixtures := map[string]string{
		"valid":     "name: echo\ndescription: Echo text\ntrigger: /echo\n",
		"malformed": "name: [\n",
		"invalid":   "name: missing-description\n",
	}
	for name, data := range fixtures {
		folder := filepath.Join(dir, name)
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "skill.yaml"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "missing"), 0700); err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := registry.Snapshot()
	if len(snapshot) != 1 || !snapshot[0].Enabled {
		t.Fatalf("snapshot: %+v", snapshot)
	}
	snapshot[0].Name = "mutated"
	if _, ok := registry.Get("echo"); !ok {
		t.Fatal("snapshot mutation affected registry")
	}
	if _, args, ok := registry.MatchSlash(" /echo hello world "); !ok || args != "hello world" {
		t.Fatal("slash mismatch")
	}
	if _, _, ok := registry.MatchSlash("/echoes hello"); ok {
		t.Fatal("inexact slash match")
	}
	result, err := Load(filepath.Join(dir, "absent"))
	if err != nil || len(result) != 0 {
		t.Fatal("missing directory should be empty")
	}
}
