package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeRelease writes a release directory the way the release workflow lays one
// out: slicer_OS_ARCH.tar.gz holding the binary, and SHA256SUMS naming it. A
// non-empty badSum is written as the archive's checksum instead of the real one.
func fakeRelease(t *testing.T, version, badSum string) (baseURL, archiveName string) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("install.sh serves Linux and macOS")
	}
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skipf("install.sh serves amd64 and arm64, not %s", runtime.GOARCH)
	}
	for _, tool := range []string{"sh", "curl", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	binary, err := os.ReadFile(buildStamped(t, version))
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "slicer", Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	archiveName = "slicer_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	sum := sha256.Sum256(archive.Bytes())
	digest := hex.EncodeToString(sum[:])
	if badSum != "" {
		digest = badSum
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, archiveName), archive.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(digest+"  "+archiveName+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return "file://" + dir, archiveName
}

func runInstall(t *testing.T, baseURL, installDir string, args ...string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join("..", "..", "install.sh")}, args...)...)
	cmd.Env = append(os.Environ(), "SLICER_BASE_URL="+baseURL, "SLICER_INSTALL_DIR="+installDir)
	return cmd.CombinedOutput()
}

func TestInstall_FakeRelease_InstallsWorkingBinary(t *testing.T) {
	baseURL, _ := fakeRelease(t, "4.5.6", "")
	installDir := filepath.Join(t.TempDir(), "bin")

	out, err := runInstall(t, baseURL, installDir)
	if err != nil {
		t.Fatalf("install.sh: %v\n%s", err, out)
	}
	got, err := exec.Command(filepath.Join(installDir, "slicer"), "--version").Output()
	if err != nil {
		t.Fatalf("installed binary: %v\n%s", err, out)
	}
	if want := "slicer 4.5.6\n"; string(got) != want {
		t.Fatalf("installed version = %q; want %q", got, want)
	}
}

func TestInstall_ChecksumMismatch_InstallsNothing(t *testing.T) {
	baseURL, archiveName := fakeRelease(t, "4.5.6", strings.Repeat("0", 64))
	installDir := filepath.Join(t.TempDir(), "bin")

	out, err := runInstall(t, baseURL, installDir)
	if err == nil {
		t.Fatalf("install.sh succeeded on a bad checksum:\n%s", out)
	}
	if !strings.Contains(string(out), "checksum mismatch for "+archiveName) {
		t.Fatalf("output lacks the mismatch message:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(installDir, "slicer")); !os.IsNotExist(err) {
		t.Fatalf("slicer was installed despite the mismatch (stat error %v)", err)
	}
}
