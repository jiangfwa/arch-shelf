package ops

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
	"github.com/jiangfwa/arch-shelf/app/internal/pathutil"
	"github.com/jiangfwa/arch-shelf/app/internal/storage"
	"github.com/jiangfwa/arch-shelf/app/internal/token"
)

// RunReconcile compares each page on the volume with the latest backup record
// (object or delete marker) and repairs the difference; see docs/deploy.md.
// continues past individual failures, collects I/O errors, exits non-zero
// on any real failure, and updates the last-success metric only when everything
// succeeded.
func RunReconcile(cfg *config.Config, back backup.Backend) error {
	return runReconcileWithMutex(context.Background(), cfg, back, nil)
}

// RunReconcileWithMutex is like RunReconcile but uses the in-process page mutex.
// Called by the writer's /internal/reconcile route so writes serialize with API.
// reconcileRun makes sure only one reconcile runs at a time in this process
// (the daily scheduler and /internal/reconcile share it). A second caller
// waits for the first to finish, then runs.
var reconcileRun sync.Mutex

// pageTimeout bounds the work on one page (HEAD, PUT or GET, NAS writes).
const pageTimeout = 60 * time.Second

func RunReconcileWithMutex(cfg *config.Config, back backup.Backend, pm PageMutexer) error {
	return RunReconcileCtx(context.Background(), cfg, back, pm)
}

// RunReconcileCtx is RunReconcileWithMutex with a context. When ctx ends the
// run stops before the next page (the page in progress finishes) and reports
// ctx.Err() as a failure, so the writer can shut down without waiting for a
// full pass.
func RunReconcileCtx(ctx context.Context, cfg *config.Config, back backup.Backend, pm PageMutexer) error {
	reconcileRun.Lock()
	defer reconcileRun.Unlock()
	return runReconcileWithMutex(ctx, cfg, back, pm)
}

func runReconcileWithMutex(ctx context.Context, cfg *config.Config, back backup.Backend, pm PageMutexer) error {
	var errs []error

	// ListObjectVersions now discards non-latest during paging (in backup/oss.go).
	// Keep only the latest record per key.
	versions, err := back.ListObjectVersions(ctx, cfg.OSSPrefix)
	if err != nil {
		return fmt.Errorf("list versions: %w", err)
	}

	// Build map: relKey → latest VersionEntry (only IsLatest, discard rest).
	latestByKey := map[string]backup.VersionEntry{}
	for _, v := range versions {
		if !v.IsLatest {
			continue
		}
		relKey, _, _, ok := pathutil.SkipBadKey(v.Key, cfg.OSSPrefix)
		if !ok {
			continue
		}
		latestByKey[relKey] = v
	}

	// scan once for the initial enumeration.
	local, _, err := localPageMap(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("scan local pages: %w", err)
	}

	pagesDir := filepath.Join(cfg.DataDir, "pages")

	// All keys to process = union of local and OSS.
	allKeys := map[string]bool{}
	for k := range local {
		allKeys[k] = true
	}
	for k := range latestByKey {
		allKeys[k] = true
	}

	stopped := false
	for relKey := range allKeys {
		if err := ctx.Err(); err != nil {
			errs = append(errs, fmt.Errorf("reconcile stopped: %w", err))
			stopped = true
			break
		}
		onNAS := local[relKey]
		latest, onOSS := latestByKey[relKey]
		nasPath := filepath.Join(pagesDir, relKey)

		parts := strings.SplitN(relKey, "/", 2)
		if len(parts) != 2 {
			continue
		}
		user, file := parts[0], parts[1]

		if err := reconcileOne(ctx, back, cfg, pm, pagesDir, relKey, user, file, nasPath, onNAS, onOSS, latest); err != nil {
			errs = append(errs, err)
		}
	}

	// A signal during the last page (or with no pages at all) is still a stop:
	// skip cleanup and report failure.
	if !stopped {
		if err := ctx.Err(); err != nil {
			errs = append(errs, fmt.Errorf("reconcile stopped: %w", err))
			stopped = true
		}
	}

	if stopped {
		// Shutting down: skip the cleanup pass, report the run as failed.
		combined := errors.Join(errs...)
		slog.Warn("reconcile: stopped early", "err", combined)
		return combined
	}

	// clean expired tokens; separate not-exist from I/O errors.
	tokensCleaned, cleanErr := token.CleanExpired(cfg.DataDir)
	if cleanErr != nil {
		slog.Error("reconcile: clean tokens", "err", cleanErr)
		errs = append(errs, cleanErr)
	} else {
		slog.Info("reconcile: cleaned expired tokens", "count", tokensCleaned)
	}

	tmpCleaned, tmpErr := cleanOldTmpFiles(cfg.DataDir)
	if tmpErr != nil {
		slog.Error("reconcile: clean tmp files", "err", tmpErr)
		errs = append(errs, tmpErr)
	} else {
		slog.Info("reconcile: cleaned stale tmp files", "count", tmpCleaned)
	}

	combined := errors.Join(errs...)
	if combined == nil {
		// only mark success when everything succeeded.
		api.ReconcileLastSuccess.SetToCurrentTime()
		slog.Info("reconcile: done")
	} else {
		slog.Error("reconcile: completed with errors", "err", combined)
	}
	return combined
}

