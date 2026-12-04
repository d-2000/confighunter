package discovery

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type stubGitHubAPI struct {
	responses [][]byte
	urls      []string
	err       error
}

func (s *stubGitHubAPI) Get(_ context.Context, rawURL string) ([]byte, error) {
	s.urls = append(s.urls, rawURL)
	if s.err != nil {
		return nil, s.err
	}
	if len(s.responses) == 0 {
		return nil, errors.New("unexpected GitHub API request")
	}
	body := s.responses[0]
	s.responses = s.responses[1:]
	return body, nil
}

func TestGitHubSearchProviderDiscoversLikelyFeedFiles(t *testing.T) {
	api := &stubGitHubAPI{responses: [][]byte{
		[]byte(`{"incomplete_results":false,"items":[{"full_name":"sample/profiles","default_branch":"main","archived":false,"fork":false}]}`),
		[]byte(`{"truncated":false,"tree":[
			{"path":"README.md","type":"blob","size":100},
			{"path":"configs/subscription.txt","type":"blob","size":500},
			{"path":"configs/clash.yaml","type":"blob","size":900},
			{"path":"src/config.go","type":"blob","size":300},
			{"path":"configs/too-large-sub.txt","type":"blob","size":3000000},
			{"path":"configs/subscription.txt","type":"tree","size":0}
		]}`),
	}}
	provider, err := newTestGitHubSearchProvider(api)
	if err != nil {
		t.Fatal(err)
	}
	got, err := provider.DiscoverBatch(Context{Query: "v2ray subscription", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 2 || got.Rejected != 0 {
		t.Fatalf("unexpected result: %+v", got)
	}
	if got.Candidates[0].URL != "https://raw.githubusercontent.com/sample/profiles/main/configs/subscription.txt" {
		t.Fatalf("unexpected first URL: %q", got.Candidates[0].URL)
	}
	if got.Candidates[1].URL != "https://raw.githubusercontent.com/sample/profiles/main/configs/clash.yaml" {
		t.Fatalf("unexpected second URL: %q", got.Candidates[1].URL)
	}
	if got.Candidates[0].DiscoveredBy != "github_api_search" {
		t.Fatalf("unexpected discovery source: %+v", got.Candidates[0])
	}
	if len(api.urls) != 2 || !strings.Contains(api.urls[0], "q=v2ray+subscription") {
		t.Fatalf("unexpected API requests: %#v", api.urls)
	}
}

func TestGitHubSearchProviderRejectsInvalidQueriesWithoutRequests(t *testing.T) {
	api := &stubGitHubAPI{}
	provider, err := newTestGitHubSearchProvider(api)
	if err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"", "  ", "one\ntwo", strings.Repeat("x", 257)} {
		if _, err := provider.DiscoverBatch(Context{Query: query}); err == nil {
			t.Fatalf("expected invalid query rejection for %q", query)
		}
	}
	if len(api.urls) != 0 {
		t.Fatalf("invalid query caused requests: %#v", api.urls)
	}
}

func TestGitHubSearchProviderRejectsIncompleteSearchAndTruncatedTrees(t *testing.T) {
	for name, responses := range map[string][][]byte{
		"incomplete search": {[]byte(`{"incomplete_results":true,"items":[]}`)},
		"truncated tree": {
			[]byte(`{"incomplete_results":false,"items":[{"full_name":"sample/profiles","default_branch":"main"}]}`),
			[]byte(`{"truncated":true,"tree":[]}`),
		},
	} {
		t.Run(name, func(t *testing.T) {
			provider, err := newTestGitHubSearchProvider(&stubGitHubAPI{responses: responses})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := provider.DiscoverBatch(Context{Query: "subscription"}); err == nil {
				t.Fatal("expected incomplete discovery to fail closed")
			}
		})
	}
}

func TestGitHubSearchProviderRejectsInvalidRepositoryAndFilePaths(t *testing.T) {
	if validGitHubRepositoryName("owner/repo/extra") || validGitHubRepositoryName("../repo") ||
		validGitHubFilePath("../secrets/sub.txt") || validGitHubFilePath("/sub.txt") ||
		validGitHubFilePath("configs/../sub.txt") {
		t.Fatal("unsafe GitHub path unexpectedly accepted")
	}
	if !validGitHubRepositoryName("Owner_1/repo.name") || !validGitHubFilePath("configs/sub.txt") {
		t.Fatal("valid GitHub repository or file path rejected")
	}
}

func TestGitHubSearchProviderHonorsCandidateLimit(t *testing.T) {
	api := &stubGitHubAPI{responses: [][]byte{
		[]byte(`{"items":[{"full_name":"sample/profiles","default_branch":"main"}]}`),
		[]byte(`{"tree":[
			{"path":"a/sub.txt","type":"blob","size":10},
			{"path":"b/sub.txt","type":"blob","size":10}
		]}`),
	}}
	provider, err := newTestGitHubSearchProvider(api)
	if err != nil {
		t.Fatal(err)
	}
	got, err := provider.DiscoverBatch(Context{Query: "subscription", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Candidates) != 1 {
		t.Fatalf("candidate limit not enforced: %+v", got)
	}
}

func TestGitHubProviderCombinesExplicitURLsAndAPIQuery(t *testing.T) {
	api := &stubGitHubAPI{responses: [][]byte{
		[]byte(`{"items":[{"full_name":"sample/profiles","default_branch":"main"}]}`),
		[]byte(`{"tree":[{"path":"subs.txt","type":"blob","size":10}]}`),
	}}
	provider, err := newTestGitHubProviderWithAPI(api)
	if err != nil {
		t.Fatal(err)
	}
	explicit, err := provider.DiscoverBatch(Context{Query: "https://github.com/sample/profiles/blob/main/subs.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(explicit.Candidates) != 1 || len(api.urls) != 0 {
		t.Fatalf("explicit URL should not call API: result=%+v requests=%v", explicit, api.urls)
	}
	searchProvider, err := newTestGitHubProviderWithAPI(api)
	if err != nil {
		t.Fatal(err)
	}
	discovered, err := searchProvider.DiscoverBatch(Context{Query: "vless subscription"})
	if err != nil {
		t.Fatal(err)
	}
	if len(discovered.Candidates) != 1 || len(api.urls) != 2 {
		t.Fatalf("search query did not use API: result=%+v requests=%v", discovered, api.urls)
	}
}

func newTestGitHubSearchProvider(api GitHubAPI) (*GitHubSearchProvider, error) {
	return newGitHubSearchProvider(api, &githubSearchGate{})
}

func newTestGitHubProviderWithAPI(api GitHubAPI) (*GitHubProvider, error) {
	search, err := newTestGitHubSearchProvider(api)
	if err != nil {
		return nil, err
	}
	return &GitHubProvider{search: search}, nil
}
