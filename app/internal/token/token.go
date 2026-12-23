package token

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/jiangfwa/arch-shelf/app/internal/storage"
)

const prefix = "ast_"

var reHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Record is stored at system/tokens/<user>/<sha256hex>.json.
type Record struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// New creates a new token string (not stored).
func New() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

// HashOf returns the hex-encoded SHA-256 of a token string.
func HashOf(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// ValidateHash returns an error if hash is not a 64-char lowercase hex string.
func ValidateHash(hash string) error {
	if !reHash.MatchString(hash) {
		return errors.New("invalid token hash")
	}
	return nil
}

// Store saves a token record for user. It returns the raw token value.
func Store(dataDir, user, name string, days int) (string, error) {
	tok, err := New()
	if err != nil {
		return "", err
	}
	rec := Record{
		Name:      name,
		CreatedAt: time.Now().UTC(),
		ExpiresAt: time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour),
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(dataDir, "system", "tokens", user)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	hashName := HashOf(tok) + ".json"
	path := filepath.Join(dir, hashName)
	if err := storage.AtomicWrite(path, data, 0o640); err != nil {
		return "", err
	}
	return tok, nil
}

// Verify checks a token and returns its owner user. Returns error if not found
// or expired.
func Verify(dataDir, tok string) (string, error) {
	if len(tok) < len(prefix)+1 || tok[:len(prefix)] != prefix {
		return "", errors.New("invalid token format")
	}
	hash := HashOf(tok)
	tokenDir := filepath.Join(dataDir, "system", "tokens")

	entries, err := os.ReadDir(tokenDir)
	if err != nil {
		return "", fmt.Errorf("token store unreadable: %w", err)
	}
	for _, ue := range entries {
		if !ue.IsDir() {
			continue
		}
		user := ue.Name()
		path := filepath.Join(tokenDir, user, hash+".json")
		rec, err := loadRecord(path)
		if err != nil {
			continue
		}
		if time.Now().UTC().After(rec.ExpiresAt) {
			return "", errors.New("token expired")
		}
		return user, nil
	}
	return "", errors.New("token not found")
}

// List returns all token records for a user (including expired).
func List(dataDir, user string) ([]ListEntry, error) {
	dir := filepath.Join(dataDir, "system", "tokens", user)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []ListEntry
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		hash := e.Name()[:len(e.Name())-5]
		if !reHash.MatchString(hash) {
			continue // skip files with non-hash names
		}
		path := filepath.Join(dir, e.Name())
		rec, err := loadRecord(path)
		if err != nil {
			continue
		}
		out = append(out, ListEntry{
			Hash:      hash,
			Name:      rec.Name,
			CreatedAt: rec.CreatedAt,
			ExpiresAt: rec.ExpiresAt,
			Expired:   time.Now().UTC().After(rec.ExpiresAt),
		})
	}
	return out, nil
}

// ListEntry is a token entry for display.
type ListEntry struct {
	Hash      string
	Name      string
	CreatedAt time.Time
	ExpiresAt time.Time
	Expired   bool
}

// Revoke deletes a single token file by its hash.
// The hash must be a 64-char lowercase hex string.
// Returns fs.ErrNotExist if the file does not exist.
func Revoke(dataDir, user, hash string) error {
	if err := ValidateHash(hash); err != nil {
		return err
	}
	// Only operate within the named user's directory.
	path := filepath.Join(dataDir, "system", "tokens", user, hash+".json")
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ErrNotExist
	}
	return err
}

// RevokeAll deletes all token files for user, one at a time.
// It aggregates errors and returns a combined error if any delete fails
// (ignoring not-exist).
func RevokeAll(dataDir, user string) error {
	dir := filepath.Join(dataDir, "system", "tokens", user)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// RevokeUser deletes all token records for user one by one.
// It refuses an empty, invalid or reserved user name.
// Returns a combined error if any individual delete fails.
func RevokeUser(dataDir, user string) error {
	if user == "" {
		return errors.New("user name must not be empty")
	}
	// Import validate inline to avoid a cycle; replicate the check here.
	if err := validateUserName(user); err != nil {
		return fmt.Errorf("invalid user name %q: %w", user, err)
	}
	dir := filepath.Join(dataDir, "system", "tokens", user)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// CleanExpired removes token files that have passed their expiry.
// I/O errors are aggregated; not-exist is treated as already cleaned.
func CleanExpired(dataDir string) (int, error) {
	tokenDir := filepath.Join(dataDir, "system", "tokens")
	users, err := os.ReadDir(tokenDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	count := 0
	var errs []error
	for _, ue := range users {
		if !ue.IsDir() {
			continue
		}
		dir := filepath.Join(tokenDir, ue.Name())
		files, err := os.ReadDir(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("readdir %s: %w", dir, err))
			continue
		}
		for _, f := range files {
			if f.IsDir() || filepath.Ext(f.Name()) != ".json" {
				continue
			}
			path := filepath.Join(dir, f.Name())
			rec, err := loadRecord(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue // already removed, not an error
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("load %s: %w", path, err))
				continue
			}
			if time.Now().UTC().After(rec.ExpiresAt) {
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, fmt.Errorf("remove %s: %w", path, err))
				} else {
					count++
				}
			}
		}
	}
	return count, errors.Join(errs...)
}

func loadRecord(path string) (*Record, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rec Record
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}
