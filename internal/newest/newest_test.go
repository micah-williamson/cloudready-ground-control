package newest

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, own string
		newer       bool
	}{
		{"1.2.4", "1.2.3", true},
		{"1.10.0", "1.9.9", true},
		{"2.0.0", "1.9.9", true},
		{"1.2.3", "1.2.3", false},
		{"1.2.3", "1.3.0", false},
		{"1.2.3", "1.2.3-rc.1", true},
		{"1.2.3-rc.2", "1.2.3", false},
		{"1.2.3", "something", false},
		{"something", "1.2.3", false},
	} {
		if got := Newer(c.latest, c.own); got != c.newer {
			t.Errorf("Newer(%q, %q) is %v", c.latest, c.own, got)
		}
	}
}

// The address and the answers are as GitHub has them, with and without a release.
func TestRelease(t *testing.T) {
	to := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/latest" {
			if r.Method != http.MethodHead || r.URL.RawQuery != "" || r.Header.Get("User-Agent") != "ground-control" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Errorf("the request says more than it has to: %s %s %v", r.Method, r.URL, r.Header)
			}
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		t.Errorf("went on to %s", r.URL.Path)
	}))
	defer server.Close()
	releases := server.URL + "/releases"

	to = releases + "/tag/v1.4.0"
	if got, err := Release(t.Context(), releases); err != nil || got != "1.4.0" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, other := range []string{releases, releases + "/tag/nightly", releases + "/tag/v1.0.0%1b[2J"} {
		to = other
		if got, err := Release(t.Context(), releases); err == nil {
			t.Errorf("%s gave %q", other, got)
		}
	}
	server.Close()
	if _, err := Release(t.Context(), releases); err == nil {
		t.Error("no error without a connection")
	}
}
