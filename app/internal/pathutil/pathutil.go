// Package pathutil provides shared path helpers used by restore, reconcile,
// and the HTTP server.
package pathutil

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
)

// ParseOSSKey splits an OSS key of the form "<prefix><user>/<file>" into
// (relKey, user, file).
// It validates that:
//   - the key starts with prefix
//   - there are exactly two path segments after the prefix
//   - the user passes api.ValidateUser
//   - the file passes api.ValidateFile
//
// Any key that fails these checks is logged and returns an error.
func ParseOSSKey(key, prefix string) (relKey, user, file string, err error) {
	if !strings.HasPrefix(key, prefix) {
		return "", "", "", fmt.Errorf("key %q missing prefix %q", key, prefix)
	}
	rel := strings.TrimPrefix(key, prefix)
	parts := strings.SplitN(rel, "/", 3)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", "", fmt.Errorf("key %q has unexpected structure after prefix", key)
	}
	u, f := parts[0], parts[1]
	if err := api.ValidateUser(u); err != nil {
		return "", "", "", fmt.Errorf("key %q: invalid user %q: %w", key, u, err)
	}
	if err := api.ValidateFile(f); err != nil {
		return "", "", "", fmt.Errorf("key %q: invalid file %q: %w", key, f, err)
	}
	return rel, u, f, nil
}

// CheckRegularFile returns an error if path is not a regular file (e.g. it is
// a symlink, directory, or device). It uses Lstat so symlinks are not followed.
func CheckRegularFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path %q is a symlink", path)
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("path %q is not a regular file (mode %s)", path, fi.Mode())
	}
	return nil
}

// CheckRegularDir returns an error if path is not a regular directory
// (e.g. it is a symlink to a directory).
// It returns ErrNotSafe (wrapped) for a symlink or non-directory, and the raw
// error for anything else, so callers can tell "skip this entry" from an I/O
// failure.
func CheckRegularDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path %q is a symlink: %w", path, ErrNotSafe)
	}
	if !fi.Mode().IsDir() {
		return fmt.Errorf("path %q is not a directory (mode %s): %w", path, fi.Mode(), ErrNotSafe)
	}
	return nil
}

// ErrNotSafe marks a path that exists but must not be used: a symlink, or the
// wrong file type. It is not an I/O failure.
var ErrNotSafe = errors.New("unsafe path")

// SkipBadKey logs and returns false if key fails ParseOSSKey.
// Use in range loops that should skip invalid keys silently.
func SkipBadKey(key, prefix string) (relKey, user, file string, ok bool) {
	r, u, f, err := ParseOSSKey(key, prefix)
	if err != nil {
		slog.Warn("skipping OSS key with unexpected structure", "key", key, "err", err)
		return "", "", "", false
	}
	return r, u, f, true
}

// ResolvePagePath checks that pagesDir/<user>/<file> can be safely accessed:
//   - the user sub-directory (if it exists) must be a real directory, not a symlink
//   - the file path (if it exists) must be a regular file, not a symlink
//
// used by view, PUT, DELETE, restore, and reconcile writes.
// Returns (nasPath, nil) on success, or an error if a symlink or unexpected type
// is found. ErrNotExist from either Lstat is not an error — the caller decides
// whether the absence matters.
func ResolvePagePath(pagesDir, user, file string) (nasPath string, err error) {
	userDir := filepath.Join(pagesDir, user)
	fi, lerr := os.Lstat(userDir)
	if lerr != nil && !os.IsNotExist(lerr) {
		return "", fmt.Errorf("lstat user dir %q: %w", userDir, lerr)
	}
	if lerr == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("user dir %q is a symlink: %w", userDir, ErrNotSafe)
		}
		if !fi.Mode().IsDir() {
			return "", fmt.Errorf("user dir %q is not a directory: %w", userDir, ErrNotSafe)
		}
	}

	nasPath = filepath.Join(userDir, file)
	fi2, lerr2 := os.Lstat(nasPath)
	if lerr2 != nil && !os.IsNotExist(lerr2) {
		return "", fmt.Errorf("lstat page %q: %w", nasPath, lerr2)
	}
	if lerr2 == nil {
		if fi2.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("page %q is a symlink: %w", nasPath, ErrNotSafe)
		}
		if !fi2.Mode().IsRegular() {
			return "", fmt.Errorf("page %q is not a regular file: %w", nasPath, ErrNotSafe)
		}
	}
	return nasPath, nil
}
