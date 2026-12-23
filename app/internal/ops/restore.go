package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jiangfwa/arch-shelf/app/internal/api"
	"github.com/jiangfwa/arch-shelf/app/internal/backup"
	"github.com/jiangfwa/arch-shelf/app/internal/config"
	"github.com/jiangfwa/arch-shelf/app/internal/nas"
	"github.com/jiangfwa/arch-shelf/app/internal/pathutil"
	"github.com/jiangfwa/arch-shelf/app/internal/storage"
)

// PageMutexer is satisfied by *server.pageMutex; kept as interface so ops
// does not import server (which would cycle). Pass nil when restore runs as an
// initContainer (no server running).
type PageMutexer interface {
	Lock(key string) func()
}

// RunRestore downloads from OSS any object that is not already on NAS.
// creates and verifies pages/ and system/tokens/ before anything else.
// only remote OSS errors (list, GET body read) degrade when pages/ already
// has content. NAS write errors always exit 1.
// scan once to enumerate; inside the mutex only check the target path.
func RunRestore(cfg *config.Config, back backup.Backend) error {
	return runRestoreWithMutex(cfg, back, nil)
}

// RunRestoreWithMutex is like RunRestore but uses the in-process page mutex
// for the writer role (single writer; no cross-pod concern).
func RunRestoreWithMutex(cfg *config.Config, back backup.Backend, pm PageMutexer) error {
	return runRestoreWithMutex(cfg, back, pm)
}

func runRestoreWithMutex(cfg *config.Config, back backup.Backend, pm PageMutexer) error {
	ctx := context.Background()
	pagesDir := filepath.Join(cfg.DataDir, "pages")
	tokensDir := filepath.Join(cfg.DataDir, "system", "tokens")

	// ensure dirs exist and are writable.
	for _, d := range []string{pagesDir, tokensDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			return fmt.Errorf("create dir %s: %w", d, err)
		}
		probe := filepath.Join(d, ".restore-probe")
		if f, err := os.Create(probe); err != nil {
			return fmt.Errorf("dir %s not writable: %w", d, err)
		} else {
			f.Close()
			os.Remove(probe)
		}
	}

	// Count existing local pages (NAS error → exit 1).
	// whitelist applied inside localPageMap.
	local, pagesEmpty, err := localPageMap(cfg.DataDir)
	if err != nil {
		return err
	}

	// List current objects from OSS (remote error → degrade if non-empty).
	objects, listErr := back.ListObjects(ctx, cfg.OSSPrefix)
	if listErr != nil {
		if pagesEmpty {
			slog.Error("OSS unavailable and pages/ is empty; cannot restore", "err", listErr)
			return listErr
		}
		slog.Warn("OSS unavailable; skipping restore (pages/ already has content)", "err", listErr)
		return nil
	}

	downloaded := 0
	for _, obj := range objects {
		relKey, user, file, ok := pathutil.SkipBadKey(obj.Key, cfg.OSSPrefix)
		if !ok {
			continue
		}
		if strings.HasPrefix(filepath.Base(relKey), ".") {
			continue
		}
		if local[relKey] {
			continue // already on NAS (from initial scan)
		}

		destPath := filepath.Join(pagesDir, relKey)

		// Acquire per-page mutex if one is provided (in-process single writer).
		// only check the specific target path inside the lock, not rescan.
		var unlock func()
		if pm != nil {
			unlock = pm.Lock(user + "/" + file)
		}

		// check user dir and file for symlinks inside the lock.
		_, h4Err := pathutil.ResolvePagePath(pagesDir, user, file)
		if h4Err != nil {
			if unlock != nil {
				unlock()
			}
			if errors.Is(h4Err, pathutil.ErrNotSafe) {
				slog.Warn("restore: unsafe path, skipping", "key", obj.Key, "err", h4Err)
				continue
			}
			return fmt.Errorf("restore: check %q: %w", obj.Key, h4Err)
		}

		// only check the one target path, not rescan all pages.
		if _, err := os.Lstat(destPath); err == nil {
			// File appeared on NAS since the initial scan; skip.
			if unlock != nil {
				unlock()
			}
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			if unlock != nil {
				unlock()
			}
			return fmt.Errorf("restore: lstat %s: %w", destPath, err)
		}

		err := downloadNoReplace(ctx, back, obj.Key, destPath)
		if unlock != nil {
			unlock()
		}

		if err != nil {
			if errors.Is(err, storage.ErrDestExists) {
				slog.Info("restore: destination appeared, skipping", "key", obj.Key)
				continue
			}
			// only remote GET/body errors degrade; local NAS write errors exit 1.
			if isRemoteOSSErr(err) && !pagesEmpty {
				slog.Warn("restore: remote download failed, skipping (pages not empty)", "key", obj.Key, "err", err)
				continue
			}
			return fmt.Errorf("restore: get %q: %w", obj.Key, err)
		}

		downloaded++
		slog.Info("restore: downloaded", "key", obj.Key)
	}

	slog.Info("restore complete", "downloaded", downloaded, "total_local", len(local)+downloaded)
	return nil
}

// isRemoteOSSErr reports whether err came from OSS (the GET call or reading
// the response body). Everything else, including every NAS error, is local.
func isRemoteOSSErr(err error) bool {
	var re *remoteOSSError
	return errors.As(err, &re)
}

