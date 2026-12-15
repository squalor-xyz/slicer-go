package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/squalor-xyz/slicer-go/internal/cli"
)

// BenchmarkCommands runs the read commands in process against a copy of the
// project named by SLICER_BENCH_ROOT, so that project is never written. Exit 2
// is accepted: it is the documented "nothing eligible" status of next and
// plan-parallel. The benchmark skips when SLICER_BENCH_ROOT is unset.
func BenchmarkCommands(b *testing.B) {
	source := os.Getenv("SLICER_BENCH_ROOT")
	if source == "" {
		b.Skip("set SLICER_BENCH_ROOT to a project directory that holds .slicer/ to run this benchmark")
	}
	dir := b.TempDir()
	if err := os.CopyFS(filepath.Join(dir, ".slicer"), os.DirFS(filepath.Join(source, ".slicer"))); err != nil {
		b.Fatal(err)
	}
	commands := [][]string{
		{"check"},
		{"plan-parallel", "--json"},
		{"list", "--json", "--lean"},
		{"status", "--json", "--lean"},
		{"next", "--ready", "--json", "--lean"},
		{"relay-roles", "show"},
	}
	for _, args := range commands {
		b.Run(strings.Join(args, " "), func(b *testing.B) {
			for range b.N {
				code := cli.Run(slices.Concat(args, []string{"--root", dir}), io.Discard, io.Discard)
				if code != 0 && code != 2 {
					b.Fatalf("slicer %s: exit %d", strings.Join(args, " "), code)
				}
			}
		})
	}
}
