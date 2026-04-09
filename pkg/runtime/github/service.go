package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const defaultBaseURL = "https://api.github.com"

type Service struct {
	baseURL string
	client  *http.Client
	token   string
}

func NewService() *Service {
	return &Service{
		baseURL: defaultBaseURL,
		client: &http.Client{
			Timeout: 20 * time.Second,
		},
		token: firstNonEmpty(os.Getenv("GITHUB_TOKEN"), os.Getenv("GH_TOKEN")),
	}
}

func (s *Service) Execute(ctx context.Context, input *Request) (*Result, error) {
	if input == nil {
		return nil, fmt.Errorf("github request is required")
	}

	switch input.Operation {
	case "repo_get":
		if input.Repo == "" {
			return nil, fmt.Errorf("repo is required")
		}
		var data map[string]interface{}
		if err := s.getJSON(ctx, "/repos/"+input.Repo, &data); err != nil {
			return nil, err
		}
		return &Result{
			Operation: input.Operation,
			Repo:      input.Repo,
			Data:      compactRepoData(data),
			URL:       fmt.Sprintf("https://github.com/%s", input.Repo),
		}, nil
	case "issue_get":
		if input.Repo == "" || input.Number <= 0 {
			return nil, fmt.Errorf("repo and positive number are required")
		}
		var data map[string]interface{}
		if err := s.getJSON(ctx, fmt.Sprintf("/repos/%s/issues/%d", input.Repo, input.Number), &data); err != nil {
			return nil, err
		}
		return &Result{
			Operation: input.Operation,
			Repo:      input.Repo,
			Number:    input.Number,
			Data:      compactIssueData(data),
			URL:       fmt.Sprintf("https://github.com/%s/issues/%d", input.Repo, input.Number),
		}, nil
	case "file_get":
		if input.Repo == "" || input.Path == "" {
			return nil, fmt.Errorf("repo and path are required")
		}
		path := fmt.Sprintf("/repos/%s/contents/%s", input.Repo, strings.TrimPrefix(input.Path, "/"))
		params := url.Values{}
		if input.Ref != "" {
			params.Set("ref", input.Ref)
		}
		var payload struct {
			Name        string `json:"name"`
			Path        string `json:"path"`
			SHA         string `json:"sha"`
			HTMLURL     string `json:"html_url"`
			DownloadURL string `json:"download_url"`
			Encoding    string `json:"encoding"`
			Content     string `json:"content"`
			Size        int    `json:"size"`
			Type        string `json:"type"`
		}
		if err := s.getJSON(ctx, withQuery(path, params), &payload); err != nil {
			return nil, err
		}
		content := payload.Content
		if payload.Encoding == "base64" {
			decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(content, "\n", ""))
			if err != nil {
				return nil, fmt.Errorf("decode github file content: %w", err)
			}
			content = string(decoded)
		}
		return &Result{
			Operation: input.Operation,
			Repo:      input.Repo,
			Path:      payload.Path,
			Ref:       input.Ref,
			Data: map[string]interface{}{
				"name":         payload.Name,
				"path":         payload.Path,
				"sha":          payload.SHA,
				"size":         payload.Size,
				"type":         payload.Type,
				"download_url": payload.DownloadURL,
				"content":      content,
			},
			URL: payload.HTMLURL,
		}, nil
	case "repo_search":
		if strings.TrimSpace(input.Query) == "" {
			return nil, fmt.Errorf("query is required")
		}
		limit := input.Limit
		if limit <= 0 || limit > 10 {
			limit = 5
		}
		params := url.Values{}
		params.Set("q", input.Query)
		params.Set("per_page", fmt.Sprintf("%d", limit))
		var payload struct {
			Items []map[string]interface{} `json:"items"`
		}
		if err := s.getJSON(ctx, withQuery("/search/repositories", params), &payload); err != nil {
			return nil, err
		}
		items := make([]map[string]interface{}, 0, len(payload.Items))
		for _, item := range payload.Items {
			items = append(items, compactRepoData(item))
		}
		return &Result{
			Operation: input.Operation,
			Query:     input.Query,
			Data: map[string]interface{}{
				"total": len(items),
				"items": items,
			},
			URL: "https://github.com/search?q=" + url.QueryEscape(input.Query) + "&type=repositories",
		}, nil
	default:
		return nil, fmt.Errorf("unsupported github operation %q", input.Operation)
	}
}

func (s *Service) getJSON(ctx context.Context, path string, dst interface{}) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("build github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "goforge-tool-proxy")
	if s.token != "" {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("github request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("read github response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("github request failed: %s", strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decode github response: %w", err)
	}
	return nil
}

func withQuery(path string, params url.Values) string {
	if len(params) == 0 {
		return path
	}
	return path + "?" + params.Encode()
}

func compactRepoData(data map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"full_name":       data["full_name"],
		"description":     data["description"],
		"html_url":        data["html_url"],
		"default_branch":  data["default_branch"],
		"language":        data["language"],
		"stargazers":      data["stargazers_count"],
		"forks":           data["forks_count"],
		"open_issues":     data["open_issues_count"],
		"updated_at":      data["updated_at"],
		"pushed_at":       data["pushed_at"],
		"owner":           nestedField(data, "owner", "login"),
		"license":         nestedField(data, "license", "spdx_id"),
		"visibility":      data["visibility"],
		"topics":          data["topics"],
		"homepage":        data["homepage"],
		"archived":        data["archived"],
		"has_discussions": data["has_discussions"],
	}
}

func compactIssueData(data map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"title":      data["title"],
		"state":      data["state"],
		"html_url":   data["html_url"],
		"user":       nestedField(data, "user", "login"),
		"labels":     collectLabels(data["labels"]),
		"comments":   data["comments"],
		"created_at": data["created_at"],
		"updated_at": data["updated_at"],
		"body":       data["body"],
		"is_pull":    data["pull_request"] != nil,
	}
}

func nestedField(data map[string]interface{}, key, nested string) interface{} {
	raw, ok := data[key]
	if !ok {
		return nil
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		return nil
	}
	return m[nested]
}

func collectLabels(raw interface{}) []string {
	items, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if name, ok := m["name"].(string); ok && name != "" {
			out = append(out, name)
		}
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
