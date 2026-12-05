package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Paths struct {
	ConfigFile string
	DataDir    string
	DBPath     string
	SkillsDir  string
	LogDir     string
}

// DesktopProfileDir keeps the native renderer's cookies/preferences portable.
func (p Paths) DesktopProfileDir() string { return filepath.Join(p.DataDir, "webview2") }
func (p Paths) OllamaLogPath() string     { return filepath.Join(p.LogDir, "ollama.log") }

// ResolvePaths is the single authority for environment and platform paths.
// Explicit override > TETHER_HOME > platform conventions > executable directory.
func ResolvePaths(tetherHomeOverride string) (Paths, error) {
	return resolvePaths(tetherHomeOverride, pathEnvironment{
		goos: runtime.GOOS, getenv: os.Getenv,
		userHomeDir: os.UserHomeDir, executable: os.Executable,
	})
}

// Dependencies are passed per call so every platform branch can be tested on
// any host without mutable package-level hooks or changes to the public API.
type pathEnvironment struct {
	goos        string
	getenv      func(string) string
	userHomeDir func() (string, error)
	executable  func() (string, error)
}

func resolvePaths(tetherHomeOverride string, env pathEnvironment) (Paths, error) {
	home := tetherHomeOverride
	if home == "" {
		home = env.getenv("TETHER_HOME")
	}
	if home == "" {
		switch env.goos {
		case "windows":
			if base := env.getenv("APPDATA"); filepath.IsAbs(base) {
				home = filepath.Join(base, "tether")
			}
		case "darwin":
			if base, err := env.userHomeDir(); err == nil && filepath.IsAbs(base) {
				home = filepath.Join(base, "Library", "Application Support", "tether")
			}
		default:
			if base := env.getenv("XDG_DATA_HOME"); filepath.IsAbs(base) {
				home = filepath.Join(base, "tether")
			} else if base, err := env.userHomeDir(); err == nil && filepath.IsAbs(base) {
				home = filepath.Join(base, ".local", "share", "tether")
			}
		}
	}
	if home == "" {
		exe, err := env.executable()
		if err != nil {
			return Paths{}, fmt.Errorf("resolve executable directory: %w", err)
		}
		if !filepath.IsAbs(exe) {
			return Paths{}, fmt.Errorf("executable path must be absolute")
		}
		home = filepath.Dir(exe)
	}
	if strings.ContainsRune(home, '\x00') {
		return Paths{}, fmt.Errorf("application home contains a NUL character")
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return Paths{}, fmt.Errorf("resolve application home: %w", err)
	}
	return Paths{ConfigFile: filepath.Join(home, "config.yaml"), DataDir: filepath.Join(home, "data"), DBPath: filepath.Join(home, "data", "tether.db"), SkillsDir: filepath.Join(home, "skills"), LogDir: filepath.Join(home, "logs")}, nil
}

// ResolveConfigFile keeps explicit CLI path resolution in the config package.
func ResolveConfigFile(paths Paths, override string) (Paths, error) {
	if override == "" {
		return paths, nil
	}
	if strings.ContainsRune(override, '\x00') {
		return Paths{}, fmt.Errorf("config path contains a NUL character")
	}
	name, err := filepath.Abs(override)
	if err != nil {
		return Paths{}, err
	}
	paths.ConfigFile = name
	return paths, nil
}

func (p Paths) Ensure() error {
	for _, dir := range []string{filepath.Dir(p.ConfigFile), p.DataDir, p.SkillsDir, p.LogDir} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create application directory %q: %w", dir, err)
		}
	}
	return nil
}
