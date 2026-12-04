package store

import "os"

// flockSupported reports that Windows has no flock: as in Python, where
// fcntl is missing there, the project lock is a no-op.
const flockSupported = false

func flockTry(*os.File) error     { return nil }
func flockRelease(*os.File) error { return nil }
