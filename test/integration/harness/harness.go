//go:build integration

// Package harness drives the real timmy binary in integration tests.
//
// The binary is built once per test process with coverage instrumentation
// (go build -cover -coverpkg=./...). Coverage data goes to $TIMMY_GOCOVERDIR
// when set (make cover merges it with unit coverage), otherwise to a
// throwaway directory.
package harness

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// RunTimeout bounds a single binary invocation.
const RunTimeout = 2 * time.Minute

var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
	tmpRoot   string
)

// ModuleRoot returns the repository root.
func ModuleRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

// Binary returns the path to a coverage-instrumented timmy binary.
func Binary(t testing.TB) string {
	t.Helper()
	buildOnce.Do(func() {
		tmpRoot, buildErr = os.MkdirTemp("", "timmy-integration-")
		if buildErr != nil {
			return
		}
		binPath = filepath.Join(tmpRoot, "timmy")
		cmd := exec.Command("go", "build", "-cover", "-covermode=atomic", "-coverpkg=./...", "-o", binPath, "./cmd/timmy")
		cmd.Dir = ModuleRoot()
		out, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = errors.New("building timmy: " + err.Error() + "\n" + string(out))
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binPath
}

// Cleanup removes the built binary; call it from TestMain after m.Run.
func Cleanup() {
	if tmpRoot != "" {
		_ = os.RemoveAll(tmpRoot)
	}
}

// Result is one binary invocation's outcome.
type Result struct {
	Code           int
	Stdout, Stderr string
}

// Run executes timmy in dir with a minimal environment plus extraEnv
// ("KEY=value"). HOME is set to dir so nothing leaks from the developer's
// machine (kubeconfig, AWS profiles).
func Run(t testing.TB, dir string, extraEnv []string, args ...string) Result {
	t.Helper()
	bin := Binary(t)
	ctx, cancel := context.WithTimeout(context.Background(), RunTimeout)
	defer cancel()

	coverDir := os.Getenv("TIMMY_GOCOVERDIR")
	if coverDir == "" {
		coverDir = t.TempDir()
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"USER=integration",
		"GOCOVERDIR=" + coverDir,
	}, extraEnv...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	case err != nil:
		t.Fatalf("running timmy %v: %v", args, err)
	}
	return Result{Code: code, Stdout: out.String(), Stderr: errb.String()}
}

// WantCode fails the test unless r exited with code.
func WantCode(t testing.TB, r Result, code int) {
	t.Helper()
	if r.Code != code {
		t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", r.Code, code, r.Stdout, r.Stderr)
	}
}

// RequireDocker skips the test when Docker is unavailable, unless
// TIMMY_REQUIRE_DOCKER=1 (as in CI), in which case it fails.
func RequireDocker(t testing.TB) {
	t.Helper()
	if err := exec.Command("docker", "info").Run(); err != nil {
		if os.Getenv("TIMMY_REQUIRE_DOCKER") == "1" {
			t.Fatalf("docker is required (TIMMY_REQUIRE_DOCKER=1) but unavailable: %v", err)
		}
		t.Skipf("docker unavailable, skipping: %v", err)
	}
}
