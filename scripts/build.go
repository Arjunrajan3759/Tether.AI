//go:build ignore

// Build release binaries without shell-specific environment assignment.
// Run from the repository root: go run ./scripts/build.go
package main

import (
	"debug/buildinfo"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	goCommand := flag.String("go", "go", "Go executable")
	output := flag.String("out", "build", "artifact directory")
	flag.Parse()
	targets := flag.Args()
	if len(targets) == 0 {
		targets = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}
	}
	if err := os.MkdirAll(*output, 0755); err != nil {
		fail(err)
	}
	for _, target := range targets {
		parts := strings.Split(target, "/")
		if len(parts) != 2 || (parts[0] != "linux" && parts[0] != "darwin" && parts[0] != "windows") || (parts[1] != "amd64" && parts[1] != "arm64") {
			fail(fmt.Errorf("unsupported release target %q", target))
		}
		name := "tether-" + parts[0] + "-" + parts[1]
		if parts[0] == "windows" {
			name += ".exe"
		}
		path := filepath.Join(*output, name)
		command := exec.Command(*goCommand, "build", "-trimpath", "-o", path, "./cmd/tether")
		for _, entry := range os.Environ() {
			key, _, _ := strings.Cut(entry, "=")
			if !strings.EqualFold(key, "GOOS") && !strings.EqualFold(key, "GOARCH") && !strings.EqualFold(key, "CGO_ENABLED") {
				command.Env = append(command.Env, entry)
			}
		}
		command.Env = append(command.Env, "GOOS="+parts[0], "GOARCH="+parts[1], "CGO_ENABLED=0")
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		fmt.Printf("Building %s (CGO_ENABLED=0)\n", target)
		if err := command.Run(); err != nil {
			fail(err)
		}
		info, err := buildinfo.ReadFile(path)
		if err != nil {
			fail(err)
		}
		settings := map[string]string{}
		for _, setting := range info.Settings {
			settings[setting.Key] = setting.Value
		}
		if settings["CGO_ENABLED"] != "0" || settings["GOOS"] != parts[0] || settings["GOARCH"] != parts[1] {
			fail(fmt.Errorf("unexpected build settings for %s: %v", path, settings))
		}
		fmt.Printf("Verified %s\n", path)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
