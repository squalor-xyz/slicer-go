//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd

package snapshot

import "os"

// fileNumber is 0 here: os.Stat gives no file number, so a fingerprint rests
// on the path, time and size.
func fileNumber(os.FileInfo) uint64 { return 0 }
