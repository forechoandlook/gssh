package config

import (
	"os"

	"golang.org/x/sys/unix"
)

// lockFile takes an exclusive advisory lock on path (created if needed),
// blocking until it's available. The returned unlock func releases the lock
// and closes the underlying file descriptor; callers must call it exactly
// once. This project only ships darwin/linux binaries (see
// .github/workflows/release.yml), so a plain unix.Flock is sufficient —
// no Windows build tag is needed.
func lockFile(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		unix.Flock(int(f.Fd()), unix.LOCK_UN)
		f.Close()
	}, nil
}
