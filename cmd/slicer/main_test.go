package main

import (
	"io"
	"os"
	"testing"
)

func TestMain_Version_PrintsVersion(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	originalStdout, originalArgs := os.Stdout, os.Args
	defer func() {
		os.Stdout, os.Args = originalStdout, originalArgs
	}()
	os.Stdout = writer
	os.Args = []string{"slicer", "--version"}

	main()

	os.Stdout = originalStdout
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != "slicer 0.0.0-dev\n" {
		t.Fatalf("version output = %q; want %q", output, "slicer 0.0.0-dev\n")
	}
}
