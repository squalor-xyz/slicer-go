//go:build !windows && !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package store

import "os"

// flockSupported reports that this platform's syscall package has no
// flock; the project lock is a no-op, as on Windows.
const flockSupported = false

func flockTry(*os.File) error     { return nil }
func flockRelease(*os.File) error { return nil }
