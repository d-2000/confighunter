package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/d-2000/confighunter/internal/collector"
)

const (
	githubAPIMaxBody       = 2 << 20
	githubSearchInterval   = 2 * time.Minute
	githubSearchMaxResults = 10
)

type GitHubAPI interface {
	Get(context.Context, string) ([]byte, error)
}

type SafeGitHubAPI struct {
	fetcher *collector.Fetcher
}

func NewSafeGitHubAPI(fetcher *collector.Fetcher) (*SafeGitHubAPI, error) {
	if fetcher == nil {
		return nil, errors.New("discovery: GitHub API requires a guarded collector")
	}
	return &SafeGitHubAPI{fetcher: fetcher}, nil
}

func (a *SafeGitHubAPI) Get(ctx context.Context, rawURL string) ([]byte, error) {
	if a == nil || a.fetcher == nil {
		return nil, errors.New("discovery: GitHub API client is not initialized")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u == nil || !strings.EqualFold(u.Scheme, "https") ||
		!strings.EqualFold(u.Hostname(), "api.github.com") || u.User != nil ||
		(u.Port() != "" && u.Port() != "443") {
		return nil, errors.New("discovery: GitHub API URL is outside the allowed origin")
	}
	if u.Path != "/search/repositories" && !strings.Contains(u.Path, "/git/trees/") {
		return nil, errors.New("discovery: GitHub API endpoint is not allowed")
	}
	result, err := a.fetcher.Fetch(ctx, "github-discovery", u.String(), githubAPIMaxBody)
	if err != nil {
		var statusErr *collector.HTTPStatusError
		if errors.As(err, &statusErr) && (statusErr.StatusCode == 403 || statusErr.StatusCode == 429) {
			return nil, errors.New("discovery: GitHub API rate limit or access restriction; stop and retry later")
		}
		return nil, fmt.Errorf("discovery: GitHub API request failed: %w", err)
	}
	return result.Body, nil
}

type GitHubSearchProvider struct {
	api  GitHubAPI
	gate *githubSearchGate
}

type githubSearchGate struct {
	mu       sync.Mutex
	next     time.Time
	interval time.Duration
}

var defaultGitHubSearchGate = &githubSearchGate{interval: githubSearchInterval}

func NewGitHubSearchProvider(api GitHubAPI) (*GitHubSearchProvider, error) {
	if api == nil {
		return nil, errors.New("discovery: GitHub API client is required")
	}
	return newGitHubSearchProvider(api, defaultGitHubSearchGate)
}

func newGitHubSearchProvider(api GitHubAPI, gate *githubSearchGate) (*GitHubSearchProvider, error) {
	if api == nil || gate == nil {
		return nil, errors.New("discovery: GitHub API client and search gate are required")
	}
	return &GitHubSearchProvider{api: api, gate: gate}, nil
}

func (*GitHubSearchProvider) Type() SourceType { return SourceGitHub }

func (p *GitHubSearchProvider) Discover(ctx Context) ([]Candidate, error) {
	result, err := p.DiscoverBatch(ctx)
	return result.Candidates, err
}

// DiscoverBatch performs one repository search and inspects at most one
// repository tree. It never downloads candidate files; the guarded Collector
// remains the only component allowed to fetch their contents.
func (p *GitHubSearchProvider) DiscoverBatch(input Context) (Result, error) {
	if p == nil || p.api == nil || p.gate == nil {
		return Result{}, errors.New("discovery: GitHub search provider is not initialized")
	}
	query := strings.TrimSpace(input.Query)
	if query == "" || len(query) > 256 || strings.ContainsAny(query, "\r\n") {
		return Result{}, errors.New("discovery: GitHub search query must be 1-256 bytes on one line")
	}
	limit := input.Limit
	if limit < 1 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	ctx := input.RequestContext
	if ctx == nil {
		ctx = context.Background()
	}
	if err := p.waitForSearchSlot(ctx); err != nil {
		return Result{}, err
	}

	searchURL := "https://api.github.com/search/repositories?" + url.Values{
		"q": {query}, "sort": {"updated"}, "order": {"desc"},
		"per_page": {strconv.Itoa(githubSearchMaxResults)},
	}.Encode()
	searchBody, err := p.api.Get(ctx, searchURL)
	if err != nil {
		return Result{}, err
	}
	var search struct {
		Incomplete bool `json:"incomplete_results"`
		Items      []struct {
			FullName      string `json:"full_name"`
			DefaultBranch string `json:"default_branch"`
			Archived      bool   `json:"archived"`
			Fork          bool   `json:"fork"`
		} `json:"items"`
	}
	if err := json.Unmarshal(searchBody, &search); err != nil {
		return Result{}, fmt.Errorf("discovery: decode GitHub repository search: %w", err)
	}
	if search.Incomplete {
		return Result{}, errors.New("discovery: GitHub search returned incomplete results; narrow the query and retry")
	}
	if len(search.Items) == 0 {
		return Result{}, nil
	}

	result := Result{Candidates: make([]Candidate, 0)}
	var repository *struct {
		FullName      string `json:"full_name"`
		DefaultBranch string `json:"default_branch"`
		Archived      bool   `json:"archived"`
		Fork          bool   `json:"fork"`
	}
	for i := range search.Items {
		item := &search.Items[i]
		if !item.Archived && !item.Fork && validGitHubRepositoryName(item.FullName) && validGitHubRef(item.DefaultBranch) {
			repository = item
			break
		}
	}
	if repository == nil {
		result.Rejected++
		return result, nil
	}
	treeURL := "https://api.github.com/repos/" + repository.FullName +
		"/git/trees/" + url.PathEscape(repository.DefaultBranch) + "?recursive=1"
	treeBody, err := p.api.Get(ctx, treeURL)
	if err != nil {
		return Result{}, err
	}
	var tree struct {
		Truncated bool `json:"truncated"`
		Entries   []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(treeBody, &tree); err != nil {
		return Result{}, fmt.Errorf("discovery: decode GitHub repository tree: %w", err)
	}
	if tree.Truncated {
		return Result{}, errors.New("discovery: GitHub repository tree is truncated; refusing incomplete discovery")
	}
	seen := make(map[string]struct{})
	for _, entry := range tree.Entries {
		if len(result.Candidates) >= limit {
			break
		}
		if entry.Type != "blob" || entry.Size < 0 || entry.Size > githubAPIMaxBody ||
			!likelySubscriptionPath(entry.Path) || !validGitHubFilePath(entry.Path) {
			continue
		}
		rawURL := githubRawFileURL(repository.FullName, repository.DefaultBranch, entry.Path)
		candidate, err := NormalizeCandidate(Candidate{
			Type: SourceGitHub, URL: rawURL, Name: repository.FullName + "/" + entry.Path,
			DiscoveredBy: "github_api_search",
		})
		if err != nil {
			result.Rejected++
			continue
		}
		if _, exists := seen[candidate.URL]; exists {
			result.Duplicates++
			continue
		}
		seen[candidate.URL] = struct{}{}
		result.Candidates = append(result.Candidates, candidate)
	}
	if len(result.Candidates) == 0 && result.Rejected == 0 {
		result.Rejected = 1
	}
	return result, nil
}

func (p *GitHubSearchProvider) waitForSearchSlot(ctx context.Context) error {
	p.gate.mu.Lock()
	now := time.Now()
	slot := p.gate.next
	if slot.Before(now) {
		slot = now
	}
	p.gate.next = slot.Add(p.gate.interval)
	wait := slot.Sub(now)
	p.gate.mu.Unlock()
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func validGitHubRepositoryName(value string) bool {
	parts := strings.Split(value, "/")
	if len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for _, r := range part {
			if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') &&
				!(r >= '0' && r <= '9') && r != '-' && r != '_' && r != '.' {
				return false
			}
		}
	}
	return true
}

func validGitHubRef(value string) bool {
	if value == "" || len(value) > 255 || strings.HasPrefix(value, "/") ||
		strings.HasSuffix(value, "/") || strings.Contains(value, "//") ||
		strings.Contains(value, "..") || strings.Contains(value, "@{") ||
		strings.HasSuffix(strings.ToLower(value), ".lock") ||
		strings.ContainsAny(value, "\\\\~^:?*[") {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func validGitHubFilePath(value string) bool {
	if value == "" || len(value) > 512 || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") {
		return false
	}
	clean := path.Clean(value)
	if clean != value || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return false
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func likelySubscriptionPath(value string) bool {
	base := strings.ToLower(path.Base(value))
	switch path.Ext(base) {
	case ".txt", ".yaml", ".yml", ".json", ".conf", ".list":
	default:
		return false
	}
	for _, marker := range []string{"sub", "config", "proxy", "clash", "v2ray", "sing-box", "singbox", "xray", "node"} {
		if strings.Contains(base, marker) {
			return true
		}
	}
	return false
}

func githubRawFileURL(repository, branch, filePath string) string {
	escapeSegments := func(value string) string {
		parts := strings.Split(value, "/")
		for i := range parts {
			parts[i] = url.PathEscape(parts[i])
		}
		return strings.Join(parts, "/")
	}
	return "https://raw.githubusercontent.com/" + escapeSegments(repository) + "/" +
		escapeSegments(branch) + "/" + escapeSegments(filePath)
}
