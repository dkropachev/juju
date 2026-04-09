package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServiceFetch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html><head><title>Example</title></head><body><h1>Hello</h1><p>world</p></body></html>"))
	}))
	defer server.Close()

	service := NewService()
	result, err := service.Execute(context.Background(), &Request{Operation: "fetch", URL: server.URL})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Title != "Example" {
		t.Fatalf("title = %q, want Example", result.Title)
	}
	if result.Content != "Example Hello world" {
		t.Fatalf("content = %q", result.Content)
	}
}

func TestServiceSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<ol id="b_results"><li class="b_algo"><h2><a href="https://example.com/a">Alpha</a></h2><cite>https://example.com/a</cite><div class="b_caption"><p>First result</p></div></li><li class="b_algo"><h2><a href="https://example.com/b">Beta</a></h2><cite>https://example.com/b</cite><div class="b_caption"><p>Second result</p></div></li></ol>`))
	}))
	defer server.Close()

	oldURL := bingSearchURL
	bingSearchURL = server.URL
	defer func() { bingSearchURL = oldURL }()

	service := NewService()
	result, err := service.Execute(context.Background(), &Request{Operation: "search", Query: "alpha beta", Limit: 2})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if len(result.Results) != 2 {
		t.Fatalf("expected 2 results, got %#v", result.Results)
	}
	if result.Results[0].Title != "Alpha" || result.Results[0].URL != "https://example.com/a" {
		t.Fatalf("unexpected first result: %#v", result.Results[0])
	}
}

func TestServiceResearch(t *testing.T) {
	var baseURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.String(), "search"):
			_, _ = w.Write([]byte(`<ol id="b_results"><li class="b_algo"><h2><a href="` + baseURL + `/a">Alpha</a></h2><cite>` + baseURL + `/a</cite><div class="b_caption"><p>First result</p></div></li></ol>`))
		case strings.HasSuffix(r.URL.Path, "/a"):
			_, _ = w.Write([]byte("<html><body><p>Alpha research page.</p></body></html>"))
		default:
			_, _ = w.Write([]byte(""))
		}
	}))
	defer server.Close()
	baseURL = server.URL

	oldURL := bingSearchURL
	bingSearchURL = server.URL + "/search"
	defer func() { bingSearchURL = oldURL }()

	service := NewService()
	result, err := service.Execute(context.Background(), &Request{Operation: "research", Goal: "alpha", Limit: 1})
	if err != nil {
		t.Fatalf("Execute error: %v", err)
	}
	if result.Research == nil || result.Research.Iterations != 1 || len(result.Research.Sources) != 1 {
		t.Fatalf("unexpected research result: %#v", result)
	}
}
