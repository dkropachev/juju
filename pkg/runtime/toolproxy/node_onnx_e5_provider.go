package toolproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

const defaultE5ONNXRepo = "Xenova/e5-base-v2"
const defaultE5ModelID = "intfloat/e5-base-v2"

type NodeOnnxE5Config struct {
	NodeBinary string
	NPMBinary  string
	ModelID    string
	ModelRepo  string
	CacheDir   string
}

type NodeOnnxE5Provider struct {
	nodeBinary string
	npmBinary  string
	modelID    string
	modelRepo  string
	cacheDir   string

	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
}

type nodeWorkerRequest struct {
	Mode  string   `json:"mode"`
	Texts []string `json:"texts"`
}

type nodeWorkerResponse struct {
	Ready     bool        `json:"ready,omitempty"`
	Model     string      `json:"model,omitempty"`
	Repo      string      `json:"repo,omitempty"`
	Dimension int         `json:"dimension,omitempty"`
	Vectors   [][]float32 `json:"vectors,omitempty"`
	Error     string      `json:"error,omitempty"`
}

func NewNodeOnnxE5Provider(cfg NodeOnnxE5Config) *NodeOnnxE5Provider {
	nodeBinary := strings.TrimSpace(cfg.NodeBinary)
	if nodeBinary == "" {
		nodeBinary = "node"
	}
	npmBinary := strings.TrimSpace(cfg.NPMBinary)
	if npmBinary == "" {
		npmBinary = "npm"
	}
	modelID := strings.TrimSpace(cfg.ModelID)
	if modelID == "" {
		modelID = defaultE5ModelID
	}
	modelRepo := strings.TrimSpace(cfg.ModelRepo)
	if modelRepo == "" {
		modelRepo = defaultE5ONNXRepo
	}
	cacheDir := strings.TrimSpace(cfg.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "toolproxy-onnx")
	}

	return &NodeOnnxE5Provider{
		nodeBinary: nodeBinary,
		npmBinary:  npmBinary,
		modelID:    modelID,
		modelRepo:  modelRepo,
		cacheDir:   cacheDir,
	}
}

func (p *NodeOnnxE5Provider) ModelID() string {
	return p.modelID
}

func (p *NodeOnnxE5Provider) EmbeddingStatus() EmbeddingStatus {
	return EmbeddingStatus{
		Implementation: "node-onnx",
		ModelID:        p.modelID,
		ModelRepo:      p.modelRepo,
		CacheDir:       p.cacheDir,
	}
}

func (p *NodeOnnxE5Provider) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	return p.embed(ctx, "document", texts)
}

func (p *NodeOnnxE5Provider) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	vectors, err := p.embed(ctx, "query", []string{text})
	if err != nil {
		return nil, err
	}
	if len(vectors) != 1 {
		return nil, fmt.Errorf("expected one query vector, got %d", len(vectors))
	}
	return vectors[0], nil
}

func (p *NodeOnnxE5Provider) embed(ctx context.Context, mode string, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ensureStarted(ctx); err != nil {
		return nil, err
	}

	req := nodeWorkerRequest{
		Mode:  mode,
		Texts: texts,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal node embedding request: %w", err)
	}
	if _, err := io.WriteString(p.stdin, string(data)+"\n"); err != nil {
		p.resetLocked()
		return nil, fmt.Errorf("write node embedding request: %w", err)
	}
	line, err := p.stdout.ReadString('\n')
	if err != nil {
		p.resetLocked()
		return nil, fmt.Errorf("read node embedding response: %w", err)
	}
	var resp nodeWorkerResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); err != nil {
		p.resetLocked()
		return nil, fmt.Errorf("decode node embedding response: %w", err)
	}
	if resp.Error != "" {
		return nil, fmt.Errorf("%s", resp.Error)
	}
	return resp.Vectors, nil
}

func (p *NodeOnnxE5Provider) ensureStarted(ctx context.Context) error {
	if p.cmd != nil {
		return nil
	}
	if err := p.ensureWorkerDir(); err != nil {
		return err
	}
	if err := p.ensureNodeDeps(ctx); err != nil {
		return err
	}

	workerPath := filepath.Join(p.cacheDir, "worker.mjs")
	cmd := exec.CommandContext(ctx, p.nodeBinary, workerPath)
	cmd.Dir = p.cacheDir
	cmd.Env = append(os.Environ(),
		"TOOLPROXY_ONNX_MODEL_REPO="+p.modelRepo,
		"TOOLPROXY_ONNX_CACHE_DIR="+filepath.Join(p.cacheDir, "hf-cache"),
	)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("create node stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create node stdout: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("create node stderr: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start node onnx embedder: %w", err)
	}

	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil {
		errText, _ := io.ReadAll(stderr)
		_ = cmd.Wait()
		return fmt.Errorf("node onnx embedder failed to initialize: %v: %s", err, strings.TrimSpace(string(errText)))
	}
	var resp nodeWorkerResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); err != nil {
		errText, _ := io.ReadAll(stderr)
		_ = cmd.Wait()
		return fmt.Errorf("decode node onnx init response: %v: %s", err, strings.TrimSpace(string(errText)))
	}
	if resp.Error != "" {
		errText, _ := io.ReadAll(stderr)
		_ = cmd.Wait()
		if strings.TrimSpace(string(errText)) != "" {
			return fmt.Errorf("%s: %s", resp.Error, strings.TrimSpace(string(errText)))
		}
		return fmt.Errorf("%s", resp.Error)
	}

	p.cmd = cmd
	p.stdin = stdin
	p.stdout = reader
	return nil
}

