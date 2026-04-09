package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServiceRepoGet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/project" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"full_name":         "acme/project",
			"description":       "demo",
			"html_url":          "https://github.com/acme/project",
			"default_branch":    "main",
			"language":          "Go",
			"stargazers_count":  42,
			"forks_count":       7,
			"open_issues_count": 3,
			"updated_at":        "2026-04-07T00:00:00Z",
			"owner":             map[string]interface{}{"login": "acme"},
		})
	}))
	defer server.Close()

	service := NewService()
	service.baseURL = server.URL

	result, err := service.Execute(context.Background(), &Request{Operation: "repo_get", Repo: "acme/project"})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	data := result.Data.(map[string]interface{})
	if data["full_name"] != "acme/project" || data["stargazers"] != float64(42) {
		t.Fatalf("unexpected data: %#v", data)
	}
}

func TestServiceFileGetDecodesBase64(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/project/contents/README.md" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"name":         "README.md",
			"path":         "README.md",
			"html_url":     "https://github.com/acme/project/blob/main/README.md",
			"encoding":     "base64",
			"content":      "aGVsbG8gd29ybGQ=",
			"size":         11,
			"type":         "file",
			"sha":          "abc123",
			"ref":          "main",
			"download_url": "https://raw.githubusercontent.com/acme/project/main/README.md",
		})
	}))
	defer server.Close()

	service := NewService()
	service.baseURL = server.URL

	result, err := service.Execute(context.Background(), &Request{
		Operation: "file_get",
		Repo:      "acme/project",
		Path:      "README.md",
		Ref:       "main",
	})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	data := result.Data.(map[string]interface{})
	if data["content"] != "hello world" {
		t.Fatalf("decoded content = %#v", data["content"])
	}
}
