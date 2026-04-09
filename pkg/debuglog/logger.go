package debuglog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Logger struct {
	mu   sync.Mutex
	file *os.File
	path string
	mask func(string) string
}

type entry struct {
	Timestamp string      `json:"ts"`
	Kind      string      `json:"kind"`
	Data      interface{} `json:"data,omitempty"`
}

func Open(path string, mask func(string) string) (*Logger, error) {
	if path == "" {
		return nil, nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve debug log path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, fmt.Errorf("create debug log dir: %w", err)
	}
	file, err := os.Create(absPath)
	if err != nil {
		return nil, fmt.Errorf("create debug log: %w", err)
	}
	return &Logger{
		file: file,
		path: absPath,
		mask: mask,
	}, nil
}

func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func (l *Logger) Log(kind string, data interface{}) {
	if l == nil || l.file == nil {
		return
	}
	raw, err := json.Marshal(entry{
		Timestamp: time.Now().Format(time.RFC3339Nano),
		Kind:      kind,
		Data:      data,
	})
	if err != nil {
		raw = []byte(fmt.Sprintf(`{"ts":%q,"kind":"debuglog_error","data":{"error":%q}}`, time.Now().Format(time.RFC3339Nano), err.Error()))
	}
	if l.mask != nil {
		raw = []byte(l.mask(string(raw)))
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.file.Write(append(raw, '\n'))
}

func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.file.Close()
	l.file = nil
	return err
}