// downloadNoReplace downloads ossKey to destPath using no-replace semantics.
// uses os.CreateTemp for a unique temp; Chtimes failure removes the temp and
// returns an error — do not publish a file with wrong mtime.
// mtime is set from the LastModified returned by the actual GET call.
func downloadNoReplace(ctx context.Context, back backup.Backend, ossKey, destPath string) error {
	dir := filepath.Dir(destPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}

	rc, ossObj, err := back.GetObject(ctx, ossKey)
	if err != nil {
		if backup.IsStrictlyNotFound(err) {
			// NoSuchKey only: deleted concurrently, skip gracefully.
			slog.Info("restore: object deleted concurrently (NoSuchKey), skipping", "key", ossKey)
			return nil
		}
		// Other remote errors bubble up so caller can decide to degrade.
		return &remoteOSSError{cause: fmt.Errorf("get object: %w", err)}
	}
	defer rc.Close()

	// unique temp name via CreateTemp.
	base := filepath.Base(destPath)
	f, err := os.CreateTemp(dir, "."+base+".*.tmp")
	if err != nil {
		return fmt.Errorf("create restore tmp: %w", err)
	}
	tmpPath := f.Name()
	cleanTmp := true
	defer func() {
		if cleanTmp {
			f.Close()
			os.Remove(tmpPath)
		}
	}()

	// Copy by hand so a failed read (OSS) and a failed write (NAS) are told
	// apart: only the first may be treated as remote.
	if err := copyRemoteToLocal(f, rc); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("fsync tmp: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close tmp: %w", err)
	}
	cleanTmp = false

	// set mtime from the LastModified returned by the actual GET.
	// If Chtimes fails, remove the temp and return an error — do not publish.
	if ossObj != nil && !ossObj.LastModified.IsZero() {
		if err := os.Chtimes(tmpPath, ossObj.LastModified, ossObj.LastModified); err != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("chtimes tmp: %w", err)
		}
	}

	if err := storage.AtomicLink(tmpPath, destPath); err != nil {
		os.Remove(tmpPath)
		if errors.Is(err, storage.ErrDestExists) {
			return storage.ErrDestExists
		}
		return err
	}

	// fsync parent dir after the link; propagate error.
	if err := nas.SyncDir(dir); err != nil {
		return fmt.Errorf("syncdir: %w", err)
	}
	return nil
}

// copyRemoteToLocal copies the OSS body to the temp file. Read errors are
// wrapped as remote; write errors are returned as they are (local).
func copyRemoteToLocal(dst io.Writer, src io.Reader) error {
	buf := make([]byte, 32*1024)
	for {
		n, rerr := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return fmt.Errorf("write tmp: %w", werr)
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return &remoteOSSError{cause: fmt.Errorf("read body: %w", rerr)}
		}
	}
}

// remoteOSSError wraps errors that come from remote OSS calls (GET/read),
// allowing callers to distinguish them from local NAS I/O errors via isRemoteOSSErr.
type remoteOSSError struct{ cause error }

func (e *remoteOSSError) Error() string { return e.cause.Error() }
func (e *remoteOSSError) Unwrap() error { return e.cause }

// localPageMap counts pages on NAS. Returns (map, isEmpty, error).
// whitelist: only entries that pass ValidateUser, ValidateFile, and are regular files.
// NAS readdir errors are fatal (returned, not silently ignored).
func localPageMap(dataDir string) (map[string]bool, bool, error) {
	pagesDir := filepath.Join(dataDir, "pages")
	result := map[string]bool{}

	users, err := os.ReadDir(pagesDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return result, true, nil
		}
		return nil, false, fmt.Errorf("read pages dir: %w", err)
	}
	for _, u := range users {
		if !u.IsDir() {
			continue
		}
		// whitelist: only valid, non-reserved user dirs.
		if api.ValidateUser(u.Name()) != nil {
			slog.Warn("localPageMap: skipping invalid user dir", "name", u.Name())
			continue
		}
		uPath := filepath.Join(pagesDir, u.Name())
		// reject user dirs that are symlinks; an I/O error is fatal.
		if err := pathutil.CheckRegularDir(uPath); err != nil {
			if errors.Is(err, pathutil.ErrNotSafe) || errors.Is(err, fs.ErrNotExist) {
				slog.Warn("skipping non-regular user dir", "path", uPath, "err", err)
				continue
			}
			return nil, false, fmt.Errorf("check user dir %s: %w", uPath, err)
		}
		files, err := os.ReadDir(uPath)
		if err != nil {
			// I/O error reading user dir is fatal.
			return nil, false, fmt.Errorf("read user dir %s: %w", uPath, err)
		}
		for _, f := range files {
			if f.IsDir() || strings.HasPrefix(f.Name(), ".") {
				continue
			}
			// whitelist: only valid file names (.html, lowercase, etc.).
			if api.ValidateFile(f.Name()) != nil {
				slog.Warn("localPageMap: skipping invalid file", "name", f.Name())
				continue
			}
			// regular files only (Lstat, not follow symlinks).
			fPath := filepath.Join(uPath, f.Name())
			fi, err := os.Lstat(fPath)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					// I/O error (not just "gone") is fatal.
					return nil, false, fmt.Errorf("lstat %s: %w", fPath, err)
				}
				continue
			}
			if !fi.Mode().IsRegular() {
				continue
			}
			result[u.Name()+"/"+f.Name()] = true
		}
	}
	return result, len(result) == 0, nil
}

// Ensure unused import reference is satisfied.
var _ = time.Now
