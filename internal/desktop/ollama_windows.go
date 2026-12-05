//go:build windows

package desktop

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// StartOllama launches a private daemon using the installed Ollama binary and
// its normal model cache. Readiness is supplied by discovery, not duplicated.
// It never connects to or terminates an existing shared Ollama service.
func StartOllama(ctx context.Context, logPath string, ready func(context.Context, string) error) (string, func(), error) {
	binary, err := exec.LookPath("ollama")
	if err != nil {
		return "", nil, fmt.Errorf("Ollama is required for managed mode: %w", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return "", nil, err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return "", nil, err
	}
	command := exec.Command(binary, "serve")
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !strings.EqualFold(key, "OLLAMA_HOST") {
			command.Env = append(command.Env, value)
		}
	}
	command.Env = append(command.Env, "OLLAMA_HOST="+address)
	command.Stdout, command.Stderr = log, log
	if err := command.Start(); err != nil {
		log.Close()
		return "", nil, err
	}
	done := make(chan struct{})
	go func() { _ = command.Wait(); close(done) }()
	var once sync.Once
	stop := func() { once.Do(func() { _ = command.Process.Kill(); <-done; _ = log.Close() }) }
	endpoint := "http://" + address
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		probe, finish := context.WithTimeout(startup, time.Second)
		err := ready(probe, endpoint)
		finish()
		if err == nil {
			return endpoint, stop, nil
		}
		select {
		case <-startup.Done():
			stop()
			return "", nil, fmt.Errorf("managed Ollama startup: %w (see %s)", startup.Err(), logPath)
		case <-done:
			stop()
			return "", nil, fmt.Errorf("managed Ollama exited during startup (see %s)", logPath)
		case <-time.After(100 * time.Millisecond):
		}
	}
}
