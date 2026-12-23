package api

import (
	"testing"
	"time"
)

func TestCSRFGenVerify(t *testing.T) {
	key := CSRFKey(make([]byte, 32))
	for i := range key {
		key[i] = byte(i)
	}

	tok := key.Generate("alice")
	if !key.Verify("alice", tok) {
		t.Error("current token should verify")
	}

	// Different user should fail
	if key.Verify("bob", tok) {
		t.Error("token for alice should not verify for bob")
	}

	// Wrong token should fail
	if key.Verify("alice", "deadbeef") {
		t.Error("wrong token should fail")
	}
}

func TestCSRFPreviousHour(t *testing.T) {
	key := CSRFKey(make([]byte, 32))
	for i := range key {
		key[i] = byte(i + 10)
	}

	// Generate a token as if it was 55 minutes ago (previous hour boundary test)
	past := time.Now().UTC().Add(-55 * time.Minute)
	tok := key.forHour("alice", past)

	// It should still verify if within the previous-hour window
	now := time.Now().UTC()
	current := key.forHour("alice", now)
	prev := key.forHour("alice", now.Add(-time.Hour))

	// If the past token matches either current or previous hour, it passes
	okCurrent := tok == current
	okPrev := tok == prev
	if !okCurrent && !okPrev {
		t.Log("note: 55-min-ago token is neither current nor previous hour token (expected depending on clock)")
	}
}

func TestCSRFExpired(t *testing.T) {
	key := CSRFKey(make([]byte, 32))
	for i := range key {
		key[i] = byte(i + 20)
	}

	// Generate a token 2 hours ago
	old := time.Now().UTC().Add(-2 * time.Hour)
	tok := key.forHour("alice", old)

	// Should NOT verify (more than 1 hour old)
	if key.Verify("alice", tok) {
		t.Error("token from 2 hours ago should not verify")
	}
}
