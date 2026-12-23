package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSiteName_DefaultAndOrg(t *testing.T) {
	for _, tc := range []struct{ org, want string }{
		{"", "Arch Shelf"},
		{"Acme", "Acme Arch Shelf"},
	} {
		srv, _, _ := newTestServer(t)
		srv.cfg.OrgName = tc.org

		r := httptest.NewRequest("GET", "/", nil)
		r.Host = "view.test"
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), "<title>"+tc.want+"</title>") {
			t.Errorf("org %q: index title missing %q", tc.org, tc.want)
		}

		r = httptest.NewRequest("GET", "/", nil)
		r.Host = "admin.test"
		r.Header.Set("X-Auth-Request-Email", "alice@test.com")
		w = httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), tc.want+" · API Tokens") || !strings.Contains(w.Body.String(), tc.want+" Admin") {
			t.Errorf("org %q: admin page missing %q", tc.org, tc.want)
		}
	}
}

// An org name with HTML in it is escaped, not injected.
func TestSiteName_Escaped(t *testing.T) {
	srv, _, _ := newTestServer(t)
	srv.cfg.OrgName = `<script>x</script>`
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "view.test"
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "<script>x</script>") {
		t.Fatal("org name was not escaped")
	}
}
