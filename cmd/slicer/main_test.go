package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// buildStamped builds this package's binary the way the release workflow does
// (static, -trimpath, version stamped through -ldflags -X) and returns its path.
func buildStamped(t *testing.T, version string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "slicer")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-trimpath",
		"-ldflags", "-s -w -X github.com/squalor-xyz/slicer-go/internal/cli.Version="+version,
		"-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// TestVersion_LdflagsStamp_Printed builds the binary the way the release
// workflow does, with the version stamped through -ldflags -X, and checks that
// --version prints the stamped value.
func TestVersion_LdflagsStamp_Printed(t *testing.T) {
	bin := buildStamped(t, "9.8.7")
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := "slicer 9.8.7\n"; string(out) != want {
		t.Fatalf("version output = %q; want %q", out, want)
	}
}
