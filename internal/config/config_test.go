package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"TETHER_HOME", "TETHER_LISTEN", "TETHER_DEV"} {
		t.Setenv(key, "")
	}
}

func TestToolSupportOverrides(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, "tool_support:\n  custom/known: true\n  ollama/disabled: false\n")
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !config.ToolSupport["custom/known"] || config.ToolSupport["ollama/disabled"] {
		t.Fatalf("tool support overrides: %+v", config.ToolSupport)
	}
	if _, present := config.ToolSupport["custom/unknown"]; present {
		t.Fatal("unknown capability should remain unknown")
	}
}

// TESTS.MD 1.4: Load alone supports a new nested configuration directory.
func TestLoadMissingConfig(t *testing.T) {
	clearConfigEnv(t)
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, Defaults()) {
		t.Fatalf("defaults: %+v", got)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) == 0 {
		t.Fatal("default config is empty")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Fatal("config accessible to other users")
		}
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, got) {
		t.Fatal("defaults did not survive YAML reload")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("existing config rewritten")
	}
}

// TESTS.MD 1.5: unknown keys, including nested keys, stay forward compatible.
func TestLoadUnknownKeys(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, "listen: 127.0.0.1:9010\nfuture_key: true\nproviders:\n  future_provider: {}\nskills:\n  future_setting: true\n")
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Listen != "127.0.0.1:9010" || got.Providers.Ollama != Defaults().Providers.Ollama {
		t.Fatalf("known values/defaults lost: %+v", got)
	}
}

// TESTS.MD 1.6: environment > file > defaults, without saving environment to disk.
func TestLoadEnvironmentPrecedence(t *testing.T) {
	clearConfigEnv(t)
	path := writeConfig(t, "listen: 127.0.0.1:9010\ndev: true\ndiscovery_timeout: 2s\n")
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Listen != "127.0.0.1:9010" || !got.Dev || got.DiscoveryTimeout != 2*time.Second {
		t.Fatal("file did not override defaults")
	}
	t.Setenv("TETHER_LISTEN", "127.0.0.1:9011")
	t.Setenv("TETHER_DEV", "0")
	got, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Listen != "127.0.0.1:9011" || got.Dev {
		t.Fatal("environment did not override file")
	}
	t.Setenv("TETHER_DEV", "1")
	missing := filepath.Join(t.TempDir(), "config.yaml")
	got, err = Load(missing)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Dev || got.Listen != "127.0.0.1:9011" {
		t.Fatal("environment lost on first run")
	}
	t.Setenv("TETHER_DEV", "")
	t.Setenv("TETHER_LISTEN", "")
	got, err = Load(missing)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, Defaults()) {
		t.Fatal("environment persisted into defaults")
	}
}

func TestLoadValidationPreservesFiles(t *testing.T) {
	for _, tc := range []struct{ name, yaml, env, value, want string }{
		{"malformed", "listen: [", "", "", "decode config"},
		{"documents", "listen: 127.0.0.1:9010\n---\ndev: true\n", "", "", "single YAML document"},
		{"address", "listen: invalid\n", "", "", "host:port"},
		{"negative-port", "listen: 127.0.0.1:-1\n", "", "", "listen port"},
		{"large-port", "listen: 127.0.0.1:65536\n", "", "", "listen port"},
		{"named-port", "listen: 127.0.0.1:http\n", "", "", "listen port"},
		{"duration", "discovery_timeout: 0s\n", "", "", "discovery_timeout"},
		{"attachment-zero", "attachments:\n  max_file_bytes: 0\n", "", "", "attachments.max_file_bytes"},
		{"attachment-negative", "attachments:\n  max_file_bytes: -1\n", "", "", "attachments.max_file_bytes"},
		{"attachment-overflow", "attachments:\n  max_file_bytes: 1099511627777\n", "", "", "attachments.max_file_bytes"},
		{"attachment-pages", "attachments:\n  max_pages: 0\n", "", "", "attachments extraction limits"},
		{"attachment-text", "attachments:\n  max_text_bytes: 0\n", "", "", "attachments extraction limits"},
		{"attachment-prompt", "attachments:\n  max_prompt_bytes: 1048577\n", "", "", "attachments extraction limits"},
		{"attachment-image-bytes", "attachments:\n  max_image_bytes: 8388609\n", "", "", "attachments image limits"},
		{"attachment-image-pixels", "attachments:\n  max_image_pixels: 0\n", "", "", "attachments image limits"},
		{"attachment-conversation-quota", "attachments:\n  max_conversation_bytes: 0\n", "", "", "storage quotas"},
		{"attachment-total-quota", "attachments:\n  max_total_bytes: -1\n", "", "", "storage quotas"},
		{"attachment-quota-overflow", "attachments:\n  max_total_bytes: 1099511627777\n", "", "", "storage quotas"},
		{"attachment-timeout-zero", "attachments:\n  extraction_timeout: 0s\n", "", "", "extraction timeout"},
		{"attachment-timeout-large", "attachments:\n  extraction_timeout: 21s\n", "", "", "extraction timeout"},
		{"boolean-env", "", "TETHER_DEV", "maybe", "TETHER_DEV"},
		{"address-env", "", "TETHER_LISTEN", "bad", "host:port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			if tc.env != "" {
				t.Setenv(tc.env, tc.value)
			}
			path := writeConfig(t, tc.yaml)
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != tc.yaml {
				t.Fatal("invalid config overwritten")
			}
		})
	}
}

func TestLoadEmptyAndEphemeralAddress(t *testing.T) {
	clearConfigEnv(t)
	got, err := Load(writeConfig(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, Defaults()) {
		t.Fatal("empty YAML lost defaults")
	}
	if _, err := Load(writeConfig(t, "listen: '[::1]:0'\n")); err != nil {
		t.Fatal(err)
	}
}

func TestLoadFilesystemErrors(t *testing.T) {
	clearConfigEnv(t)
	dir := t.TempDir()
	if _, err := Load(dir); err == nil {
		t.Fatal("directory accepted as config")
	}
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(blocker, "config.yaml")); err == nil {
		t.Fatal("unusable parent accepted")
	}
	data, err := os.ReadFile(blocker)
	if err != nil || string(data) != "keep" {
		t.Fatal("blocking file changed")
	}
}

func TestExampleConfig(t *testing.T) {
	clearConfigEnv(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "configs", "config.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := Load(writeConfig(t, string(data)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, Defaults()) {
		t.Fatalf("example differs from defaults: %+v", got)
	}
}

func writeConfig(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