func (p *NodeOnnxE5Provider) ensureWorkerDir() error {
	if err := os.MkdirAll(p.cacheDir, 0o700); err != nil {
		return fmt.Errorf("create onnx worker dir: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(p.cacheDir, "hf-cache"), 0o700); err != nil {
		return fmt.Errorf("create onnx cache dir: %w", err)
	}
	packageJSON := `{"name":"toolproxy-onnx-worker","private":true,"type":"module"}`
	if err := os.WriteFile(filepath.Join(p.cacheDir, "package.json"), []byte(packageJSON), 0o600); err != nil {
		return fmt.Errorf("write onnx worker package.json: %w", err)
	}
	if err := os.WriteFile(filepath.Join(p.cacheDir, "worker.mjs"), []byte(nodeOnnxWorkerScript), 0o700); err != nil {
		return fmt.Errorf("write onnx worker script: %w", err)
	}
	return nil
}

func (p *NodeOnnxE5Provider) ensureNodeDeps(ctx context.Context) error {
	packagePath := filepath.Join(p.cacheDir, "node_modules", "@huggingface", "transformers", "package.json")
	if _, err := os.Stat(packagePath); err == nil {
		return nil
	}

	cmd := exec.CommandContext(ctx, p.npmBinary, "install", "--silent", "--no-fund", "--no-audit", "@huggingface/transformers")
	cmd.Dir = p.cacheDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("install @huggingface/transformers: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (p *NodeOnnxE5Provider) resetLocked() {
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_, _ = p.cmd.Process.Wait()
	}
	p.cmd = nil
	p.stdin = nil
	p.stdout = nil
}

const nodeOnnxWorkerScript = `
import { pipeline, env } from '@huggingface/transformers';

env.useBrowserCache = false;
env.allowLocalModels = true;
env.cacheDir = process.env.TOOLPROXY_ONNX_CACHE_DIR;

const modelRepo = process.env.TOOLPROXY_ONNX_MODEL_REPO || 'Xenova/e5-base-v2';

let extractor;
let dimension = 0;

function encodeTexts(mode, texts) {
  const prefix = mode === 'query' ? 'query: ' : 'passage: ';
  return texts.map(text => prefix + text);
}

function tensorToVectors(output) {
  if (typeof output.tolist === 'function') {
    return output.tolist();
  }
  if (Array.isArray(output)) {
    return output.map(item => Array.from(item.data ?? item));
  }
  if (output && output.data && output.dims && output.dims.length === 2) {
    const [batch, dim] = output.dims;
    const vectors = [];
    for (let i = 0; i < batch; i++) {
      const start = i * dim;
      vectors.push(Array.from(output.data.slice(start, start + dim)));
    }
    return vectors;
  }
  if (output && output.data) {
    return [Array.from(output.data)];
  }
  throw new Error('Unexpected embedding output format');
}

try {
  extractor = await pipeline('feature-extraction', modelRepo, { dtype: 'fp32' });
  const warmup = await extractor(['passage: warmup'], { pooling: 'mean', normalize: true });
  const vectors = tensorToVectors(warmup);
  dimension = vectors[0]?.length || 0;
  process.stdout.write(JSON.stringify({ ready: true, model: modelRepo, repo: modelRepo, dimension }) + '\n');
  process.stdout.flush?.();
} catch (err) {
  process.stdout.write(JSON.stringify({ error: String(err?.message || err) }) + '\n');
  process.stdout.flush?.();
  process.exit(0);
}

let buffer = '';
process.stdin.setEncoding('utf8');
process.stdin.on('data', async (chunk) => {
  buffer += chunk;
  const parts = buffer.split('\n');
  buffer = parts.pop();
  for (const raw of parts) {
    const line = raw.trim();
    if (!line) continue;
    try {
      const req = JSON.parse(line);
      const texts = encodeTexts(req.mode || 'document', req.texts || []);
      const output = await extractor(texts, { pooling: 'mean', normalize: true });
      const vectors = tensorToVectors(output);
      process.stdout.write(JSON.stringify({ vectors }) + '\n');
    } catch (err) {
      process.stdout.write(JSON.stringify({ error: String(err?.message || err) }) + '\n');
    }
  }
});
`
