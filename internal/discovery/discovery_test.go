package discovery

import "testing"

func TestNormalizeCandidate(t *testing.T) {
	got, err := NormalizeCandidate(Candidate{Type: SourceGitHub, URL: "HTTPS://GitHub.COM/d-2000/confighunter/#readme", Name: "  ConfigHunter  "})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://github.com/d-2000/confighunter/" {
		t.Fatalf("canonical URL = %q", got.URL)
	}
	if got.Name != "ConfigHunter" {
		t.Fatalf("name = %q", got.Name)
	}
}

func TestNormalizeCandidateRejectsUnsafeURLs(t *testing.T) {
	cases := []string{"http://example.com/feed", "https://127.0.0.1/admin", "https://10.0.0.5/feed", "https://user:pass@example.com/feed", "https://example.com:8443/feed"}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			if _, err := NormalizeCandidate(Candidate{Type: SourceWeb, URL: raw}); err == nil {
				t.Fatalf("expected rejection for %q", raw)
			}
		})
	}
}

func TestNormalizeCandidateRejectsUnknownType(t *testing.T) {
	if _, err := NormalizeCandidate(Candidate{Type: "unknown", URL: "https://example.com"}); err == nil {
		t.Fatal("expected unsupported source type error")
	}
}
