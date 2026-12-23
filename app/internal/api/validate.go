package api

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reUser = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	reFile = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}\.html$`)

	reservedUsers = map[string]bool{
		"api": true, "oauth2": true, "healthz": true, "static": true,
	}
)

// ErrInvalidUser is returned when a user name fails validation.
var ErrInvalidUser = errors.New("invalid user name")

// ErrInvalidFile is returned when a file name fails validation.
var ErrInvalidFile = errors.New("invalid file name")

// ValidateUser checks the user segment against the allow-list regex.
func ValidateUser(user string) error {
	if !reUser.MatchString(user) {
		return ErrInvalidUser
	}
	if reservedUsers[user] {
		return ErrInvalidUser
	}
	return nil
}

// ValidateFile checks the file segment against the allow-list regex.
func ValidateFile(file string) error {
	if !reFile.MatchString(file) {
		return ErrInvalidFile
	}
	return nil
}

// UserFromEmail extracts and validates the user prefix from an email address.
// It performs ASCII lower-case normalisation on the prefix.
func UserFromEmail(email, domain string) (string, error) {
	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return "", errors.New("invalid email: missing @")
	}
	if !strings.EqualFold(parts[1], domain) {
		return "", errors.New("invalid email: wrong domain")
	}
	user := strings.ToLower(parts[0])
	if err := ValidateUser(user); err != nil {
		return "", err
	}
	return user, nil
}

// IsValidUTF8 returns true if b is valid UTF-8.
func IsValidUTF8(b []byte) bool {
	return utf8.Valid(b)
}

// hasDangerousSegment returns true if any URL path segment is dangerous
// (contains NUL, backslash, encoded slash %2F or encoded dot %2E used to form ..).
func HasDangerousSegment(rawPath string) bool {
	// Check for NUL bytes, backslash, percent-encoded dot or slash
	lower := strings.ToLower(rawPath)
	if strings.ContainsAny(rawPath, "\x00\\") {
		return true
	}
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%2e") {
		return true
	}
	// Reject literal `..` and `.` segments
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." || seg == "." {
			return true
		}
	}
	return false
}
