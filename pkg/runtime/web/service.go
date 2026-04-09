package web

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var bingSearchURL = "https://www.bing.com/search"

var bingResultPattern = regexp.MustCompile(`(?s)<li class="b_algo".*?<h2[^>]*><a[^>]*>(.*?)</a></h2>.*?<cite>(.*?)</cite>.*?<p[^>]*>(.*?)</p>`)
var titlePattern = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
var tagPattern = regexp.MustCompile(`(?s)<[^>]+>`)

type Service struct {
	client *http.Client
}

func NewService() *Service {
	return &Service{
		client: &http.Client{Timeout: 20 * time.Second},
	}
}

func (s *Service) Execute(ctx context.Context, input *Request) (*Result, error) {
	if input == nil {
		return nil, fmt.Errorf("web request is required")
	}
	switch input.Operation {
	case "fetch":
		if strings.TrimSpace(input.URL) == "" {
			return nil, fmt.Errorf("url is required")
		}
		body, err := s.fetch(ctx, input.URL)
		if err != nil {
			return nil, err
		}
		return &Result{
			Operation: input.Operation,
			URL:       input.URL,
			Title:     extractTitle(body),
			Content:   truncate(stripTags(body), 6000),
		}, nil
	case "search":
		if strings.TrimSpace(input.Query) == "" {
			return nil, fmt.Errorf("query is required")
		}
		limit := input.Limit
		if limit <= 0 || limit > 10 {
			limit = 5
		}
		body, err := s.fetch(ctx, bingSearchURL+"?q="+url.QueryEscape(input.Query))
		if err != nil {
			return nil, err
		}
		matches := bingResultPattern.FindAllStringSubmatch(body, limit)
		results := make([]SearchResult, 0, len(matches))
		for _, match := range matches {
			if len(match) < 4 {
				continue
			}
			cite := cleanText(match[2])
			results = append(results, SearchResult{
				Title:   cleanText(match[1]),
				URL:     normalizeURL(cite),
				Snippet: cleanText(match[3]),
			})
		}
		if len(results) == 0 {
			return nil, fmt.Errorf("web search returned no parsable results")
		}
		return &Result{
			Operation: input.Operation,
			Results:   results,
		}, nil
	case "research":
		goal := strings.TrimSpace(input.Goal)
		if goal == "" {
			goal = strings.TrimSpace(input.Query)
		}
		if goal == "" {
			return nil, fmt.Errorf("goal is required")
		}
		limit := input.Limit
		if limit <= 0 || limit > 5 {
			limit = 3
		}
		searchResult, err := s.Execute(ctx, &Request{
			Operation: "search",
			Query:     firstNonEmpty(goal, input.Context),
			Limit:     limit,
		})
		if err != nil {
			return nil, err
		}
		research := &ResearchResult{
			Searches:   []string{firstNonEmpty(goal, input.Context)},
			Iterations: 1,
			Sources:    searchResult.Results,
		}
		var excerpts []string
		for _, result := range searchResult.Results {
			excerpt := result.Snippet
			if excerpt == "" && strings.HasPrefix(result.URL, "http") {
				if page, fetchErr := s.Execute(ctx, &Request{Operation: "fetch", URL: result.URL}); fetchErr == nil {
					excerpt = summarizeText(page.Content, 240)
				}
			}
			if excerpt != "" {
				excerpts = append(excerpts, fmt.Sprintf("%s: %s", result.Title, excerpt))
			}
		}
		research.Summary = strings.TrimSpace(strings.Join(excerpts, "\n"))
		if research.Summary == "" {
			research.Summary = "No source excerpts available."
		}
		return &Result{
			Operation: input.Operation,
			Research:  research,
		}, nil
	default:
		return nil, fmt.Errorf("unsupported web operation %q", input.Operation)
	}
}

func (s *Service) fetch(ctx context.Context, rawURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", fmt.Errorf("build web request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; goforge-tool-proxy/1.0)")
	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("web request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", fmt.Errorf("read web response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("web request failed: %s", resp.Status)
	}
	return string(body), nil
}

func extractTitle(body string) string {
	match := titlePattern.FindStringSubmatch(body)
	if len(match) < 2 {
		return ""
	}
	return cleanText(match[1])
}

func stripTags(body string) string {
	return cleanText(tagPattern.ReplaceAllString(body, " "))
}

func cleanText(value string) string {
	value = html.UnescapeString(value)
	value = strings.Join(strings.Fields(value), " ")
	return strings.TrimSpace(value)
}

func normalizeURL(value string) string {
	value = cleanText(value)
	switch {
	case strings.HasPrefix(value, "http://"), strings.HasPrefix(value, "https://"):
		return value
	case strings.HasPrefix(value, "www."):
		return "https://" + value
	default:
		return value
	}
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	if max <= 3 {
		return value[:max]
	}
	return value[:max-3] + "..."
}

func summarizeText(value string, max int) string {
	value = cleanText(value)
	return truncate(value, max)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
