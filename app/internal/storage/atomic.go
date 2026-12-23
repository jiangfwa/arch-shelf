package storage

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"syscall"
)

// AtomicWrite writes data to path using a tmp file + fsync + rename + parent
// dir fsync pattern. The temp file is created with O_EXCL.
func AtomicWrite(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}
	base := filepath.Base(path)
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.%016x.tmp", base, rand.Uint64()))

	// O_EXCL prevents clobbering an existing file (paranoia; names are random).
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("open tmp: %w", err)
	}
	renamed := false
	defer func() {
		if !renamed {
			f.Close()
			os.Remove(tmpPath)
		}
	}()

	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write tmp: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("fsync tmp: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close tmp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	renamed = true

	// fsync parent dir for durability on NFS. Open and sync errors are
	// reported; only EINVAL/ENOTSUP (platforms that cannot sync dirs) are
	// ignored.
	df, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("open dir %s: %w", dir, err)
	}
	defer df.Close()
	if syncErr := df.Sync(); syncErr != nil && !isDirSyncUnsupported(syncErr) {
		return fmt.Errorf("fsync dir %s: %w", dir, syncErr)
	}
	return nil
}

// AtomicLink links tmpPath → destPath atomically with no-replace semantics.
// If destPath already exists the link fails and tmpPath is removed.
// This prevents restore/reconcile from overwriting a file a concurrent upload
// just wrote.
func AtomicLink(tmpPath, destPath string) error {
	err := os.Link(tmpPath, destPath)
	os.Remove(tmpPath)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return ErrDestExists
		}
		return err
	}
	return nil
}

// ErrDestExists is returned by AtomicLink when the destination already exists.
var ErrDestExists = errors.New("destination already exists")

// isDirSyncUnsupported returns true for errors that mean the OS simply does
// not support syncing a directory fd (EINVAL or ENOTSUP).
func isDirSyncUnsupported(err error) bool {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == syscall.EINVAL || errno == syscall.ENOTSUP
	}
	return false
}
