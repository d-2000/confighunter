package discovery

import (
	"strings"
	"testing"
)

func TestGitHubProviderConvertsBlobURLToRawURL(t *testing.T) {
	provider := NewGitHubProvider()
	got, err := provider.DiscoverBatch(Context{Query: "https://github.com/acme/profiles/blob/main/subs/free.txt#readme", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 1 || got.Rejected != 0 {
		t.Fatalf("unexpected result: %+v", got)
	}
	want := "https://raw.githubusercontent.com/acme/profiles/main/subs/free.txt"
	if got.Candidates[0].URL != want {
		t.Fatalf("URL = %q, want %q", got.Candidates[0].URL, want)
	}
	if got.Candidates[0].Type != SourceGitHub || got.Candidates[0].DiscoveredBy != "github" {
		t.Fatalf("unexpected candidate metadata: %+v", got.Candidates[0])
	}
}

func TestGitHubProviderRejectsRepositoryPagesAndUntrustedHosts(t *testing.T) {
	provider := NewGitHubProvider()
	got, err := provider.DiscoverBatch(Context{Query: "https://github.com/acme/profiles\nhttps://github.com.evil.example/acme/profiles/blob/main/feed.txt\nhttp://github.com/acme/profiles/blob/main/feed.txt", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 0 || got.Rejected != 3 {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestWebProviderDeduplicatesAndRejectsUnsafeLines(t *testing.T) {
	provider := NewWebProvider()
	got, err := provider.DiscoverBatch(Context{Query: "# sources\nhttps://example.org/sub.txt#first\nhttps://EXAMPLE.org/sub.txt#second\nhttp://example.org/feed\nhttps://127.0.0.1/feed", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 1 || got.Duplicates != 1 || got.Rejected != 2 {
		t.Fatalf("unexpected result: %+v", got)
	}
	if got.Candidates[0].URL != "https://example.org/sub.txt" {
		t.Fatalf("canonical URL = %q", got.Candidates[0].URL)
	}
}

func TestProviderEnforcesBatchLimit(t *testing.T) {
	provider := NewWebProvider()
	_, err := provider.DiscoverBatch(Context{Query: "https://one.example/feed\nhttps://two.example/feed", Limit: 1})
	if err == nil {
		t.Fatal("expected source batch limit error")
	}
}

func TestProviderRejectsOversizedInput(t *testing.T) {
	provider := NewWebProvider()
	_, err := provider.DiscoverBatch(Context{Query: strings.Repeat("a", maxSourceBatchBytes+1), Limit: 100})
	if err == nil {
		t.Fatal("expected source batch byte limit error")
	}
}
