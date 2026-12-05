package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TESTS.MD 1.1: the public function uses the host's native platform default.
func TestResolvePathsPlatformDefault(t *testing.T) {
	clearConfigEnv(t)
	base := t.TempDir()
	t.Setenv("APPDATA", base)
	t.Setenv("XDG_DATA_HOME", base)
	t.Setenv("HOME", base)
	t.Setenv("USERPROFILE", base)
	want := filepath.Join(base, "tether")
	if runtime.GOOS == "darwin" {
		want = filepath.Join(base, "Library", "Application Support", "tether")
	}
	got, err := ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	assertPaths(t, got, want)
}

// Every platform branch runs on any host, using host-native filesystem syntax.
func TestResolvePathsPlatformMatrix(t *testing.T) {
	base := t.TempDir()
	profile := filepath.Join(base, "profile")
	platform := filepath.Join(base, "platform")
	bin := filepath.Join(base, "bin")
	for _, tc := range []struct{ name, goos, appdata, xdg, profile, want string }{
		{"windows", "windows", platform, "", profile, filepath.Join(platform, "tether")},
		{"windows-missing-appdata", "windows", "", "", profile, bin},
		{"windows-relative-appdata", "windows", "relative", "", profile, bin},
		{"macos", "darwin", "", platform, profile, filepath.Join(profile, "Library", "Application Support", "tether")},
		{"linux-xdg", "linux", "", platform, profile, filepath.Join(platform, "tether")},
		{"linux-home", "linux", "", "", profile, filepath.Join(profile, ".local", "share", "tether")},
		{"linux-relative-xdg", "linux", "", "relative", profile, filepath.Join(profile, ".local", "share", "tether")},
		{"macos-no-home", "darwin", "", "", "", bin},
		{"linux-no-home", "linux", "", "", "", bin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := pathEnvironment{
				goos:   tc.goos,
				getenv: func(key string) string { return map[string]string{"APPDATA": tc.appdata, "XDG_DATA_HOME": tc.xdg}[key] },
				userHomeDir: func() (string, error) {
					if tc.profile == "" {
						return "", errors.New("no home")
					}
					return tc.profile, nil
				},
				executable: func() (string, error) { return filepath.Join(bin, "tether"), nil },
			}
			got, err := resolvePaths("", env)
			if err != nil {
				t.Fatal(err)
			}
			assertPaths(t, got, tc.want)
		})
	}
}

// TESTS.MD 1.2/1.6: every path, including DataDir, follows TETHER_HOME.
func TestResolvePathsOverrides(t *testing.T) {
	clearConfigEnv(t)
	home := filepath.Join(t.TempDir(), "new-home")
	t.Setenv("TETHER_HOME", home)
	got, err := ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	assertPaths(t, got, home)
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatal("path resolution wrote to disk")
	}
	explicit := t.TempDir()
	got, err = ResolvePaths(explicit)
	if err != nil {
		t.Fatal(err)
	}
	assertPaths(t, got, explicit)
	got, err = ResolvePaths(".")
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	assertPaths(t, got, cwd)
}

// TESTS.MD 1.3: portable mode uses an explicit home override, not YAML
// which could only be read after paths were already resolved.
func TestResolvePathsBinaryAdjacentOverride(t *testing.T) {
	clearConfigEnv(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Dir(exe)
	t.Setenv("TETHER_HOME", t.TempDir())
	got, err := ResolvePaths(home)
	if err != nil {
		t.Fatal(err)
	}
	assertPaths(t, got, home)
	t.Setenv("TETHER_HOME", home)
	got, err = ResolvePaths("")
	if err != nil {
		t.Fatal(err)
	}
	assertPaths(t, got, home)
}

func TestResolvePathsErrors(t *testing.T) {
	sentinel := errors.New("executable unavailable")
	env := pathEnvironment{goos: "windows", getenv: func(string) string { return "" }, executable: func() (string, error) { return "", sentinel }}
	if _, err := resolvePaths("", env); !errors.Is(err, sentinel) {
		t.Fatalf("lost executable error: %v", err)
	}
	if _, err := resolvePaths("bad\x00path", env); err == nil {
		t.Fatal("NUL path accepted")
	}
	env.executable = func() (string, error) { return "relative", nil }
	if _, err := resolvePaths("", env); err == nil {
		t.Fatal("relative executable accepted")
	}
}

func TestResolveConfigOverrideAndEnsure(t *testing.T) {
	clearConfigEnv(t)
	home := t.TempDir()
	paths, err := ResolvePaths(home)
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := ResolveConfigFile(paths, "")
	if err != nil || unchanged != paths {
		t.Fatal("empty override changed paths")
	}
	custom := filepath.Join(home, "custom", "settings.yaml")
	got, err := ResolveConfigFile(paths, custom)
	if err != nil {
		t.Fatal(err)
	}
	want := paths
	want.ConfigFile = custom
	if got != want {
		t.Fatal("config override relocated data")
	}
	relative, err := ResolveConfigFile(paths, "settings.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(relative.ConfigFile) {
		t.Fatal("relative filename not normalized")
	}
	if _, err := ResolveConfigFile(paths, "bad\x00path"); err == nil {
		t.Fatal("NUL config path accepted")
	}
	for i := 0; i < 2; i++ {
		if err := got.Ensure(); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{filepath.Dir(custom), got.DataDir, got.SkillsDir, got.LogDir} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("missing directory %q: %v", dir, err)
		}
	}
	blocker := filepath.Join(home, "blocker")
	if err := os.WriteFile(blocker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	broken := paths
	broken.DataDir = filepath.Join(blocker, "data")
	if err := broken.Ensure(); err == nil {
		t.Fatal("Ensure ignored filesystem error")
	}
}

func assertPaths(t *testing.T, got Paths, home string) {
	t.Helper()
	want := Paths{ConfigFile: filepath.Join(home, "config.yaml"), DataDir: filepath.Join(home, "data"), DBPath: filepath.Join(home, "data", "tether.db"), SkillsDir: filepath.Join(home, "skills"), LogDir: filepath.Join(home, "logs")}
	if got != want {
		t.Fatalf("paths:\n got %+v\nwant %+v", got, want)
	}
}
