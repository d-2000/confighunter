package discovery

import (
	"errors"
	"net/url"
	"strings"
)

// BatchProvider converts bounded text input into source candidates. Providers
// are deliberately pure: they do not fetch remote content or access the DB.
const maxSourceBatchBytes = 256 << 10

type BatchProvider interface {
	Type() SourceType
	DiscoverBatch(Context) (Result, error)
}

type GitHubProvider struct {
	search *GitHubSearchProvider
}

func NewGitHubProvider() *GitHubProvider { return &GitHubProvider{} }

func NewGitHubProviderWithAPI(api GitHubAPI) (*GitHubProvider, error) {
	search, err := NewGitHubSearchProvider(api)
	if err != nil {
		return nil, err
	}
	return &GitHubProvider{search: search}, nil
}
func (*GitHubProvider) Type() SourceType { return SourceGitHub }

func (p *GitHubProvider) Discover(ctx Context) ([]Candidate, error) {
	result, err := p.DiscoverBatch(ctx)
	return result.Candidates, err
}

func (p *GitHubProvider) DiscoverBatch(ctx Context) (Result, error) {
	if isGitHubURLBatch(ctx.Query) {
		return discoverLines(ctx, SourceGitHub, normalizeGitHubFileURL)
	}
	if p != nil && p.search != nil {
		return p.search.DiscoverBatch(ctx)
	}
	return Result{}, errors.New("discovery: GitHub search is not configured; provide explicit GitHub file URLs")
}

func isGitHubURLBatch(input string) bool {
	for _, line := range strings.Split(input, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		return strings.HasPrefix(strings.ToLower(line), "https://")
	}
	return false
}

type WebProvider struct{}

func NewWebProvider() *WebProvider    { return &WebProvider{} }
func (*WebProvider) Type() SourceType { return SourceWeb }

func (p *WebProvider) Discover(ctx Context) ([]Candidate, error) {
	result, err := p.DiscoverBatch(ctx)
	return result.Candidates, err
}

func (p *WebProvider) DiscoverBatch(ctx Context) (Result, error) {
	return discoverLines(ctx, SourceWeb, func(raw string) (string, string, error) {
		return strings.TrimSpace(raw), "", nil
	})
}

func discoverLines(ctx Context, sourceType SourceType, transform func(string) (string, string, error)) (Result, error) {
	if len(ctx.Query) > maxSourceBatchBytes {
		return Result{}, errors.New("discovery: source batch exceeds byte limit")
	}
	if ctx.Limit < 1 || ctx.Limit > 1000 {
		ctx.Limit = 100
	}
	result := Result{Candidates: make([]Candidate, 0)}
	seen := make(map[string]struct{})
	for _, raw := range strings.Split(ctx.Query, "\n") {
		raw = strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		if len(raw) > 2048 {
			result.Rejected++
			continue
		}
		if len(result.Candidates)+result.Rejected+result.Duplicates >= ctx.Limit {
			return Result{}, errors.New("discovery: source batch exceeds item limit")
		}
		canonicalURL, name, err := transform(raw)
		if err != nil {
			result.Rejected++
			continue
		}
		candidate, err := NormalizeCandidate(Candidate{
			Type: sourceType, URL: canonicalURL, Name: name, DiscoveredBy: string(sourceType),
		})
		if err != nil {
			result.Rejected++
			continue
		}
		if _, ok := seen[candidate.URL]; ok {
			result.Duplicates++
			continue
		}
		seen[candidate.URL] = struct{}{}
		result.Candidates = append(result.Candidates, candidate)
	}
	if len(result.Candidates) == 0 && result.Rejected == 0 && result.Duplicates == 0 {
		return result, errors.New("discovery: no source URLs supplied")
	}
	return result, nil
}

// normalizeGitHubFileURL accepts public GitHub repository file URLs only.
// Blob URLs are converted to raw.githubusercontent.com so collection retrieves
// the actual feed instead of the HTML presentation page.
func normalizeGitHubFileURL(raw string) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return "", "", errors.New("discovery: invalid GitHub URL")
	}
	if port := u.Port(); port != "" && port != "443" {
		return "", "", errors.New("discovery: non-standard GitHub port")
	}
	host := strings.ToLower(u.Hostname())
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	name := ""
	if host == "github.com" {
		if len(parts) < 5 || (parts[2] != "blob" && parts[2] != "raw") {
			return "", "", errors.New("discovery: expected a GitHub file URL")
		}
		owner, repository, branch := parts[0], parts[1], parts[3]
		filePath := strings.Join(parts[4:], "/")
		if owner == "" || repository == "" || branch == "" || filePath == "" {
			return "", "", errors.New("discovery: incomplete GitHub file URL")
		}
		name = owner + "/" + repository + "/" + filePath
		u = &url.URL{
			Scheme: "https", Host: "raw.githubusercontent.com",
			Path: "/" + owner + "/" + repository + "/" + branch + "/" + filePath,
		}
	} else if host == "raw.githubusercontent.com" && len(parts) >= 4 {
		name = strings.Join([]string{parts[0], parts[1], strings.Join(parts[3:], "/")}, "/")
	} else {
		return "", "", errors.New("discovery: unsupported GitHub host or URL shape")
	}
	u.RawQuery = ""
	u.Fragment = ""
	candidate, err := NormalizeCandidate(Candidate{Type: SourceGitHub, URL: u.String()})
	if err != nil {
		return "", "", err
	}
	return candidate.URL, name, nil
}
