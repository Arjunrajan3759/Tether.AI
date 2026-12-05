package config

import (
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tether-ai/tether/internal/discovery"
	"gopkg.in/yaml.v3"
)

type ProviderConfig struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}
type Providers struct {
	Ollama    string           `yaml:"ollama"`
	LMStudio  string           `yaml:"lmstudio"`
	LlamaCPP  string           `yaml:"llamacpp"`
	LocalAI   string           `yaml:"localai"`
	TextGen   string           `yaml:"textgen"`
	KoboldCPP string           `yaml:"koboldcpp"`
	TabbyAPI  string           `yaml:"tabbyapi"`
	Custom    []ProviderConfig `yaml:"custom"`
}
type Config struct {
	Listen           string          `yaml:"listen"`
	Dev              bool            `yaml:"dev"`
	DevFrontend      string          `yaml:"dev_frontend,omitempty"`
	DiscoveryTimeout time.Duration   `yaml:"discovery_timeout"`
	Providers        Providers       `yaml:"providers"`
	ToolSupport      map[string]bool `yaml:"tool_support,omitempty"`
	Skills           struct {
		RunnersEnabled bool `yaml:"runners_enabled"`
	} `yaml:"skills"`
}

func Defaults() Config {
	return Config{Listen: "127.0.0.1:8080", DiscoveryTimeout: discovery.DefaultTimeout, Providers: Providers{
		Ollama: discovery.DefaultOllamaURL, LMStudio: discovery.DefaultLMStudioURL,
		LlamaCPP: discovery.DefaultLlamaCPPURL, LocalAI: discovery.DefaultLocalAIURL,
		TextGen: discovery.DefaultTextGenURL, KoboldCPP: discovery.DefaultKoboldCPPURL,
		TabbyAPI: discovery.DefaultTabbyAPIURL, Custom: []ProviderConfig{},
	}}
}

// Load uses environment > YAML > defaults. Unknown YAML keys are ignored.
// TETHER_HOME is handled by ResolvePaths; CLI flags override in main.
func Load(path string) (Config, error) {
	cfg := Defaults()
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		if err := writeDefaults(path); err != nil {
			return Config{}, err
		}
		file, err = os.Open(path)
	}
	if err != nil {
		return Config{}, fmt.Errorf("open config %q: %w", path, err)
	}
	defer file.Close()
	decoder := yaml.NewDecoder(file)
	if err := decoder.Decode(&cfg); err != nil && err != io.EOF {
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Config{}, fmt.Errorf("config %q must contain a single YAML document", path)
	}
	if value := os.Getenv("TETHER_LISTEN"); value != "" {
		cfg.Listen = value
	}
	if value := os.Getenv("TETHER_DEV"); value != "" {
		cfg.Dev, err = strconv.ParseBool(value)
		if err != nil {
			return Config{}, fmt.Errorf("TETHER_DEV: %w", err)
		}
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("config %q: %w", path, err)
	}
	return cfg, nil
}

// writeDefaults never truncates a configuration that another process created.
// Existing malformed or unreadable files are reported, never replaced.
func writeDefaults(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := yaml.Marshal(Defaults())
	if err != nil {
		return fmt.Errorf("encode defaults: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create default config %q: %w", path, err)
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(path)
		if writeErr != nil {
			return fmt.Errorf("write default config: %w", writeErr)
		}
		return fmt.Errorf("close default config: %w", closeErr)
	}
	return nil
}

func (c Config) validate() error {
	_, port, err := net.SplitHostPort(c.Listen)
	if err != nil || strings.TrimSpace(c.Listen) != c.Listen {
		return fmt.Errorf("listen must be a host:port address")
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 0 || number > 65535 {
		return fmt.Errorf("listen port must be between 0 and 65535")
	}
	if c.DiscoveryTimeout <= 0 {
		return fmt.Errorf("discovery_timeout must be positive")
	}
	return nil
}
