package config

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// TESTS.MD 1.7: run the actual built binary with isolated platform defaults,
// working directory and executable location. Only TETHER_HOME may change.
func TestStartupHomeIsolation(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	work := filepath.Join(root, "work")
	platformHome := filepath.Join(root, "platform-home")
	for _, dir := range []string{binDir, work, platformHome} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(binDir, "tether")
	goBinary := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		binary += ".exe"
		goBinary += ".exe"
	}
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, goBinary, "build", "-o", binary, "./cmd/tether")
	build.Dir = filepath.Join("..", "..")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build startup fixture: %v\n%s", err, output)
	}

	home := filepath.Join(root, "tether-home")
	before := snapshotOutsideHome(t, root, home)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "--listen", address)
	command.Dir = work
	blocked := map[string]bool{"HOME": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true, "XDG_DATA_HOME": true, "XDG_CONFIG_HOME": true}
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		key = strings.ToUpper(key)
		if !strings.HasPrefix(key, "TETHER_") && !blocked[key] {
			command.Env = append(command.Env, value)
		}
	}
	for key := range blocked {
		command.Env = append(command.Env, key+"="+platformHome)
	}
	// The CLI listen flag must win over this environment value too.
	command.Env = append(command.Env, "TETHER_HOME="+home, "TETHER_DEV=0", "TETHER_LISTEN=127.0.0.1:1")
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = command.Process.Kill()
			_ = command.Wait()
			if t.Failed() {
				t.Log(output.String())
			}
		})
	}
	t.Cleanup(stop)
	client := &http.Client{Timeout: 200 * time.Millisecond, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()
	ready := false
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		response, err := client.Get("http://" + address + "/api/health")
		if err == nil {
			body, readErr := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if readErr == nil && response.StatusCode == 200 && bytes.Contains(body, []byte(`"status":"ok"`)) {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("binary did not become healthy")
	}
	stop()
	paths, err := ResolvePaths(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{paths.DataDir, paths.SkillsDir, paths.LogDir} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("missing startup directory %q: %v", dir, err)
		}
	}
	clearConfigEnv(t)
	if _, err := Load(paths.ConfigFile); err != nil {
		t.Fatalf("startup did not write valid defaults: %v", err)
	}
	// Phase 3 startup must create the database beneath the resolved data home.
	if info, err := os.Stat(paths.DBPath); err != nil || info.Size() == 0 {
		t.Fatalf("startup did not create a database: %v", err)
	}
	after := snapshotOutsideHome(t, root, home)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("startup wrote outside TETHER_HOME:\nbefore=%v\nafter=%v", before, after)
	}
}

func snapshotOutsideHome(t *testing.T, root, home string) map[string]string {
	t.Helper()
	snapshot := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == home {
			return filepath.SkipDir
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			snapshot[relative] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snapshot[relative] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
