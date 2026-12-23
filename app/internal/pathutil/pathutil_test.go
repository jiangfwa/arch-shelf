package pathutil

import (
	"testing"
)

func TestParseOSSKey(t *testing.T) {
	const prefix = "pages/"

	cases := []struct {
		key     string
		wantErr bool
		relKey  string
		user    string
		file    string
	}{
		// valid
		{"pages/alice/foo.html", false, "alice/foo.html", "alice", "foo.html"},
		{"pages/bob/my-design.html", false, "bob/my-design.html", "bob", "my-design.html"},
		// traversal — too many segments
		{"pages/../system/x.html", true, "", "", ""},
		{"pages/a/b/c.html", true, "", "", ""},
		// uppercase user
		{"pages/Alice/x.html", true, "", "", ""},
		// wrong prefix
		{"other/a/x.html", true, "", "", ""},
		// empty segments
		{"pages//foo.html", true, "", "", ""},
		{"pages/alice/", true, "", "", ""},
		// reserved user name
		{"pages/static/x.html", true, "", "", ""},
		{"pages/api/x.html", true, "", "", ""},
	}

	for _, tc := range cases {
		rel, u, f, err := ParseOSSKey(tc.key, prefix)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseOSSKey(%q): expected error", tc.key)
			}
		} else {
			if err != nil {
				t.Errorf("ParseOSSKey(%q): unexpected error: %v", tc.key, err)
			}
			if rel != tc.relKey || u != tc.user || f != tc.file {
				t.Errorf("ParseOSSKey(%q): got rel=%q user=%q file=%q; want rel=%q user=%q file=%q",
					tc.key, rel, u, f, tc.relKey, tc.user, tc.file)
			}
		}
	}
}
