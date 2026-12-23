package api

import (
	"testing"
)

func TestValidateUser(t *testing.T) {
	valid := []string{"alice", "a0", "bob.k", "user_1", "a-b", "x012345678901234567890123456789012345678901234567890123456789012"}
	for _, u := range valid {
		if err := ValidateUser(u); err != nil {
			t.Errorf("ValidateUser(%q) unexpected error: %v", u, err)
		}
	}

	invalid := []string{
		"", "-start", ".start", "_start", "0_start!",
		"api", "oauth2", "healthz", "static",
		"UPPER", "user name", "../../etc",
		"a%2Fb", "a\x00b", "a\\b",
		"toolongname0123456789012345678901234567890123456789012345678901234",
	}
	for _, u := range invalid {
		if err := ValidateUser(u); err == nil {
			t.Errorf("ValidateUser(%q) expected error, got nil", u)
		}
	}
}

func TestValidateFile(t *testing.T) {
	valid := []string{"foo.html", "2026-12-23-design.html", "a0.html", "0a.html"}
	for _, f := range valid {
		if err := ValidateFile(f); err != nil {
			t.Errorf("ValidateFile(%q) unexpected error: %v", f, err)
		}
	}

	invalid := []string{
		"", ".hidden.html", "foo.txt", "foo.HTML", "FOO.html",
		"foo/bar.html", "foo bar.html", "../etc/passwd",
		"a_b.html",    // underscores not allowed in file names
		"a.b.html",    // dots not allowed in file names
		"a%2fb.html",  // percent-encoded slash
		"a%2eb.html",  // percent-encoded dot
		"a\x00b.html", // NUL
		"a\\b.html",   // backslash
		"-start.html",
	}
	for _, f := range invalid {
		if err := ValidateFile(f); err == nil {
			t.Errorf("ValidateFile(%q) expected error, got nil", f)
		}
	}
}

func TestHasDangerousSegment(t *testing.T) {
	dangerous := []string{
		"../etc", "%2e%2e", "%2f", "a\x00b", "a\\b",
		"%2E%2E", "%2F",
	}
	for _, s := range dangerous {
		if !HasDangerousSegment(s) {
			t.Errorf("HasDangerousSegment(%q) expected true", s)
		}
	}
	safe := []string{"alice", "foo.html", "2026-12-23", "normal-path"}
	for _, s := range safe {
		if HasDangerousSegment(s) {
			t.Errorf("HasDangerousSegment(%q) expected false", s)
		}
	}
}

func TestUserFromEmail(t *testing.T) {
	user, err := UserFromEmail("alice@example.com", "example.com")
	if err != nil || user != "alice" {
		t.Errorf("expected alice, got %q %v", user, err)
	}

	// wrong domain
	_, err = UserFromEmail("alice@other.com", "example.com")
	if err == nil {
		t.Error("expected error for wrong domain")
	}

	// reserved user
	_, err = UserFromEmail("api@example.com", "example.com")
	if err == nil {
		t.Error("expected error for reserved user")
	}

	// no @
	_, err = UserFromEmail("noatsign", "example.com")
	if err == nil {
		t.Error("expected error for missing @")
	}
}