// reconcileOne handles one page under its page mutex. It returns nil for a
// clean result or a skip, and an error for a real failure.
func reconcileOne(
	ctx context.Context, back backup.Backend, cfg *config.Config, pm PageMutexer,
	pagesDir, relKey, user, file, nasPath string,
	onNAS, onOSS bool, latest backup.VersionEntry,
) error {
	if pm != nil {
		unlock := pm.Lock(user + "/" + file)
		defer unlock()
	}
	// One bounded context covers everything for this page: the fresh OSS read
	// and the repair. A shutdown signal does not cut it in half; the caller
	// checks ctx again before the next page and before cleanup.
	pageCtx, pageCancel := context.WithTimeout(context.WithoutCancel(ctx), pageTimeout)
	defer pageCancel()

	// check the user directory and the file. A symlinked or wrong-type
	// entry is left alone and the key is skipped, so a link from one user's
	// folder to another's can never delete or back up the target.
	if _, err := pathutil.ResolvePagePath(pagesDir, user, file); err != nil {
		if errors.Is(err, pathutil.ErrNotSafe) {
			slog.Warn("reconcile: unsafe path, skipping", "key", relKey, "err", err)
			return nil
		}
		return fmt.Errorf("%s: %w", relKey, err)
	}
	// Inside the page mutex, re-read this one key on NAS and in OSS and decide
	// only from that fresh state. With a single writer holding the mutex,
	// nothing else can change the key until we release it.
	onNAS, err := regularFileExists(nasPath)
	if err != nil {
		return fmt.Errorf("%s: %w", relKey, err)
	}
	cur, err := currentOSSLatest(pageCtx, back, cfg.OSSPrefix+relKey, cfg.OSSPrefix)
	if err != nil {
		slog.Error("reconcile: re-read failed", "key", relKey, "err", err)
		return fmt.Errorf("%s: %w", relKey, err)
	}
	onOSS = cur != nil
	if cur != nil {
		latest = *cur
	}
	if err := reconcileKey(pageCtx, back, cfg, relKey, user, file, nasPath, onNAS, onOSS, latest); err != nil && !errors.Is(err, errSkip) {
		return err
	}
	return nil
}

// regularFileExists reports whether path is a regular file. A missing file is
// (false, nil); a symlink or other non-regular entry is (false, nil) and is
// left alone; any other error is returned.
func regularFileExists(path string) (bool, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return fi.Mode().IsRegular(), nil
}

// errSkip signals a "skip this key" condition that is not an I/O failure.
var errSkip = errors.New("skip")

