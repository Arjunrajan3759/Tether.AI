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

	"github.com/tether-ai/tether/internal/attachment"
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
	Attachments struct {
		MaxFileBytes         int64         `yaml:"max_file_bytes"`
		MaxPages             int           `yaml:"max_pages"`
		MaxTextBytes         int           `yaml:"max_text_bytes"`
		MaxPromptBytes       int           `yaml:"max_prompt_bytes"`
		MaxImageBytes        int64         `yaml:"max_image_bytes"`
		MaxImagePixels       int64         `yaml:"max_image_pixels"`
		MaxConversationBytes int64         `yaml:"max_conversation_bytes"`
		MaxTotalBytes        int64         `yaml:"max_total_bytes"`
		ExtractionTimeout    time.Duration `yaml:"extraction_timeout"`
	} `yaml:"attachments"`
	Listen           string          `yaml:"listen"`
	Dev              bool            `yaml:"dev"`
	DevFrontend      string          `yaml:"dev_frontend,omitempty"`
	DiscoveryTimeout time.Duration   `yaml:"discovery_timeout"`
	Providers        Providers       `yaml:"providers"`
	ToolSupport      map[string]bool `yaml:"tool_support,omitempty"`
	VisionSupport    map[string]bool `yaml:"vision_support,omitempty"`
	Skills           struct {
		RunnersEnabled bool `yaml:"runners_enabled"`
	} `yaml:"skills"`
}

func Defaults() Config {
	cfg := Config{Listen: "127.0.0.1:8080", DiscoveryTimeout: discovery.DefaultTimeout, Providers: Providers{
		Ollama: discovery.DefaultOllamaURL, LMStudio: discovery.DefaultLMStudioURL,
		LlamaCPP: discovery.DefaultLlamaCPPURL, LocalAI: discovery.DefaultLocalAIURL,
		TextGen: discovery.DefaultTextGenURL, KoboldCPP: discovery.DefaultKoboldCPPURL,
		TabbyAPI: discovery.DefaultTabbyAPIURL, Custom: []ProviderConfig{},
	}}
	cfg.Attachments.MaxFileBytes = attachment.DefaultMaxFileBytes
	cfg.Attachments.MaxPages = attachment.DefaultMaxPages
	cfg.Attachments.MaxTextBytes = attachment.DefaultMaxTextBytes
	cfg.Attachments.MaxPromptBytes = attachment.DefaultMaxTextBytes
	cfg.Attachments.MaxImageBytes = attachment.DefaultMaxImageBytes
	cfg.Attachments.MaxImagePixels = attachment.DefaultMaxImagePixels
	cfg.Attachments.MaxConversationBytes = attachment.DefaultMaxConversationBytes
	cfg.Attachments.MaxTotalBytes = attachment.DefaultMaxTotalBytes
	cfg.Attachments.ExtractionTimeout = attachment.DefaultExtractionTimeout
	return cfg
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
	if err := (attachment.Limits{MaxConversationBytes: c.Attachments.MaxConversationBytes, MaxTotalBytes: c.Attachments.MaxTotalBytes, ExtractionTimeout: c.Attachments.ExtractionTimeout}).Validate(); err != nil {
		return err
	}
	if c.Attachments.MaxImageBytes < 1 || c.Attachments.MaxImageBytes > attachment.DefaultMaxImageBytes || c.Attachments.MaxImagePixels < 1 || c.Attachments.MaxImagePixels > attachment.DefaultMaxImagePixels {
		return fmt.Errorf("attachments image limits must be positive and no greater than 8388608 bytes / 16777216 pixels")
	}
	if c.Attachments.MaxPages <= 0 || c.Attachments.MaxPages > 1000 || c.Attachments.MaxTextBytes < 256 || c.Attachments.MaxTextBytes > 1<<20 || c.Attachments.MaxPromptBytes < 256 || c.Attachments.MaxPromptBytes > 1<<20 {
		return fmt.Errorf("attachments extraction limits require max_pages 1–1000 and max_text_bytes/max_prompt_bytes 256–1048576")
	}
	if c.Attachments.MaxFileBytes <= 0 || c.Attachments.MaxFileBytes > 1<<40 {
		return fmt.Errorf("attachments.max_file_bytes must be between 1 and 1099511627776")
	}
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
