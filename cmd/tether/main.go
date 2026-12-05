package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tether-ai/tether/internal/attachment"
	"github.com/tether-ai/tether/internal/attachment/extractors"
	"github.com/tether-ai/tether/internal/config"
	"github.com/tether-ai/tether/internal/conversation"
	"github.com/tether-ai/tether/internal/desktop"
	"github.com/tether-ai/tether/internal/devmode"
	"github.com/tether-ai/tether/internal/discovery"
	"github.com/tether-ai/tether/internal/runtime"
	"github.com/tether-ai/tether/internal/server"
	"github.com/tether-ai/tether/internal/skills"
	examples "github.com/tether-ai/tether/skills"
	webassets "github.com/tether-ai/tether/web"
)

type registeredDiscovery struct{}

// Installer builds the command with desktop/managed mode as its defaults.
var defaultDesktop = "false"
var defaultManagedOllama = "false"

func (registeredDiscovery) Discover(ctx context.Context, timeout time.Duration) ([]discovery.Model, []discovery.ProviderStatus) {
	return discovery.DiscoverAll(ctx, timeout)
}
func (registeredDiscovery) Resolve(ctx context.Context, id string, timeout time.Duration) (discovery.Model, error) {
	return discovery.ResolveModel(ctx, id, timeout)
}

