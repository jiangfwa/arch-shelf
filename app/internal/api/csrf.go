package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"time"
)

// CSRFKey holds the HMAC key read from the CSRF key file.
type CSRFKey []byte

// LoadCSRFKey reads at least 32 bytes from path.
func LoadCSRFKey(path string) (CSRFKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("csrf key: %w", err)
	}
	if len(data) < 32 {
		return nil, fmt.Errorf("csrf key: file too short (%d bytes, need ≥32)", len(data))
	}
	return CSRFKey(data), nil
}

// Generate produces the HMAC-SHA256(key, user+hour) token.
func (k CSRFKey) Generate(user string) string {
	return k.forHour(user, time.Now().UTC())
}

func (k CSRFKey) forHour(user string, t time.Time) string {
	hour := t.Format("2006010215")
	msg := user + hour
	mac := hmac.New(sha256.New, k)
	mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify checks the token against current and previous hour.
// Returns true if valid.
func (k CSRFKey) Verify(user, token string) bool {
	now := time.Now().UTC()
	current := k.forHour(user, now)
	prev := k.forHour(user, now.Add(-time.Hour))
	okCurrent := subtle.ConstantTimeCompare([]byte(token), []byte(current)) == 1
	okPrev := subtle.ConstantTimeCompare([]byte(token), []byte(prev)) == 1
	return okCurrent || okPrev
}
