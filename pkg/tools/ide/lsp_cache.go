package ide

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

type lspStateDirs struct {
	Root       string
	CacheHome  string
	ConfigHome string
	DataHome   string
	Workspace  string
}

func defaultLSPStateBaseDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".juju", "lsp")
}

func lspStateDirectories(baseDir, projectDir, lang string) lspStateDirs {
	if baseDir == "" {
		baseDir = defaultLSPStateBaseDir()
	}
	sum := sha256.Sum256([]byte(projectDir))
	hash := hex.EncodeToString(sum[:8])
	root := filepath.Join(baseDir, lang, hash)
	return lspStateDirs{
		Root:       root,
		CacheHome:  filepath.Join(root, "cache"),
		ConfigHome: filepath.Join(root, "config"),
		DataHome:   filepath.Join(root, "data"),
		Workspace:  filepath.Join(root, "workspace"),
	}
}

func ensureLSPStateDirs(dirs lspStateDirs) error {
	for _, dir := range []string{dirs.Root, dirs.CacheHome, dirs.ConfigHome, dirs.DataHome, dirs.Workspace} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}
