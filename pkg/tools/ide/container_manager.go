package ide

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const dockerCommandTimeout = 15 * time.Second

// ContainerManager manages Docker containers for LSP servers.
// One container per (language, project root). Each juju connection
// spawns a new LSP server process inside the container via `docker exec`,
// sharing the container's filesystem cache (dependency indexes etc).
type ContainerManager struct {
	mu          sync.Mutex
	containers  map[string]*ContainerInfo // key: containerName
	idleTimeout time.Duration
	stateDir    string
}

// ContainerInfo tracks a running LSP container.
type ContainerInfo struct {
	Name        string    `json:"name"`
	Language    string    `json:"language"`
	ProjectDir  string    `json:"project_dir"`
	Image       string    `json:"image"`
	CreatedAt   time.Time `json:"created_at"`
	LastUsed    time.Time `json:"last_used"`
	ActiveConns int       `json:"active_connections"`
}

// lspContainerImage maps languages to their lspcontainers Docker images.
var lspContainerImage = map[string]string{
	"go":         "lspcontainers/gopls:latest",
	"rust":       "lspcontainers/rust-analyzer:latest",
	"typescript": "lspcontainers/typescript-language-server:latest",
	"javascript": "lspcontainers/typescript-language-server:latest",
	"python":     "lspcontainers/pyright-langserver:latest",
	"csharp":     "lspcontainers/omnisharp:latest",
	"lua":        "lspcontainers/lua-language-server:latest",
}

// lspContainerEntrypoint defines how to start the LSP inside the container.
// This is used with `docker exec` to spawn a new session.
var lspContainerEntrypoint = map[string][]string{
	"go":         {"gopls", "serve"},
	"rust":       {"rust-analyzer"},
	"typescript": {"typescript-language-server", "--stdio"},
	"javascript": {"typescript-language-server", "--stdio"},
	"python":     {"pyright-langserver", "--stdio"},
	"csharp":     {"OmniSharp", "--languageserver"},
	"lua":        {"lua-language-server"},
}

// NewContainerManager creates a container manager.
func NewContainerManager(stateDir string, idleTimeout time.Duration) *ContainerManager {
	if idleTimeout == 0 {
		idleTimeout = 10 * time.Minute
	}
	if stateDir == "" {
		stateDir = defaultLSPStateBaseDir()
	}
	return &ContainerManager{
		containers:  make(map[string]*ContainerInfo),
		idleTimeout: idleTimeout,
		stateDir:    stateDir,
	}
}

// GetContainerImage returns the Docker image for a language, or empty if unsupported.
func GetContainerImage(lang string) string {
	return lspContainerImage[lang]
}

// HasContainerSupport checks if a language has an lspcontainers image.
func HasContainerSupport(lang string) bool {
	_, ok := lspContainerImage[lang]
	return ok
}

// containerName generates a deterministic container name from language + project dir.
func containerName(lang, projectDir string) string {
	h := sha256.Sum256([]byte(projectDir))
	return fmt.Sprintf("juju-lsp-%s-%x", lang, h[:4])
}

// EnsureContainer starts or reuses a container for the given language and project.
// Returns the container name.
func (cm *ContainerManager) EnsureContainer(lang, projectDir string) (string, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	image := lspContainerImage[lang]
	if image == "" {
		return "", fmt.Errorf("no container image for language %q", lang)
	}

	name := containerName(lang, projectDir)

	// Check if container is already running
	if info, ok := cm.containers[name]; ok {
		if isContainerRunning(name) {
			info.LastUsed = time.Now()
			info.ActiveConns++
			return name, nil
		}
		// Container died — remove tracking
		delete(cm.containers, name)
	}

	// Check if container exists but is stopped
	if isContainerRunning(name) {
		cm.containers[name] = &ContainerInfo{
			Name:        name,
			Language:    lang,
			ProjectDir:  projectDir,
			Image:       image,
			CreatedAt:   time.Now(),
			LastUsed:    time.Now(),
			ActiveConns: 1,
		}
		return name, nil
	}

	// Remove any stopped container with the same name.
	_, _ = runDockerCommand(dockerCommandTimeout, "rm", "-f", name)

	// Start new container
	// The container runs as a long-lived daemon with the project mounted.
	// LSP sessions are started inside it via `docker exec`.
	env, cacheMount, err := containerLSPEnv(cm.stateDir, projectDir, lang)
	if err != nil {
		return "", fmt.Errorf("prepare lsp cache dirs: %w", err)
	}
	args := []string{
		"run", "-d",
		"--name", name,
		"--volume", projectDir + ":/workspace",
		"--volume", cacheMount + ":/juju-cache",
		"--workdir", "/workspace",
		// Keep container alive - just sleep
		"--entrypoint", "sleep",
	}
	for _, item := range env {
		args = append(args, "--env", item)
	}
	args = append(args, image, "infinity")

	output, err := runDockerCommand(dockerCommandTimeout, args...)
	if err != nil {
		return "", fmt.Errorf("docker run: %s: %w", strings.TrimSpace(output), err)
	}

	cm.containers[name] = &ContainerInfo{
		Name:        name,
		Language:    lang,
		ProjectDir:  projectDir,
		Image:       image,
		CreatedAt:   time.Now(),
		LastUsed:    time.Now(),
		ActiveConns: 1,
	}

	return name, nil
}

