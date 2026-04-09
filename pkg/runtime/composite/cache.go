package composite

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Cache struct {
	baseDir string
}

func NewCache(baseDir string) (*Cache, error) {
	if err := os.MkdirAll(baseDir, 0700); err != nil {
		return nil, fmt.Errorf("create composite cache dir: %w", err)
	}
	return &Cache{baseDir: baseDir}, nil
}

func (c *Cache) Get(toolName, normalizedPrompt, repoFingerprint string) (*Plan, bool, error) {
	path := c.planPath(toolName, normalizedPrompt, repoFingerprint)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read cached plan: %w", err)
	}
	var plan Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, false, fmt.Errorf("decode cached plan: %w", err)
	}
	return &plan, true, nil
}

func (c *Cache) Put(plan *Plan) error {
	if plan == nil {
		return nil
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal plan: %w", err)
	}
	path := c.planPath(plan.Tool, plan.NormalizedPrompt, plan.RepoFingerprint)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return fmt.Errorf("write cached plan: %w", err)
	}
	return nil
}

func (c *Cache) planPath(toolName, normalizedPrompt, repoFingerprint string) string {
	h := sha1.Sum([]byte(strings.Join([]string{toolName, normalizedPrompt, repoFingerprint}, "\x00")))
	return filepath.Join(c.baseDir, hex.EncodeToString(h[:])+".json")
}

func RepoFingerprint(cwd string) string {
	var entries []string
	contentHashes := make(map[string]string)
	_ = filepath.Walk(cwd, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			if name == ".git" || name == "target" || name == "build" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(cwd, path)
		if err != nil {
			return nil
		}
		entries = append(entries, rel)
		if hash, err := fileContentHash(path); err == nil {
			contentHashes[rel] = hash
		}
		return nil
	})
	sort.Strings(entries)
	var b strings.Builder
	for _, rel := range entries {
		b.WriteString(rel)
		b.WriteByte('\x00')
		b.WriteString(contentHashes[rel])
		b.WriteByte('\n')
	}
	h := sha1.Sum([]byte(b.String()))
	return hex.EncodeToString(h[:])
}

func fileContentHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
