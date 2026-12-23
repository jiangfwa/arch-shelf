package token

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTokenStoreVerify(t *testing.T) {
	dir := t.TempDir()
	tok, err := Store(dir, "alice", "mytoken", 90)
	if err != nil {
		t.Fatal(err)
	}
	if tok[:4] != "ast_" {
		t.Errorf("token prefix: got %q", tok[:4])
	}

	user, err := Verify(dir, tok)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if user != "alice" {
		t.Errorf("user: got %q", user)
	}
}

func TestTokenExpiry(t *testing.T) {
	dir := t.TempDir()
	tok, err := Store(dir, "alice", "short", 90)
	if err != nil {
		t.Fatal(err)
	}

	// Manipulate the record to be expired
	hash := HashOf(tok)
	recPath := filepath.Join(dir, "system", "tokens", "alice", hash+".json")
	rec, err := loadRecord(recPath)
	if err != nil {
		t.Fatal(err)
	}
	rec.ExpiresAt = time.Now().UTC().Add(-time.Hour)
	data, _ := json.Marshal(rec)
	os.WriteFile(recPath, data, 0o640) //nolint:errcheck

	_, err = Verify(dir, tok)
	if err == nil {
		t.Error("expected error for expired token")
	}
}

func TestTokenRevoke(t *testing.T) {
	dir := t.TempDir()
	tok, err := Store(dir, "bob", "work", 90)
	if err != nil {
		t.Fatal(err)
	}
	hash := HashOf(tok)

	if err := Revoke(dir, "bob", hash); err != nil {
		t.Fatal(err)
	}
	_, err = Verify(dir, tok)
	if err == nil {
		t.Error("expected error after revocation")
	}
}

func TestTokenRevokeAll(t *testing.T) {
	dir := t.TempDir()
	tok1, _ := Store(dir, "carol", "t1", 90)
	tok2, _ := Store(dir, "carol", "t2", 90)

	if err := RevokeAll(dir, "carol"); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{tok1, tok2} {
		if _, err := Verify(dir, tok); err == nil {
			t.Errorf("token %s should be revoked", tok)
		}
	}
}

func TestTokenList(t *testing.T) {
	dir := t.TempDir()
	Store(dir, "dave", "first", 90)  //nolint:errcheck
	Store(dir, "dave", "second", 30) //nolint:errcheck

	list, err := List(dir, "dave")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("expected 2 tokens, got %d", len(list))
	}
}

func TestTokenRevokeUser(t *testing.T) {
	dir := t.TempDir()
	tok, _ := Store(dir, "eve", "mykey", 90) //nolint:errcheck

	if err := RevokeUser(dir, "eve"); err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(dir, tok); err == nil {
		t.Error("expected token to be gone after revoke-user")
	}
}

func TestTokenInvalidFormat(t *testing.T) {
	dir := t.TempDir()
	_, err := Verify(dir, "notavat_token")
	if err == nil {
		t.Error("expected error for token without ast_ prefix")
	}
}