func reconcileKey(
	ctx context.Context, back backup.Backend, cfg *config.Config,
	relKey, user, file, nasPath string,
	onNAS, onOSS bool,
	latest backup.VersionEntry,
) error {
	if onNAS && !onOSS {
		// Row 2: NAS has file, OSS has nothing → upload.
		slog.Info("reconcile: NAS only, uploading to OSS", "key", relKey)
		if err := reconcileUploadToOSS(ctx, back, cfg.OSSPrefix+relKey, nasPath); err != nil {
			slog.Error("reconcile: upload failed", "key", relKey, "err", err)
			return err
		}
		return nil
	}

	if onNAS && onOSS && !latest.IsDeleteMark {
		// Row 1 or 2: compare SHA-256.
		// Read sha256 of the current object. The writer holds the page mutex and
		// is the only process that writes OSS, so the current object is the
		// latest version listed just above.
		ossHash, err := headObjectSHA256(ctx, back, cfg.OSSPrefix+relKey)
		if err != nil {
			if backup.IsStrictlyNotFound(err) {
				// State changed between scan and HEAD; skip.
				slog.Info("reconcile: OSS object gone during HEAD, skipping", "key", relKey)
				return errSkip
			}
			slog.Error("reconcile: HEAD failed", "key", relKey, "err", err)
			return err
		}
		if ossHash == "" {
			// No sha256 metadata → re-upload.
			slog.Info("reconcile: OSS missing sha256, uploading", "key", relKey)
			if err := reconcileUploadToOSS(ctx, back, cfg.OSSPrefix+relKey, nasPath); err != nil {
				slog.Error("reconcile: upload failed", "key", relKey, "err", err)
				return err
			}
			return nil
		}
		nasHash, err := fileSHA256(nasPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return errSkip // NAS file removed concurrently
			}
			slog.Error("reconcile: sha256 nas failed", "path", nasPath, "err", err)
			return err
		}
		if nasHash == ossHash {
			// Row 1: consistent, nothing to do.
			return nil
		}
		// Row 2: different → re-upload NAS version.
		slog.Info("reconcile: sha256 mismatch, uploading NAS version", "key", relKey)
		if err := reconcileUploadToOSS(ctx, back, cfg.OSSPrefix+relKey, nasPath); err != nil {
			slog.Error("reconcile: upload failed", "key", relKey, "err", err)
			return err
		}
		return nil
	}

	if onNAS && onOSS && latest.IsDeleteMark {
		// check the NAS file for symlinks before deciding.
		fi, err := os.Lstat(nasPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return errSkip
			}
			// I/O error is not a skip; it is a failure.
			slog.Error("reconcile: lstat NAS file failed", "key", relKey, "err", err)
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			slog.Warn("reconcile: NAS file is not regular, skipping", "key", relKey)
			return errSkip
		}
		if latest.LastModified.After(fi.ModTime()) {
			// Row 3: delete marker newer → real delete, clean NAS.
			// Re-verify OSS state before removing.
			slog.Info("reconcile: delete marker newer than NAS, deleting from NAS", "key", relKey)
			if err := os.Remove(nasPath); err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return errSkip // already gone
				}
				slog.Error("reconcile: remove nas failed", "path", nasPath, "err", err)
				return err
			}
		} else {
			// Row 4: NAS newer → re-upload after delete.
			slog.Info("reconcile: NAS newer than delete marker, uploading to OSS", "key", relKey)
			if err := reconcileUploadToOSS(ctx, back, cfg.OSSPrefix+relKey, nasPath); err != nil {
				slog.Error("reconcile: upload failed", "key", relKey, "err", err)
				return err
			}
		}
		return nil
	}

	if !onNAS && onOSS && !latest.IsDeleteMark {
		// Row 5: OSS has file but NAS missing → restore.
		slog.Warn("reconcile: NAS missing file that exists in OSS, restoring", "key", relKey)
		destPath := filepath.Join(cfg.DataDir, "pages", relKey)
		if err := downloadNoReplace(ctx, back, cfg.OSSPrefix+relKey, destPath); err != nil {
			if errors.Is(err, storage.ErrDestExists) {
				slog.Info("reconcile: dest appeared during restore, skipping", "key", relKey)
				return errSkip
			}
			slog.Error("reconcile: restore failed", "key", relKey, "err", err)
			return err
		}
		api.ReconcileRestoredTotal.Inc()
		return nil
	}
	// Row 6: !onNAS && onOSS && isDeleteMark → already deleted, nothing to do.
	return nil
}

// reconcileUploadToOSS reads nasPath, computes sha256, and PUTs to OSS.
func reconcileUploadToOSS(ctx context.Context, back backup.Backend, ossKey, nasPath string) error {
	// reject symlinks.
	fi, err := os.Lstat(nasPath)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return fmt.Errorf("NAS path %q is not a regular file", nasPath)
	}

	f, err := os.Open(nasPath)
	if err != nil {
		return err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	sha256hex := hex.EncodeToString(h.Sum(nil))

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	sz := fi.Size()
	return back.PutObject(ctx, ossKey, f, sz, sha256hex)
}

// headObjectSHA256 retrieves sha256 metadata for the latest version of a key.
// Returns "" if the metadata is absent. Returns an error (possibly
// IsStrictlyNotFound) if the key does not exist in OSS.
func headObjectSHA256(ctx context.Context, back backup.Backend, key string) (string, error) {
	rc, obj, err := back.GetObject(ctx, key)
	if err != nil {
		return "", err
	}
	rc.Close()
	if obj == nil {
		return "", nil
	}
	return obj.SHA256, nil
}

// currentOSSLatest fetches the latest version entry for a single key.
// Returns nil if the key has no versions.
func currentOSSLatest(ctx context.Context, back backup.Backend, ossKey, prefix string) (*backup.VersionEntry, error) {
	vers, err := back.ListObjectVersions(ctx, ossKey)
	if err != nil {
		return nil, err
	}
	for _, v := range vers {
		v := v
		if v.IsLatest && v.Key == ossKey {
			return &v, nil
		}
	}
	return nil, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func cleanOldTmpFiles(dataDir string) (int, error) {
	count := 0
	var errs []error
	err := filepath.Walk(dataDir, func(path string, fi os.FileInfo, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // removed while walking
			}
			errs = append(errs, fmt.Errorf("walk %s: %w", path, err))
			return nil
		}
		if fi.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if strings.HasPrefix(base, ".") && strings.HasSuffix(base, ".tmp") {
			// Restore and reconcile set a temp file's mtime to the OSS time just
			// before linking it into place, so an old mtime does not always mean
			// a stale temp. That is safe here: restore runs only as the writer's
			// initContainer (before the writer serves), and reconcile runs one at
			// a time and has finished all of its own downloads before this
			// cleanup. Upload temps get the current time as mtime.
			if time.Since(fi.ModTime()) > time.Hour {
				if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
					errs = append(errs, removeErr)
				} else {
					count++
				}
			}
		}
		return nil
	})
	if err != nil {
		errs = append(errs, err)
	}
	return count, errors.Join(errs...)
}
