package adminui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedConsole(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ConfigHunter") {
		t.Fatalf("unexpected response: %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatal("missing restrictive CSP")
	}
}

func readStatic(t *testing.T, name string) string {
	t.Helper()
	data, err := fs.ReadFile(content, "static/"+name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

// The console runs under `default-src 'self'; script-src 'self'; style-src 'self'`.
// These checks keep the markup compatible with that policy so a future edit cannot
// silently break the whole panel.
func TestIndexIsCSPSafeAndAssetsResolve(t *testing.T) {
	index := readStatic(t, "index.html")
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?is)<style\b`),
		regexp.MustCompile(`(?i)\sstyle\s*=`),
		regexp.MustCompile(`(?i)\son[a-z]+\s*=`),
		regexp.MustCompile(`(?i)javascript:`),
	} {
		if re.MatchString(index) {
			t.Errorf("index.html contains markup the CSP forbids: %s", re)
		}
	}
	for _, tag := range regexp.MustCompile(`(?is)<script\b[^>]*>`).FindAllString(index, -1) {
		if !strings.Contains(tag, " src=") {
			t.Errorf("inline script is blocked by the CSP: %s", tag)
		}
	}
	refs := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`).FindAllStringSubmatch(index, -1)
	if len(refs) < 9 {
		t.Fatalf("expected the stylesheet and all scripts to be referenced, got %d", len(refs))
	}
	scripts := regexp.MustCompile(`<script src="(/assets/[^"]+)"`).FindAllStringSubmatch(index, -1)
	if scripts[0][1] != "/assets/js/core.js" || scripts[len(scripts)-1][1] != "/assets/js/main.js" {
		t.Fatalf("core.js must load first and main.js last: %v", scripts)
	}
	h := Handler()
	for _, ref := range refs {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, ref[1], nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s is referenced but not served: %d", ref[1], rec.Code)
		}
	}
}

func TestConsoleScriptsAvoidUnsafePatterns(t *testing.T) {
	forbidden := map[string]*regexp.Regexp{
		"innerHTML":          regexp.MustCompile(`\.(inner|outer)HTML\b|insertAdjacentHTML`),
		"eval":               regexp.MustCompile(`\beval\s*\(|new Function\(|document\.write`),
		"inline style attr":  regexp.MustCompile(`setAttribute\(\s*["']style["']`),
		"external url":       regexp.MustCompile(`https?://[a-z0-9.-]+\.[a-z]{2,}`),
		"storage of secrets": regexp.MustCompile(`localStorage\.setItem\([^)]*(csrf|token|password)`),
	}
	entries, err := fs.ReadDir(content, "static/js")
	if err != nil || len(entries) == 0 {
		t.Fatalf("static/js missing: %v", err)
	}
	for _, e := range entries {
		src := readStatic(t, "js/"+e.Name())
		for name, re := range forbidden {
			for _, loc := range re.FindAllString(src, -1) {
				if name == "external url" && allowedURL(loc) {
					continue
				}
				t.Errorf("%s uses %s (%q)", e.Name(), name, loc)
			}
		}
	}
	css := readStatic(t, "app.css")
	if regexp.MustCompile(`https?://|@import|url\(`).MatchString(css) {
		t.Error("app.css must not reference external resources")
	}
}

// allowedURL permits the SVG namespace and documentation placeholders, which are
// never fetched by the browser.
func allowedURL(u string) bool {
	for _, ok := range []string{"www.w3.org", "example.org", "github.com"} {
		if strings.Contains(u, ok) {
			return true
		}
	}
	return false
}