// NewContainerLSPClient creates an LSP client that runs inside a Docker container
// via `docker exec`. This spawns a new LSP server process in the container.
func (cm *ContainerManager) NewContainerLSPClient(containerName, lang string) (*lspClient, error) {
	entrypoint := lspContainerEntrypoint[lang]
	if len(entrypoint) == 0 {
		return nil, fmt.Errorf("no entrypoint for language %q", lang)
	}

	// docker exec -i <container> <lsp-command> <args...>
	args := []string{"exec", "-i", containerName}
	for _, item := range []string{
		"XDG_CACHE_HOME=/juju-cache/cache",
		"XDG_CONFIG_HOME=/juju-cache/config",
		"XDG_DATA_HOME=/juju-cache/data",
	} {
		args = append(args, "-e", item)
	}
	if home, _ := os.UserHomeDir(); home != "" {
		args = append(args, "-e", "HOME="+home)
	}
	args = append(args, entrypoint...)

	return newLSPClient("docker", args...)
}

// ReleaseConnection decrements the active connection count.
// If the container has no active connections and the idle timeout
// is reached, it will be stopped.
func (cm *ContainerManager) ReleaseConnection(name string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if info, ok := cm.containers[name]; ok {
		info.ActiveConns--
		if info.ActiveConns < 0 {
			info.ActiveConns = 0
		}
		info.LastUsed = time.Now()
	}
}

// StopIdleContainers stops containers that have been idle too long.
func (cm *ContainerManager) StopIdleContainers() {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	now := time.Now()
	for name, info := range cm.containers {
		if info.ActiveConns == 0 && now.Sub(info.LastUsed) > cm.idleTimeout {
			_ = forceRemoveContainer(name)
			delete(cm.containers, name)
		}
	}
}

// StopAll stops and removes all managed containers.
func (cm *ContainerManager) StopAll() {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	for name := range cm.containers {
		_ = forceRemoveContainer(name)
	}
	cm.containers = make(map[string]*ContainerInfo)
}

// ListContainers returns info about all managed containers.
func (cm *ContainerManager) ListContainers() []ContainerInfo {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	var infos []ContainerInfo
	for _, info := range cm.containers {
		infos = append(infos, *info)
	}
	return infos
}

// isDockerAvailable checks if docker is on PATH and responding.
func isDockerAvailable() bool {
	_, err := runDockerCommand(5*time.Second, "info")
	return err == nil
}

// isContainerRunning checks if a named container is currently running.
func isContainerRunning(name string) bool {
	output, err := runDockerCommand(5*time.Second, "inspect", "-f", "{{.State.Running}}", name)
	if err != nil {
		return false
	}
	return strings.TrimSpace(output) == "true"
}

func forceRemoveContainer(name string) error {
	_, err := runDockerCommand(dockerCommandTimeout, "rm", "-f", name)
	return err
}

func runDockerCommand(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", args...)
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return string(output), fmt.Errorf("docker %s timed out after %s", strings.Join(args, " "), timeout)
	}
	if err != nil {
		return string(output), err
	}
	return string(output), nil
}
