package nas

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// SyncDir opens dir and calls Sync() on it for durability on NFS.
// EINVAL and ENOTSUP are ignored (some macOS volumes, tmpfs mounts).
// All other errors (including failed Open) are returned.
// shared dir-sync helper used by upload, restore and reconcile.
func SyncDir(dir string) error {
	df, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("syncdir open %s: %w", dir, err)
	}
	defer df.Close()
	if err := df.Sync(); err != nil && !isDirSyncUnsupported(err) {
		return fmt.Errorf("syncdir sync %s: %w", dir, err)
	}
	return nil
}

func isDirSyncUnsupported(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.EINVAL || errno == syscall.ENOTSUP
	}
	return false
}
