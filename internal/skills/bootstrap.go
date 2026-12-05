package skills

import (
	"io/fs"
	"os"
	"path/filepath"
)

// Bootstrap copies example data only when the target directory is empty.
func Bootstrap(dir string, examples fs.FS) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return nil
	}
	return fs.WalkDir(examples, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		target := filepath.Join(dir, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		data, err := fs.ReadFile(examples, path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0600)
	})
}