func main() {
	if err := run(); err != nil {
		slog.Error("tether stopped", "error", err)
		os.Exit(1)
	}
}
func run() error {
	dev := flag.Bool("dev", false, "serve live frontend and enable developer routes")
	desktopMode := flag.Bool("desktop", defaultDesktop == "true", "open the Windows desktop app with its local backend")
	desktopWorker := flag.Bool("desktop-worker", false, "internal supervised desktop worker")
	managedOllama := flag.Bool("managed-ollama", defaultManagedOllama == "true", "start a private Ollama daemon and stop it with the desktop app")
	listen := flag.String("listen", "", "HTTP listen address")
	configFile := flag.String("config", "", "configuration file path")
	flag.Parse()
	if *managedOllama && !*desktopMode {
		return fmt.Errorf("--managed-ollama requires --desktop")
	}
	if *desktopMode && !*desktopWorker {
		return desktop.Supervise(os.Args[1:])
	}
	paths, err := config.ResolvePaths("")
	if err != nil {
		return err
	}
	paths, err = config.ResolveConfigFile(paths, *configFile)
	if err != nil {
		return err
	}
	if err := paths.Ensure(); err != nil {
		return err
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return err
	}
	if *managedOllama {
		endpoint, stopOllama, err := desktop.StartOllama(context.Background(), paths.OllamaLogPath(), func(ctx context.Context, endpoint string) error {
			_, err := (&discovery.OllamaProvider{BaseURL: endpoint}).Discover(ctx)
			return err
		})
		if err != nil {
			return err
		}
		defer stopOllama()
		cfg.Providers.Ollama = endpoint
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "dev" {
			cfg.Dev = *dev
		}
		if f.Name == "listen" {
			cfg.Listen = *listen
		}
	})
	store, err := conversation.Open(context.Background(), paths.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()
	attachments, err := attachment.New(context.Background(), paths.DataDir, store, cfg.Attachments.MaxFileBytes)
	if err != nil {
		return fmt.Errorf("initialize attachments: %w", err)
	}
	if err = attachments.ConfigureLimits(context.Background(), attachment.Limits{MaxConversationBytes: cfg.Attachments.MaxConversationBytes, MaxTotalBytes: cfg.Attachments.MaxTotalBytes, ExtractionTimeout: cfg.Attachments.ExtractionTimeout}); err != nil {
		return err
	}
	if err = attachments.EnableExtraction(context.Background(), attachment.ExtractOptions{MaxPages: cfg.Attachments.MaxPages, MaxTextBytes: cfg.Attachments.MaxTextBytes, MaxImageBytes: cfg.Attachments.MaxImageBytes, MaxImagePixels: cfg.Attachments.MaxImagePixels}, extractors.Text{}, extractors.PDF{}, extractors.Image{}, extractors.Office{}); err != nil {
		return err
	}
	defer attachments.Close()
	for _, endpoint := range []config.ProviderConfig{
		{Name: "ollama", URL: cfg.Providers.Ollama},
		{Name: "lmstudio", URL: cfg.Providers.LMStudio},
		{Name: "llamacpp", URL: cfg.Providers.LlamaCPP},
		{Name: "localai", URL: cfg.Providers.LocalAI},
		{Name: "textgen", URL: cfg.Providers.TextGen},
		{Name: "koboldcpp", URL: cfg.Providers.KoboldCPP},
		{Name: "tabbyapi", URL: cfg.Providers.TabbyAPI},
	} {
		if err := discovery.ConfigureEndpoint(endpoint.Name, endpoint.URL); err != nil {
			return err
		}
	}
	for _, p := range cfg.Providers.Custom {
		if err := discovery.Register(&discovery.GenericProvider{ProviderName: p.Name, BaseURL: p.URL}); err != nil {
			return err
		}
	}
	discovery.Freeze()
	if err := skills.Bootstrap(paths.SkillsDir, examples.Files); err != nil {
		slog.Warn("skill bootstrap unavailable", "error", err)
	}
	library, err := skills.NewRegistry(paths.SkillsDir)
	if err != nil {
		slog.Warn("skills unavailable", "error", err)
	}
	var registry skills.Registry
	if library != nil {
		registry = library
	}
	if cfg.Dev && library != nil {
		watcher, err := devmode.NewSkillWatcher(paths.SkillsDir, library)
		if err != nil {
			slog.Warn("skills watching unavailable", "error", err)
		} else {
			watchCtx, stopWatching := context.WithCancel(context.Background())
			watchDone := make(chan struct{})
			go func() {
				defer close(watchDone)
				if err := watcher.Watch(watchCtx); err != nil {
					slog.Warn("skills watching stopped", "error", err)
				}
			}()
			defer func() { stopWatching(); <-watchDone }()
		}
	}
	assets, err := webassets.Assets()
	if err != nil {
		return err
	}
	static := server.Static(assets)
	if cfg.Dev {
		if cfg.DevFrontend == "" {
			static = server.DevelopmentStatic()
		} else {
			static, err = server.DevelopmentStaticAt(cfg.DevFrontend)
			if err != nil {
				return err
			}
		}
	}
	handler := server.New(server.Options{Dev: cfg.Dev, Timeout: cfg.DiscoveryTimeout, Discovery: registeredDiscovery{}, Resolver: registeredDiscovery{}, Store: store, Runtime: &runtime.OpenAIClient{}, Skills: registry, Static: static, ToolSupport: cfg.ToolSupport, VisionSupport: cfg.VisionSupport, Attachments: attachments, MaxAttachmentBytes: cfg.Attachments.MaxFileBytes, MaxAttachmentPromptBytes: cfg.Attachments.MaxPromptBytes})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	var window *desktop.Options
	if *desktopMode {
		window = &desktop.Options{ProfileDir: paths.DesktopProfileDir()}
	}
	return serveApplication(ctx, stop, srv, window)
}

func serveApplication(ctx context.Context, stop context.CancelFunc, srv *http.Server, window *desktop.Options) error {
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	served := make(chan error, 1)
	go func() {
		served <- srv.Serve(listener)
		stop()
	}()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			_ = srv.Close()
		}
	}()
	slog.Info("Tether.AI listening", "url", origin, "desktop", window != nil)
	var windowErr error
	if window != nil {
		window.URL = origin
		windowErr = desktop.Run(ctx, *window)
		stop()
	}
	err = <-served
	stop()
	<-shutdownDone
	if windowErr != nil {
		return windowErr
	}
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}
