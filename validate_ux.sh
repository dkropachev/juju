#!/usr/bin/env bash
# validate_ux.sh - Validates that juju produces the same UI output as juju
#
# Runs both juju and juju against the same mock LLM server and compares:
# - Terminal output (status lines, tool titles, response text, formatting)
# - API request format (messages, tools, headers, streaming config)
# - First-launch behavior (provider/model selection)
#
# Usage:
#   ./validate_ux.sh [--mode behavior|compare|all] ./juju [juju]
#
# Modes:
#   behavior  - Run only juju self-tests (no juju binary needed)
#   compare   - Run only juju-vs-juju comparison tests (requires juju)
#   all       - Run both (default)
#
# Requirements:
#   - juju binary (first positional arg or ./juju)
#   - juju binary (second positional arg or 'juju' in PATH; compare tests skip if absent)
#   - python3 for JSON comparison
#   - go toolchain for building mock server

set -uo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
DIM='\033[2m'
RESET='\033[0m'

PASS_COUNT=0
FAIL_COUNT=0
WARN_COUNT=0

pass() { PASS_COUNT=$((PASS_COUNT+1)); echo -e "  ${GREEN}PASS${RESET} $1"; }
fail() { FAIL_COUNT=$((FAIL_COUNT+1)); echo -e "  ${RED}FAIL${RESET} $1"; }
warn() { WARN_COUNT=$((WARN_COUNT+1)); echo -e "  ${YELLOW}WARN${RESET} $1"; }
section() { echo -e "\n${BOLD}${CYAN}=== $1 ===${RESET}"; }

# ---- Parse --mode flag ----

TEST_MODE="all"
while [[ $# -gt 0 ]]; do
    case "$1" in
        --mode)   TEST_MODE="$2"; shift 2 ;;
        --mode=*) TEST_MODE="${1#--mode=}"; shift ;;
        *)        break ;;
    esac
done

case "$TEST_MODE" in
    behavior|compare|all) ;;
    *) echo "Invalid mode: $TEST_MODE (use: behavior, compare, all)"; exit 1 ;;
esac

RUN_BEHAVIOR=false
RUN_COMPARE=false
case "$TEST_MODE" in
    behavior) RUN_BEHAVIOR=true ;;
    compare)  RUN_COMPARE=true ;;
    all)      RUN_BEHAVIOR=true; RUN_COMPARE=true ;;
esac

# ---- Configuration ----

JUJU="${1:-./juju}"
JUJU="${2:-juju}"
TEST_DIR=$(mktemp -d /tmp/juju-ux-test-XXXXXX)
MOCK_PORT_JUJU=18210
MOCK_PORT_JUJU=18211
MOCK_PID=""

JUJU=$(realpath "$JUJU")

# Enable fast retry mode for all juju test invocations
export JUJU_FAST_RETRY=1

# Create isolated HOME for test sessions (prevents polluting real ~/.juju/sessions)
UX_TEST_HOME=$(mktemp -d /tmp/juju-ux-home-sessions-XXXXXX)
mkdir -p "$UX_TEST_HOME/.juju"

cleanup() {
    pkill -f "ux_mock_server" 2>/dev/null || true
    pkill -f "agent_mock_server" 2>/dev/null || true
    rm -rf "$UX_TEST_HOME"
    echo -e "\n${DIM}Test artifacts in: $TEST_DIR${RESET}"
}
trap cleanup EXIT

# Poll until a TCP port is accepting connections (replaces sleep after server start)
wait_for_port() {
    local port=$1 max_ms=${2:-2000} elapsed=0
    while ! bash -c "echo >/dev/tcp/localhost/$port" 2>/dev/null; do
        sleep 0.01
        elapsed=$((elapsed + 10))
        if [[ $elapsed -ge $max_ms ]]; then
            echo "WARN: port $port not ready after ${max_ms}ms" >&2
            return 1
        fi
    done
}

# Poll until a file exists and is non-empty
wait_for_file() {
    local path=$1 max_ms=${2:-2000} elapsed=0
    while [[ ! -s "$path" ]]; do
        sleep 0.01
        elapsed=$((elapsed + 10))
        if [[ $elapsed -ge $max_ms ]]; then
            return 1
        fi
    done
}

# ---- Check prerequisites ----

echo -e "${BOLD}Juju UX Validation Script${RESET}"
echo -e "${DIM}Comparing juju UI output against juju${RESET}"

if ! command -v "$JUJU" &>/dev/null; then
    echo -e "${YELLOW}juju binary not found; only juju self-tests will run.${RESET}"
    HAS_JUJU=false
else
    HAS_JUJU=true
fi

if [[ ! -x "$JUJU" ]]; then
    echo "juju not found at $JUJU — building..."
    go build -o "$JUJU" ./cmd/juju || { echo "Build failed"; exit 1; }
fi

# ---- Create test project ----

echo "Setting up test project in $TEST_DIR ..."
cat > "$TEST_DIR/main.go" << 'EOF'
package main

import "fmt"

func main() {
    fmt.Println("Hello, world!")
}
EOF
cat > "$TEST_DIR/go.mod" << 'EOF'
module example.com/sample
go 1.21
EOF
(cd "$TEST_DIR" && git init -q && git add -A && git commit -q -m "init") 2>/dev/null || true

# ---- Build mock server ----

echo "Building mock server..."
cat > "$TEST_DIR/ux_mock_server.go" << 'GOEOF'
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	mu         sync.Mutex
	requestNum int
	logDir     string
	callerTag  string
	testDir    string
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "Usage: ux_mock_server <port> <tag>\n")
		os.Exit(1)
	}
	port := os.Args[1]
	callerTag = os.Args[2]
	logDir = os.Getenv("LOG_DIR")
	if logDir == "" {
		logDir = "/tmp"
	}
	testDir = os.Getenv("TEST_DIR")
	if testDir == "" {
		testDir = logDir
	}

	http.HandleFunc("/v1/chat/completions", handleChat)
	http.HandleFunc("/v1/models", handleModels)
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		log.Printf("[%s] %s %s", callerTag, r.Method, r.URL.Path)
		w.WriteHeader(404)
	})

	log.Printf("Mock server on :%s for %s (log=%s test=%s)\n", port, callerTag, logDir, testDir)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}

func handleModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"object":"list","data":[{"id":"mock-model","object":"model","owned_by":"mock"}]}`)
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	requestNum++
	num := requestNum
	mu.Unlock()

	body, _ := io.ReadAll(r.Body)
	defer r.Body.Close()

	// Log request body and headers
	os.WriteFile(fmt.Sprintf("%s/request-%d-%s.json", logDir, num, callerTag), body, 0644)
	headers := make(map[string]string)
	for k := range r.Header {
		headers[k] = r.Header.Get(k)
	}
	hJSON, _ := json.MarshalIndent(headers, "", "  ")
	os.WriteFile(fmt.Sprintf("%s/headers-%d-%s.json", logDir, num, callerTag), hJSON, 0644)

	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Tools []interface{} `json:"tools"`
	}
	json.Unmarshal(body, &req)

	// Detect: is this a title-generation request (no tools, system prompt mentions "Title Generator")?
	isTitle := len(req.Tools) == 0
	for _, msg := range req.Messages {
		if msg.Role == "system" && strings.Contains(msg.Content, "Title Generator") {
			isTitle = true
			break
		}
	}

	// Detect: does this request contain tool results?
	hasToolResults := false
	for _, msg := range req.Messages {
		if msg.Role == "tool" {
			hasToolResults = true
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)

	if isTitle {
		// Title generation: return a short title
		sendTextResponse(w, flusher, "Explain main.go")
	} else if hasToolResults {
		// After tool call: return text answer
		sendTextResponse(w, flusher, "This is a simple Go program that prints Hello to the console.")
	} else {
		// First turn: call the read tool
		filePath := testDir + "/main.go"
		events := []string{
			`{"id":"cmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_abc123","type":"function","function":{"name":"read","arguments":""}}]},"finish_reason":null}]}`,
			fmt.Sprintf(`{"id":"cmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":\"%s\"}"}}]},"finish_reason":null}]}`, filePath),
			`{"id":"cmpl-1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"id":"cmpl-1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}`,
		}
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e)
			flusher.Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}
	fmt.Fprintf(w, "data: [DONE]\n\n")
	flusher.Flush()
}

func sendTextResponse(w http.ResponseWriter, flusher http.Flusher, text string) {
	words := strings.Fields(text)
	for _, word := range words {
		fmt.Fprintf(w, "data: {\"id\":\"cmpl-2\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"%s \"},\"finish_reason\":null}]}\n\n", word)
		flusher.Flush()
		time.Sleep(5 * time.Millisecond)
	}
	fmt.Fprintf(w, "data: {\"id\":\"cmpl-2\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
	flusher.Flush()
	fmt.Fprintf(w, "data: {\"id\":\"cmpl-2\",\"object\":\"chat.completion.chunk\",\"choices\":[],\"usage\":{\"prompt_tokens\":200,\"completion_tokens\":15,\"total_tokens\":215}}\n\n")
	flusher.Flush()
}
GOEOF

(cd "$TEST_DIR" && go build -o ux_mock_server ux_mock_server.go) || { echo "Mock server build failed"; exit 1; }

# ---- Helper: normalize output for comparison ----
# Strips ANSI codes, normalizes timestamps [HH:MM:SS], UUIDs, and paths
normalize() {
    python3 << 'PYEOF' - "$1"
import re, sys

text = open(sys.argv[1]).read()

# Strip ANSI escape codes
text = re.sub(r'\x1b\[[0-9;?]*[a-zA-Z]', '', text)

# Remove carriage returns
text = text.replace('\r', '')

# Normalize timestamps [HH:MM:SS]
text = re.sub(r'\[\d{2}:\d{2}:\d{2}\]', '[TS]', text)

# Normalize UUIDs
text = re.sub(r'[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}', '<UUID>', text)

# Normalize conversation IDs that may appear differently
text = re.sub(r'conv_[a-zA-Z0-9]+', '<CONV>', text)

# Print non-empty lines
for line in text.split('\n'):
    stripped = line.strip()
    if stripped:
        print(stripped)
PYEOF
}

# ---- Run juju single-shot (shared by sections 1 and 2) ----

rm -f "$TEST_DIR"/request-*-juju.json "$TEST_DIR"/headers-*-juju.json
LOG_DIR="$TEST_DIR" TEST_DIR="$TEST_DIR" "$TEST_DIR/ux_mock_server" "$MOCK_PORT_JUJU" juju \
    &>"$TEST_DIR/mock-juju.log" &
MOCK_PID=$!
wait_for_port "$MOCK_PORT_JUJU"

cd "$TEST_DIR"
NO_COLOR=1 TERM=dumb HOME="$UX_TEST_HOME" \
timeout 15 "$JUJU" -api-key test-key -base-url "http://localhost:$MOCK_PORT_JUJU/v1" \
    -model mock-model -p "what does main.go do" \
    > "$TEST_DIR/juju-stdout.txt" 2>"$TEST_DIR/juju-stderr.txt" || true
cd - >/dev/null

kill $MOCK_PID 2>/dev/null; wait $MOCK_PID 2>/dev/null; MOCK_PID=""

normalize "$TEST_DIR/juju-stdout.txt" > "$TEST_DIR/juju-normalized.txt"


run_section_1() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "1. Single-Shot Output Comparison (juju)"
# ============================================================

echo -e "  ${DIM}juju output (normalized):${RESET}"
while IFS= read -r line; do
    echo -e "    ${DIM}$line${RESET}"
done < "$TEST_DIR/juju-normalized.txt"

# Check juju has the expected key lines
if grep -q "Initialize" "$TEST_DIR/juju-normalized.txt"; then
    pass "juju shows Initialize line"
else
    fail "juju missing Initialize line"
fi

if grep -q "Read main.go" "$TEST_DIR/juju-normalized.txt"; then
    pass "juju shows 'Read main.go' tool call"
else
    fail "juju missing 'Read main.go' tool call"
fi

if grep -q "simple Go program\|prints Hello" "$TEST_DIR/juju-normalized.txt"; then
    pass "juju shows LLM response text"
else
    fail "juju missing LLM response text"
fi

if grep -q "Finished" "$TEST_DIR/juju-normalized.txt"; then
    pass "juju shows Finished line"
else
    fail "juju missing Finished line"
fi

# Check line format: ● [TS] Title Subtitle
if grep -qP '^\S+\s+\[TS\]\s+Initialize' "$TEST_DIR/juju-normalized.txt"; then
    pass "juju Initialize line has correct format: bullet [TS] Initialize <UUID>"
else
    fail "juju Initialize line format incorrect"
fi

if grep -qP '^\S+\s+\[TS\]\s+Read\s+main\.go' "$TEST_DIR/juju-normalized.txt"; then
    pass "juju tool call line has correct format: bullet [TS] Read main.go"
else
    fail "juju tool call line format incorrect"
fi

if grep -qP '^\S+\s+\[TS\]\s+Finished' "$TEST_DIR/juju-normalized.txt"; then
    pass "juju Finished line has correct format: bullet [TS] Finished <UUID>"
else
    fail "juju Finished line format incorrect"
fi

# Banner should NOT appear in single-shot mode
if grep -q "_____" "$TEST_DIR/juju-stdout.txt"; then
    fail "juju shows banner in single-shot mode"
else
    pass "juju hides banner in single-shot mode"
fi

}

run_section_2() {
  local _mode_var=$RUN_COMPARE
  if ! $_mode_var; then return 0; fi
# ============================================================
section "2. Single-Shot Output Comparison (juju vs juju)"
# ============================================================

if $HAS_JUJU; then
    # Set up juju home with openai_compatible provider pointing to mock
    # Juju v2.x stores config in ~/juju/.juju.toml and ~/juju/.credentials.json
    JUJU_HOME=$(mktemp -d /tmp/juju-ux-home-XXXXXX)
    mkdir -p "$JUJU_HOME/juju"
    cat > "$JUJU_HOME/juju/.credentials.json" << EOF
[{"id":"openai_compatible","auth_details":{"ApiKey":"test-key"},"url_params":{"OPENAI_URL":"http://localhost:$MOCK_PORT_JUJU/v1"}}]
EOF
    cat > "$JUJU_HOME/juju/.juju.toml" << 'EOF'
[session]
provider_id = "openai_compatible"
model_id = "mock-model"
EOF

    # Start mock for juju
    rm -f "$TEST_DIR"/request-*-juju.json "$TEST_DIR"/headers-*-juju.json
    LOG_DIR="$TEST_DIR" TEST_DIR="$TEST_DIR" "$TEST_DIR/ux_mock_server" "$MOCK_PORT_JUJU" juju \
        &>"$TEST_DIR/mock-juju.log" &
    MOCK_PID=$!
    wait_for_port "$MOCK_PORT_JUJU"

    # Run juju (with timeout to prevent hangs)
    timeout 10 env HOME="$JUJU_HOME" NO_COLOR=1 TERM=dumb \
    juju -p "what does main.go do" -C "$TEST_DIR" \
        > "$TEST_DIR/juju-stdout.txt" 2>"$TEST_DIR/juju-stderr.txt" || true

    kill $MOCK_PID 2>/dev/null; wait $MOCK_PID 2>/dev/null; MOCK_PID=""
    rm -rf "$JUJU_HOME"

    # Normalize juju output
    normalize "$TEST_DIR/juju-stdout.txt" > "$TEST_DIR/juju-normalized.txt"

    echo -e "  ${DIM}juju output (normalized):${RESET}"
    while IFS= read -r line; do
        echo -e "    ${DIM}$line${RESET}"
    done < "$TEST_DIR/juju-normalized.txt"

    # Filter out juju-specific lines (migration warnings, conversation title, env var warnings)
    grep -v -i "WARNING\|Migrat\|title\|deprecated" "$TEST_DIR/juju-normalized.txt" > "$TEST_DIR/juju-core.txt" 2>/dev/null || true
    cp "$TEST_DIR/juju-normalized.txt" "$TEST_DIR/juju-core.txt"

    echo -e "\n  ${DIM}Filtered juju output:${RESET}"
    while IFS= read -r line; do
        echo -e "    ${DIM}$line${RESET}"
    done < "$TEST_DIR/juju-core.txt"

    # Compare line-by-line
    python3 << 'PYEOF' - "$TEST_DIR"
import sys, os

test_dir = sys.argv[1]

def load_lines(path):
    if not os.path.exists(path):
        return []
    with open(path) as f:
        return [l.strip() for l in f if l.strip()]

juju = load_lines(os.path.join(test_dir, "juju-core.txt"))
juju = load_lines(os.path.join(test_dir, "juju-core.txt"))

results = []

def check(ok, msg):
    results.append((ok, msg))

# Both should have Initialize, tool call, text, Finished
juju_has_init = any("Initialize" in l for l in juju)
juju_has_init = any("Initialize" in l for l in juju)
check(juju_has_init == juju_has_init,
      f"Both have Initialize line (juju={juju_has_init}, juju={juju_has_init})")

juju_has_read = any("Read" in l and "main.go" in l for l in juju)
juju_has_read = any("Read" in l and "main.go" in l for l in juju)
check(juju_has_read == juju_has_read,
      f"Both show 'Read main.go' (juju={juju_has_read}, juju={juju_has_read})")

juju_has_text = any("simple" in l.lower() or "hello" in l.lower() for l in juju)
juju_has_text = any("simple" in l.lower() or "hello" in l.lower() for l in juju)
check(juju_has_text == juju_has_text,
      f"Both show response text (juju={juju_has_text}, juju={juju_has_text})")

juju_has_finished = any("Finished" in l for l in juju)
juju_has_finished = any("Finished" in l for l in juju)
check(juju_has_finished == juju_has_finished,
      f"Both have Finished line (juju={juju_has_finished}, juju={juju_has_finished})")

# Check that the line formats match
# Both should have lines like: [bullet] [TS] Initialize <UUID>
import re
def extract_structure(lines):
    """Extract semantic structure: list of (type, args) tuples"""
    structs = []
    for line in lines:
        if "Initialize" in line:
            structs.append(("init", ""))
        elif re.search(r'Read\s+main\.go', line):
            structs.append(("tool", "Read main.go"))
        elif "Finished" in line:
            structs.append(("finished", ""))
        elif re.search(r'simple|Hello|console|program', line, re.I):
            structs.append(("text", "response"))
    return structs

juju_struct = extract_structure(juju)
juju_struct = extract_structure(juju)
check(juju_struct == juju_struct,
      f"Output structure matches (juju={juju_struct}, juju={juju_struct})")

# Print results
for ok, msg in results:
    if ok:
        print(f"  \033[0;32mPASS\033[0m {msg}")
    else:
        print(f"  \033[0;31mFAIL\033[0m {msg}")

passed = sum(1 for ok, _ in results if ok)
failed = sum(1 for ok, _ in results if not ok)
with open(os.path.join(test_dir, "compare-results.txt"), "w") as f:
    f.write(f"{passed}\n{failed}\n")
PYEOF

    if [[ -f "$TEST_DIR/compare-results.txt" ]]; then
        C_PASS=$(sed -n '1p' "$TEST_DIR/compare-results.txt")
        C_FAIL=$(sed -n '2p' "$TEST_DIR/compare-results.txt")
        PASS_COUNT=$((PASS_COUNT + C_PASS))
        FAIL_COUNT=$((FAIL_COUNT + C_FAIL))
    fi
else
    warn "juju not available — skipping side-by-side comparison"
fi

}

run_section_3() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "3. API Request Structure"
# ============================================================

python3 << 'PYEOF' - "$TEST_DIR"
import json, sys, os

test_dir = sys.argv[1]
results = []

def check(ok, msg):
    results.append((ok, msg))

# --- juju request 1 ---
req1_path = os.path.join(test_dir, "request-1-juju.json")
if not os.path.exists(req1_path):
    check(False, "juju request-1 not found")
else:
    with open(req1_path) as f:
        req1 = json.load(f)

    check(req1.get("model") == "mock-model", f"model is 'mock-model' (got: {req1.get('model')})")
    check(req1.get("stream") == True, f"stream is true")
    so = req1.get("stream_options", {})
    check(so.get("include_usage") == True, "stream_options.include_usage is true")
    check(req1.get("parallel_tool_calls") == True, "parallel_tool_calls is true")
    check("top_p" not in req1 or req1["top_p"] is None, "top_p absent/null")
    check("max_tokens" not in req1 or req1.get("max_tokens") is None, "max_tokens absent (uses max_completion_tokens)")

    msgs = req1.get("messages", [])
    roles = [m["role"] for m in msgs]
    check(len(msgs) >= 3, f"at least 3 messages (got: {len(msgs)})")
    check(roles[0] == "system", f"msg[0] is system")
    check(roles[1] == "system", f"msg[1] is system")
    check(roles[2] == "user", f"msg[2] is user")

    sys1 = msgs[0].get("content", "")
    check(sys1.startswith("You are Juju"), "system[0] starts with 'You are Juju'")
    check("todo_write" in sys1, "system[0] mentions todo_write")
    check("Semantic Search" in sys1, "system[0] mentions Semantic Search")

    sys2 = msgs[1].get("content", "")
    check("<system_information>" in sys2, "system[1] has <system_information>")
    check("<operating_system>" in sys2, "system[1] has <operating_system>")
    check("<current_working_directory>" in sys2, "system[1] has <current_working_directory>")
    check("<default_shell>" in sys2, "system[1] has <default_shell>")
    check("<home_directory>" in sys2, "system[1] has <home_directory>")
    check("<tool_usage_instructions>" in sys2, "system[1] has <tool_usage_instructions>")
    check("<non_negotiable_rules>" in sys2, "system[1] has <non_negotiable_rules>")
    check("filepath:startLine-endLine" in sys2, "system[1] has code citation format rule")
    check("@[" in sys2, "system[1] mentions @[file] tags")

    user_msg = msgs[2].get("content", "")
    check(user_msg.startswith("<task>"), "user msg starts with <task>")
    check("</task>" in user_msg, "user msg has </task>")
    check("<system_date>" in user_msg, "user msg has <system_date>")

    tool_names = [t["function"]["name"] for t in req1.get("tools", [])]
    for expected in ["read","write","patch","remove","undo","fs_search","shell","fetch","todo_write","todo_read","followup","skill","ide"]:
        check(expected in tool_names, f"tool '{expected}' present")

# --- juju request 2 (after tool call) ---
# Find the request that has tool results (could be request-2 or request-3 if title gen interleaved)
for i in range(2, 6):
    path = os.path.join(test_dir, f"request-{i}-juju.json")
    if os.path.exists(path):
        with open(path) as f:
            req = json.load(f)
        roles_found = [m["role"] for m in req.get("messages", [])]
        if "tool" in roles_found:
            msgs2 = req.get("messages", [])
            check(len(msgs2) >= 5, f"tool-result request has >= 5 messages (got: {len(msgs2)})")
            if len(msgs2) >= 5:
                check(msgs2[3]["role"] == "assistant", f"msg[3] is assistant (got: {msgs2[3]['role']})")
                check(msgs2[4]["role"] == "tool", f"msg[4] is tool (got: {msgs2[4]['role']})")
                check("tool_calls" in msgs2[3] and len(msgs2[3]["tool_calls"]) > 0, "assistant has tool_calls")
                check("tool_call_id" in msgs2[4] and msgs2[4]["tool_call_id"] != "", "tool msg has tool_call_id")
                tool_content = msgs2[4].get("content", "")
                check("file" in tool_content or "package" in tool_content, "tool result has file content")
            break
else:
    check(False, "No tool-result request found for juju")

for ok, msg in results:
    if ok:
        print(f"  \033[0;32mPASS\033[0m {msg}")
    else:
        print(f"  \033[0;31mFAIL\033[0m {msg}")

passed = sum(1 for ok, _ in results if ok)
failed = sum(1 for ok, _ in results if not ok)
with open(os.path.join(test_dir, "api-results.txt"), "w") as f:
    f.write(f"{passed}\n{failed}\n")
PYEOF

if [[ -f "$TEST_DIR/api-results.txt" ]]; then
    A_PASS=$(sed -n '1p' "$TEST_DIR/api-results.txt")
    A_FAIL=$(sed -n '2p' "$TEST_DIR/api-results.txt")
    PASS_COUNT=$((PASS_COUNT + A_PASS))
    FAIL_COUNT=$((FAIL_COUNT + A_FAIL))
fi

}

run_section_4() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "4. HTTP Headers"
# ============================================================

python3 << 'PYEOF' - "$TEST_DIR"
import json, sys, os

test_dir = sys.argv[1]
results = []

def check(ok, msg):
    results.append((ok, msg))

path = os.path.join(test_dir, "headers-1-juju.json")
if not os.path.exists(path):
    check(False, "headers-1-juju.json not found")
else:
    with open(path) as f:
        h = json.load(f)

    ua = h.get("User-Agent", "")
    # Accept both "Juju" (default) and "GitHubCopilotChat/*" (when using GitHub Copilot provider with custom headers)
    check(ua == "Juju" or "GitHubCopilot" in ua, f"User-Agent is 'Juju' or Copilot (got: '{ua}')")
    check(h.get("Authorization","").startswith("Bearer "), "Authorization: Bearer present")
    check("application/json" in h.get("Content-Type",""), "Content-Type is application/json")
    check(h.get("X-Title") == "juju", f"X-Title is 'juju' (got: '{h.get('X-Title')}')")
    ref = h.get("Http-Referer", h.get("HTTP-Referer", ""))
    check(ref == "https://jujucode.dev", f"HTTP-Referer is correct (got: '{ref}')")
    check(h.get("Connection") == "keep-alive", f"Connection is 'keep-alive' (got: '{h.get('Connection')}')")

for ok, msg in results:
    if ok:
        print(f"  \033[0;32mPASS\033[0m {msg}")
    else:
        print(f"  \033[0;31mFAIL\033[0m {msg}")

passed = sum(1 for ok, _ in results if ok)
failed = sum(1 for ok, _ in results if not ok)
with open(os.path.join(test_dir, "hdr-results.txt"), "w") as f:
    f.write(f"{passed}\n{failed}\n")
PYEOF

if [[ -f "$TEST_DIR/hdr-results.txt" ]]; then
    H_PASS=$(sed -n '1p' "$TEST_DIR/hdr-results.txt")
    H_FAIL=$(sed -n '2p' "$TEST_DIR/hdr-results.txt")
    PASS_COUNT=$((PASS_COUNT + H_PASS))
    FAIL_COUNT=$((FAIL_COUNT + H_FAIL))
fi

}

run_section_5() {
  local _mode_var=$RUN_COMPARE
  if ! $_mode_var; then return 0; fi
# ============================================================
section "5. API Request Comparison (juju vs juju)"
# ============================================================

if $HAS_JUJU && [[ -f "$TEST_DIR/request-1-juju.json" ]] && [[ -f "$TEST_DIR/request-1-juju.json" ]]; then
    python3 << 'PYEOF' - "$TEST_DIR"
import json, sys, os

test_dir = sys.argv[1]
results = []

def check(ok, msg):
    results.append((ok, msg))

# Find the main request (the one with tools) for each tool
# Juju may send title-gen or other requests that don't have tools
juju = None
for i in range(1, 6):
    path = os.path.join(test_dir, f"request-{i}-juju.json")
    if os.path.exists(path):
        with open(path) as f:
            req = json.load(f)
        if req.get("tools"):
            juju = req
            break
if juju is None:
    # Fall back to request-1
    with open(os.path.join(test_dir, "request-1-juju.json")) as f:
        juju = json.load(f)

with open(os.path.join(test_dir, "request-1-juju.json")) as f:
    juju = json.load(f)

# Compare top-level fields
check(juju.get("stream") == juju.get("stream"), "stream field matches")
check(juju.get("stream_options") == juju.get("stream_options"), "stream_options matches")

# Both should have parallel_tool_calls
f_ptc = juju.get("parallel_tool_calls")
g_ptc = juju.get("parallel_tool_calls")
check(f_ptc == g_ptc, f"parallel_tool_calls matches (juju={f_ptc}, juju={g_ptc})")

# Message structure: both should have 2 system + 1 user
f_roles = [m["role"] for m in juju.get("messages", [])]
g_roles = [m["role"] for m in juju.get("messages", [])]
check(f_roles == g_roles, f"message roles match (juju={f_roles}, juju={g_roles})")

f_msgs = juju.get("messages", [])
g_msgs = juju.get("messages", [])

# System prompt 1: both should start with "You are Juju"
if len(f_msgs) >= 1 and len(g_msgs) >= 1:
    f_sys1 = f_msgs[0].get("content", "")
    g_sys1 = g_msgs[0].get("content", "")
    check(f_sys1[:50] == g_sys1[:50], f"system[0] starts the same")
else:
    check(False, f"Missing messages: juju has {len(f_msgs)}, juju has {len(g_msgs)}")

# System prompt 2: both should have <system_information> and <non_negotiable_rules>
if len(f_msgs) >= 2 and len(g_msgs) >= 2:
    f_sys2 = f_msgs[1].get("content", "")
    g_sys2 = g_msgs[1].get("content", "")
    for tag in ["<system_information>", "<tool_usage_instructions>", "<non_negotiable_rules>"]:
        f_has = tag in f_sys2
        g_has = tag in g_sys2
        check(f_has == g_has, f"system[1] both have {tag} (juju={f_has}, juju={g_has})")
else:
    check(False, f"Missing messages: juju has {len(f_msgs)}, juju has {len(g_msgs)}")

# User message: both should use <task> wrapping
if len(f_msgs) >= 3 and len(g_msgs) >= 3:
    f_user = f_msgs[2].get("content", "")
    g_user = g_msgs[2].get("content", "")
    check(f_user.startswith("<task>") == g_user.startswith("<task>"),
          f"user msg both use <task> (juju={f_user[:30]}, juju={g_user[:30]})")
    check(("<system_date>" in f_user) == ("<system_date>" in g_user),
          "user msg both have <system_date>")
else:
    check(False, f"Missing user message: juju has {len(f_msgs)}, juju has {len(g_msgs)}")

# Tool list: compare tool names
f_tools = sorted([t["function"]["name"] for t in juju.get("tools", [])])
g_tools = sorted([t["function"]["name"] for t in juju.get("tools", [])])
# Find common tools (juju may have extra tools like sage, sem_search)
common = set(f_tools) & set(g_tools)
juju_only = set(g_tools) - set(f_tools)
juju_only = set(f_tools) - set(g_tools)
check(len(common) >= 10, f"at least 10 common tools (common={len(common)}: {sorted(common)})")
if juju_only:
    print(f"  \033[1;33mWARN\033[0m juju-only tools: {juju_only}")
if juju_only:
    print(f"  \033[1;33mINFO\033[0m juju-only tools (expected, advanced features): {juju_only}")

# Compare tool schemas for common tools
for tname in sorted(common):
    f_tool = next(t for t in juju.get("tools", []) if t["function"]["name"] == tname)
    g_tool = next(t for t in juju.get("tools", []) if t["function"]["name"] == tname)
    f_params = set(f_tool["function"].get("parameters", {}).get("properties", {}).keys())
    g_params = set(g_tool["function"].get("parameters", {}).get("properties", {}).keys())
    params_match = f_params == g_params
    if not params_match:
        diff_f = f_params - g_params
        diff_g = g_params - f_params
        check(False, f"tool '{tname}' params differ: juju-only={diff_f}, juju-only={diff_g}")
    else:
        check(True, f"tool '{tname}' params match ({len(f_params)} params)")

for ok, msg in results:
    if ok:
        print(f"  \033[0;32mPASS\033[0m {msg}")
    else:
        print(f"  \033[0;31mFAIL\033[0m {msg}")

passed = sum(1 for ok, _ in results if ok)
failed = sum(1 for ok, _ in results if not ok)
with open(os.path.join(test_dir, "api-compare-results.txt"), "w") as f:
    f.write(f"{passed}\n{failed}\n")
PYEOF

    if [[ -f "$TEST_DIR/api-compare-results.txt" ]]; then
        AC_PASS=$(sed -n '1p' "$TEST_DIR/api-compare-results.txt")
        AC_FAIL=$(sed -n '2p' "$TEST_DIR/api-compare-results.txt")
        PASS_COUNT=$((PASS_COUNT + AC_PASS))
        FAIL_COUNT=$((FAIL_COUNT + AC_FAIL))
    fi
else
    if $HAS_JUJU; then
        warn "juju request logs not found — skipping API comparison"
    else
        warn "juju not available — skipping API request comparison"
    fi
fi

}

run_section_6() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "6. Tool Definitions Completeness"
# ============================================================

python3 << 'PYEOF' - "$TEST_DIR"
import json, sys, os

test_dir = sys.argv[1]
results = []

def check(ok, msg):
    results.append((ok, msg))

path = os.path.join(test_dir, "request-1-juju.json")
if not os.path.exists(path):
    check(False, "request not found")
else:
    with open(path) as f:
        req = json.load(f)
    tools = {t["function"]["name"]: t for t in req.get("tools", [])}

    for name, tool in tools.items():
        check(tool.get("type") == "function", f"{name}: type=function")
        desc = tool["function"].get("description", "")
        check(len(desc) > 20, f"{name}: desc>{20} chars ({len(desc)})")
        params = tool["function"].get("parameters", {})
        check(params.get("type") == "object", f"{name}: params.type=object")
        check("properties" in params, f"{name}: has properties")
        for rf in params.get("required", []):
            check(rf in params.get("properties", {}), f"{name}: required '{rf}' in properties")

    # Specific checks
    if "fs_search" in tools:
        om = tools["fs_search"]["function"]["parameters"]["properties"].get("output_mode", {})
        check("enum" in om, "fs_search.output_mode has enum")

    if "todo_write" in tools:
        todos = tools["todo_write"]["function"]["parameters"]["properties"].get("todos", {})
        check(todos.get("type") == "array", "todo_write.todos is array")
        check("items" in todos, "todo_write.todos has items")

    if "read" in tools:
        rp = tools["read"]["function"]["parameters"]["properties"]
        sl = rp.get("start_line", {})
        check(sl.get("nullable") == True, "read.start_line is nullable")
        check(sl.get("format") == "int32", "read.start_line has format int32")
        rdesc = tools["read"]["function"]["description"]
        check(len(rdesc) > 200, f"read desc is detailed ({len(rdesc)} chars)")

    if "shell" in tools:
        sdesc = tools["shell"]["function"]["description"]
        check("CRITICAL" in sdesc, "shell desc has CRITICAL warning")
        check("cwd" in sdesc, "shell desc mentions cwd")
        check(len(sdesc) > 500, f"shell desc is detailed ({len(sdesc)} chars)")

for ok, msg in results:
    if ok:
        print(f"  \033[0;32mPASS\033[0m {msg}")
    else:
        print(f"  \033[0;31mFAIL\033[0m {msg}")

passed = sum(1 for ok, _ in results if ok)
failed = sum(1 for ok, _ in results if not ok)
with open(os.path.join(test_dir, "tools-results.txt"), "w") as f:
    f.write(f"{passed}\n{failed}\n")
PYEOF

if [[ -f "$TEST_DIR/tools-results.txt" ]]; then
    T_PASS=$(sed -n '1p' "$TEST_DIR/tools-results.txt")
    T_FAIL=$(sed -n '2p' "$TEST_DIR/tools-results.txt")
    PASS_COUNT=$((PASS_COUNT + T_PASS))
    FAIL_COUNT=$((FAIL_COUNT + T_FAIL))
fi

}

run_section_7() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "7. Piped Input Handling"
# ============================================================

# Restart mock for piped test
rm -f "$TEST_DIR"/request-*-juju-pipe.json
LOG_DIR="$TEST_DIR" TEST_DIR="$TEST_DIR" "$TEST_DIR/ux_mock_server" "$MOCK_PORT_JUJU" juju-pipe \
    &>"$TEST_DIR/mock-juju-pipe.log" &
MOCK_PID=$!
wait_for_port "$MOCK_PORT_JUJU"

echo "This is piped context about main.go" | HOME="$UX_TEST_HOME" timeout 15 "$JUJU" -api-key test-key \
    -base-url "http://localhost:$MOCK_PORT_JUJU/v1" -model mock-model \
    -p "explain this" > "$TEST_DIR/juju-pipe-stdout.txt" 2>&1 || true

kill $MOCK_PID 2>/dev/null; wait $MOCK_PID 2>/dev/null; MOCK_PID=""

if [[ -f "$TEST_DIR/request-1-juju-pipe.json" ]]; then
    python3 << 'PYEOF' - "$TEST_DIR"
import json, sys, os

test_dir = sys.argv[1]
results = []

def check(ok, msg):
    results.append((ok, msg))

with open(os.path.join(test_dir, "request-1-juju-pipe.json")) as f:
    req = json.load(f)
msgs = req.get("messages", [])
user_msgs = [m for m in msgs if m["role"] == "user"]

check(len(user_msgs) >= 2, f"piped input creates >= 2 user messages (got: {len(user_msgs)})")
if len(user_msgs) >= 2:
    check("<task>" in user_msgs[0].get("content", ""), "first user msg has <task>")
    check("piped context" in user_msgs[1].get("content", ""), "second user msg has piped content")

for ok, msg in results:
    if ok:
        print(f"  \033[0;32mPASS\033[0m {msg}")
    else:
        print(f"  \033[0;31mFAIL\033[0m {msg}")

passed = sum(1 for ok, _ in results if ok)
failed = sum(1 for ok, _ in results if not ok)
with open(os.path.join(test_dir, "pipe-results.txt"), "w") as f:
    f.write(f"{passed}\n{failed}\n")
PYEOF

    if [[ -f "$TEST_DIR/pipe-results.txt" ]]; then
        P_PASS=$(sed -n '1p' "$TEST_DIR/pipe-results.txt")
        P_FAIL=$(sed -n '2p' "$TEST_DIR/pipe-results.txt")
        PASS_COUNT=$((PASS_COUNT + P_PASS))
        FAIL_COUNT=$((FAIL_COUNT + P_FAIL))
    fi
else
    fail "No request logged for piped input test"
fi

}

run_section_8() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "8. System Date"
# ============================================================

TODAY=$(date +%Y-%m-%d)
if [[ -f "$TEST_DIR/request-1-juju.json" ]]; then
    if python3 -c "
import json
with open('$TEST_DIR/request-1-juju.json') as f:
    req = json.load(f)
user = [m for m in req['messages'] if m['role'] == 'user'][0]['content']
assert '<system_date>$TODAY</system_date>' in user
"; then
        pass "system_date is today ($TODAY)"
    else
        fail "system_date mismatch"
    fi
fi

}

run_section_9() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "9. CLI Flags"
# ============================================================

V_OUT=$("$JUJU" --version 2>&1 || true)
if echo "$V_OUT" | grep -q "juju version"; then
    pass "--version: $V_OUT"
else
    fail "--version unexpected: $V_OUT"
fi

H_OUT=$("$JUJU" --help 2>&1 || true)
if echo "$H_OUT" | grep -q "\-p"; then
    pass "--help mentions -p"
else
    fail "--help missing -p"
fi
if echo "$H_OUT" | grep -q "OPENAI_API_KEY"; then
    pass "--help mentions OPENAI_API_KEY"
else
    fail "--help missing OPENAI_API_KEY"
fi

}

run_section_10() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "10. Error Handling"
# ============================================================

ERR_OUT=$(HOME="$UX_TEST_HOME" timeout 10 "$JUJU" -api-key "" -base-url "http://localhost:1" -model gpt-4o -p "test" 2>&1 || true)
if echo "$ERR_OUT" | grep -qi "error\|required\|api.key"; then
    pass "Proper error for missing API key"
else
    fail "No error for missing API key: $ERR_OUT"
fi

}

run_section_11() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "11. Interactive Prompt Format"
# ============================================================

# Run juju interactively with PTY and check the prompt format
PROMPT_OUT="$TEST_DIR/prompt-test.txt"
python3 << PYEOF - "$JUJU" "$TEST_DIR" "$PROMPT_OUT"
import subprocess, os, pty, select, time, sys

juju_bin = sys.argv[1]
test_dir = sys.argv[2]
output_file = sys.argv[3]

master_fd, slave_fd = pty.openpty()

env = dict(os.environ)
env['HOME'] = test_dir  # Use test dir with saved config from earlier

proc = subprocess.Popen(
    [juju_bin, '-api-key', 'test-key', '-base-url', 'http://localhost:1/v1', '-model', 'mock-model'],
    stdin=slave_fd,
    stdout=slave_fd,
    stderr=slave_fd,
    env=env,
    cwd=test_dir
)
os.close(slave_fd)

# Poll PTY master until we see the prompt (❯) or timeout
output = b''
deadline = time.time() + 2.0
found = False
while time.time() < deadline:
    try:
        r = select.select([master_fd], [], [], 0.05)[0]
        if r:
            data = os.read(master_fd, 4096)
            if data:
                output += data
                if b'\xe2\x9d\xaf' in output:  # ❯ in UTF-8
                    found = True
                    break
    except:
        break

os.close(master_fd)
try:
    proc.wait(timeout=2)
except:
    proc.kill()

with open(output_file, 'wb') as f:
    f.write(output)
PYEOF

if [[ -f "$PROMPT_OUT" ]]; then
    PROMPT_RAW=$(cat "$PROMPT_OUT")

    # Check for ❯ prompt character (juju uses ❯ not >)
    if echo "$PROMPT_RAW" | grep -q "❯"; then
        pass "Interactive prompt uses ❯ (right chevron, matching juju)"
    else
        fail "Interactive prompt missing ❯ character"
    fi

    # Check for JUJU in the prompt
    if echo "$PROMPT_RAW" | grep -q "JUJU"; then
        pass "Interactive prompt shows JUJU agent name"
    else
        fail "Interactive prompt missing JUJU"
    fi

    # Check banner is shown (should have _____ from the ASCII art)
    if echo "$PROMPT_RAW" | grep -q "_____"; then
        pass "Interactive mode shows banner"
    else
        fail "Interactive mode missing banner"
    fi

    # Check Initialize is shown BEFORE the prompt (not after user input)
    if echo "$PROMPT_RAW" | grep -q "Initialize"; then
        pass "Initialize shown on startup"
    else
        fail "Initialize NOT shown on startup"
    fi

    # Check that the prompt line has right-aligned [version/model] info
    # Juju format: JUJU dirname                              [version/model]
    if echo "$PROMPT_RAW" | grep -q "\[.*\/"; then
        pass "Prompt has right-aligned [version/model] info"
    else
        fail "Prompt missing right-aligned [version/model] info"
    fi

    # Check the zsh plugin tip box
    if echo "$PROMPT_RAW" | grep -q "TIP:.*zsh"; then
        pass "Banner shows zsh plugin tip box"
    else
        fail "Banner missing zsh plugin tip box"
    fi

    if echo "$PROMPT_RAW" | grep -q "┌─"; then
        pass "Zsh tip box has ┌── border"
    else
        fail "Zsh tip box missing ┌── border"
    fi
else
    fail "Prompt test produced no output"
fi

}

run_section_12() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "12. Retry and Error Display Format"
# ============================================================

# Test retry: run against unreachable server and check error format
RETRY_OUT=$(NO_COLOR=1 TERM=dumb HOME="$UX_TEST_HOME" timeout 10 "$JUJU" -api-key test-key -base-url "http://localhost:1/v1" -model mock-model -p "test" 2>&1 || true)

# Juju shows retries as TitleFormat::error(cause) = "● [TS] ERROR: <cause>"
# But juju makes retries invisible to the user -- no ERROR: output
if echo "$RETRY_OUT" | grep -q "ERROR:"; then
    fail "Retry errors should be invisible (no ERROR: shown to user)"
else
    pass "Retry errors are invisible (no ERROR: shown to user)"
fi

# Should still have Initialize and Finished lines
if echo "$RETRY_OUT" | grep -q "Initialize"; then
    pass "Failed request still shows Initialize line"
else
    fail "Failed request missing Initialize line"
fi

if echo "$RETRY_OUT" | grep -q "Finished"; then
    pass "Failed request still shows Finished line"
else
    fail "Failed request missing Finished line"
fi

}

run_section_13() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "13. First-Launch Provider Setup"
# ============================================================

FIRST_LAUNCH_HOME=$(mktemp -d /tmp/juju-first-launch-XXXXXX)
FIRST_LAUNCH_OUT="$TEST_DIR/first-launch-output.txt"

python3 << PYEOF - "$JUJU" "$FIRST_LAUNCH_HOME" "$FIRST_LAUNCH_OUT" "$TEST_DIR"
import subprocess, os, pty, select, time, sys

juju_bin = sys.argv[1]
home_dir = sys.argv[2]
output_file = sys.argv[3]
test_dir = sys.argv[4]

master_fd, slave_fd = pty.openpty()

env = dict(os.environ)
env['HOME'] = home_dir
for key in list(env.keys()):
    if 'API_KEY' in key or 'OPENAI' in key:
        del env[key]

proc = subprocess.Popen(
    [juju_bin],
    stdin=slave_fd,
    stdout=slave_fd,
    stderr=slave_fd,
    env=env,
    cwd=test_dir
)
os.close(slave_fd)

output = b''
def poll_for(marker, timeout=2.0):
    """Poll PTY master until marker bytes found in output or timeout."""
    global output
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            ready = select.select([master_fd], [], [], 0.05)[0]
            if ready:
                data = os.read(master_fd, 4096)
                if data:
                    output += data
                    if marker in output:
                        return True
        except:
            break
    return False

poll_for(b'enter number')              # Wait for provider selection prompt
os.write(master_fd, b'1\n')           # Select provider 1 (OpenAI)
poll_for(b'API key')                   # Wait for API key prompt
os.write(master_fd, b'sk-test-key\n') # Enter API key
poll_for(b'enter number')              # Wait for model selection prompt
os.write(master_fd, b'1\n')           # Select model 1
poll_for(b'\xe2\x9d\xaf')             # Wait for ❯ readline prompt
os.close(master_fd)

try:
    proc.wait(timeout=2)
except:
    proc.kill()

text = output.decode('utf-8', errors='replace')
with open(output_file, 'w') as f:
    f.write(text)
PYEOF

if [[ -f "$FIRST_LAUNCH_OUT" ]]; then
    FL=$(cat "$FIRST_LAUNCH_OUT")

    for pattern in "NAME" "HOST" "LOGGED IN" "OpenAI" "Anthropic" "DeepSeek" "configured successfully" "MODEL" "CONTEXT" "Switched to model" "_____" "JUJU"; do
        if echo "$FL" | grep -q "$pattern"; then
            pass "First launch shows '$pattern'"
        else
            fail "First launch missing '$pattern'"
        fi
    done

    if echo "$FL" | grep -qi "API key"; then
        pass "First launch prompts for API key"
    else
        fail "First launch missing API key prompt"
    fi

    # Check saved config
    if [[ -f "$FIRST_LAUNCH_HOME/.juju/.config.json" ]]; then
        pass "Config saved to ~/.juju/.config.json"
        PROV=$(python3 -c "import json; print(json.load(open('$FIRST_LAUNCH_HOME/.juju/.config.json'))['session']['provider_id'])" 2>/dev/null || echo "")
        if [[ "$PROV" == "openai" ]]; then
            pass "Config has provider_id=openai"
        else
            fail "Config has wrong provider: $PROV"
        fi
    else
        fail "Config not saved"
    fi

    if [[ -f "$FIRST_LAUNCH_HOME/.juju/.credentials.json" ]]; then
        pass "Credentials saved"
    else
        fail "Credentials not saved"
    fi

    # Second launch test
    SECOND_OUT="$TEST_DIR/second-launch-output.txt"
    python3 << PYEOF2 - "$JUJU" "$FIRST_LAUNCH_HOME" "$SECOND_OUT" "$TEST_DIR"
import subprocess, os, pty, select, time, sys

juju_bin = sys.argv[1]
home_dir = sys.argv[2]
output_file = sys.argv[3]
test_dir = sys.argv[4]

master_fd, slave_fd = pty.openpty()
env = dict(os.environ)
env['HOME'] = home_dir
for key in list(env.keys()):
    if 'API_KEY' in key or 'OPENAI' in key:
        del env[key]

proc = subprocess.Popen(
    [juju_bin],
    stdin=slave_fd,
    stdout=slave_fd,
    stderr=slave_fd,
    env=env,
    cwd=test_dir
)
os.close(slave_fd)

output = b''
# Poll until we see the banner or prompt (second launch should skip setup)
deadline = time.time() + 2.0
while time.time() < deadline:
    try:
        r = select.select([master_fd], [], [], 0.05)[0]
        if r:
            data = os.read(master_fd, 4096)
            if data:
                output += data
                if b'\xe2\x9d\xaf' in output or b'_____' in output:
                    break
    except:
        break

os.close(master_fd)
try:
    proc.wait(timeout=2)
except:
    proc.kill()

with open(output_file, 'w') as f:
    f.write(output.decode('utf-8', errors='replace'))
PYEOF2

    if [[ -f "$SECOND_OUT" ]]; then
        SL=$(cat "$SECOND_OUT")
        if echo "$SL" | grep -q "_____"; then
            pass "Second launch shows banner (config loaded)"
        else
            fail "Second launch missing banner"
        fi
        if echo "$SL" | grep -q "LOGGED IN"; then
            fail "Second launch shows provider selection (should skip)"
        else
            pass "Second launch skips provider selection"
        fi
    else
        fail "Second launch produced no output"
    fi
else
    fail "First launch produced no output"
fi

rm -rf "$FIRST_LAUNCH_HOME"

}

run_section_14() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "14. Regression: juju reads juju's ~/juju config (no juju config)"
# ============================================================
# This is the exact scenario that caused the bug:
#   - User has juju installed with config at ~/juju/.juju.toml
#   - User has never run juju (no ~/.juju/ dir)
#   - juju should read juju's config and show the banner, NOT the provider selection

JUJU_CFG_HOME=$(mktemp -d /tmp/juju-regression-XXXXXX)
JUJU_REGRESSION_OUT="$TEST_DIR/juju-regression-output.txt"

# Create juju's config directory (~/juju/) with TOML config and credentials
mkdir -p "$JUJU_CFG_HOME/juju"

cat > "$JUJU_CFG_HOME/juju/.juju.toml" << 'TOMLEOF'
[session]
provider_id = "openai"
model_id = "gpt-4o"
TOMLEOF

cat > "$JUJU_CFG_HOME/juju/.credentials.json" << 'CREDEOF'
[{"id":"openai","auth_details":{"ApiKey":"sk-fake-regression-test-key"}}]
CREDEOF

# Make sure there is NO juju config dir
# (no $JUJU_CFG_HOME/.juju/ directory at all)

python3 << PYEOF_REGRESSION - "$JUJU" "$JUJU_CFG_HOME" "$JUJU_REGRESSION_OUT" "$TEST_DIR"
import subprocess, os, pty, select, time, sys

juju_bin = sys.argv[1]
home_dir = sys.argv[2]
output_file = sys.argv[3]
test_dir = sys.argv[4]

master_fd, slave_fd = pty.openpty()

env = dict(os.environ)
env['HOME'] = home_dir
# Remove all API key env vars so juju can only get key from juju's credentials
for key in list(env.keys()):
    if 'API_KEY' in key or 'OPENAI' in key or 'ANTHROPIC' in key:
        del env[key]

proc = subprocess.Popen(
    [juju_bin],
    stdin=slave_fd,
    stdout=slave_fd,
    stderr=slave_fd,
    env=env,
    cwd=test_dir
)
os.close(slave_fd)

# Poll PTY master until we see the prompt (❯) which comes after banner
output = b''
deadline = time.time() + 3.0
while time.time() < deadline:
    try:
        r = select.select([master_fd], [], [], 0.02)[0]
        if r:
            data = os.read(master_fd, 4096)
            if data:
                output += data
                if b'\xe2\x9d\xaf' in output:  # ❯ = prompt is fully rendered
                    break
    except:
        break

# Close stdin to exit
os.close(master_fd)

try:
    proc.wait(timeout=5)
except:
    proc.kill()

text = output.decode('utf-8', errors='replace')
with open(output_file, 'w') as f:
    f.write(text)
PYEOF_REGRESSION

if [[ -f "$JUJU_REGRESSION_OUT" ]]; then
    RG=$(cat "$JUJU_REGRESSION_OUT")

    # CRITICAL: Must NOT show provider selection
    if echo "$RG" | grep -q "LOGGED IN"; then
        fail "REGRESSION: juju shows provider selection when juju config exists at ~/juju/"
    else
        pass "juju does NOT show provider selection (juju config loaded)"
    fi

    if echo "$RG" | grep -q "Provider \[enter number\]"; then
        fail "REGRESSION: juju prompts for provider number when juju config exists"
    else
        pass "juju does NOT prompt for provider number"
    fi

    # MUST show banner (meaning config was loaded successfully)
    if echo "$RG" | grep -q "_____"; then
        pass "juju shows banner when only juju config exists (~/juju/.juju.toml)"
    else
        fail "juju does NOT show banner - config not loaded from ~/juju/.juju.toml"
    fi

    # MUST show the REPL prompt (meaning it entered interactive mode correctly)
    if echo "$RG" | grep -q "❯\|JUJU"; then
        pass "juju shows REPL prompt after reading juju config"
    else
        fail "juju does NOT show REPL prompt"
    fi

    # Also test: juju with -p flag should work (not error about missing API key)
    # since it should find the API key in juju's credentials
    JUJU_CFG_SINGLE_OUT=$(HOME="$JUJU_CFG_HOME" timeout 5 "$JUJU" -p "hello" 2>&1 || true)
    if echo "$JUJU_CFG_SINGLE_OUT" | grep -qi "api.key.*required\|Error.*API key"; then
        fail "REGRESSION: juju -p errors about missing API key when juju credentials exist"
    else
        pass "juju -p finds API key from juju's ~/juju/.credentials.json"
    fi

    # Also test with GitHub Copilot style credentials (nested OAuth format)
    cat > "$JUJU_CFG_HOME/juju/.juju.toml" << 'TOMLEOF2'
[session]
provider_id = "github_copilot"
model_id = "claude-opus-4.6"
TOMLEOF2

    cat > "$JUJU_CFG_HOME/juju/.credentials.json" << 'CREDEOF2'
[{"id":"github_copilot","auth_details":{"o_auth_with_api_key":{"api_key":"fake-copilot-token","tokens":{"access_token":"ghu_faketoken"},"config":{"custom_headers":{"User-Agent":"GitHubCopilotChat/0.26.7","editor-version":"vscode/1.99.3"}}}}}]
CREDEOF2

    COPILOT_OUT=$(HOME="$JUJU_CFG_HOME" timeout 5 "$JUJU" -p "hello" 2>&1 || true)
    if echo "$COPILOT_OUT" | grep -qi "api.key.*required\|Error.*API key"; then
        fail "REGRESSION: juju can't extract API key from GitHub Copilot OAuth credentials"
    else
        pass "juju extracts API key from GitHub Copilot o_auth_with_api_key format"
    fi
else
    fail "Juju config regression test produced no output"
fi

rm -rf "$JUJU_CFG_HOME"

}

run_section_15() {
  local _mode_var=$RUN_COMPARE
  if ! $_mode_var; then return 0; fi
# ============================================================
section "15. Side-by-Side Banner Comparison (juju vs juju)"
# ============================================================

# Only run this section if juju binary is available
JUJU_BIN=$(which juju 2>/dev/null || echo "")
if [[ -n "$JUJU_BIN" ]]; then
    BANNER_OUT="$TEST_DIR/banner-comparison.txt"
    python3 << PYEOF_BANNER - "$JUJU" "$JUJU_BIN" "$TEST_DIR" "$BANNER_OUT"
import subprocess, os, pty, select, time, sys, re, json

juju_bin = sys.argv[1]
juju_bin = sys.argv[2]
test_dir = sys.argv[3]
output_file = sys.argv[4]

def run_with_pty(cmd, cwd, env=None):
    master_fd, slave_fd = pty.openpty()
    e = dict(os.environ) if env is None else env
    proc = subprocess.Popen(cmd, stdin=slave_fd, stdout=slave_fd, stderr=slave_fd, env=e, cwd=cwd)
    os.close(slave_fd)
    output = b''
    # Poll until banner or prompt appears
    deadline = time.time() + 2.0
    while time.time() < deadline:
        try:
            r = select.select([master_fd], [], [], 0.05)[0]
            if r:
                data = os.read(master_fd, 4096)
                if data:
                    output += data
                    if b'\xe2\x9d\xaf' in output:  # ❯ prompt found
                        break
        except:
            break
    os.close(master_fd)
    try:
        proc.wait(timeout=2)
    except:
        proc.kill()
    text = output.decode('utf-8', errors='replace')
    # Strip ANSI
    text = re.sub(r'\x1b\[[0-9;]*[a-zA-Z]', '', text)
    text = re.sub(r'\x1b\[\?[0-9;]*[a-zA-Z]', '', text)
    text = re.sub(r'\x1b\]8;[^;]*;[^\x1b]*\x1b\\', '', text)  # Strip OSC 8 links
    return text

cwd = os.path.dirname(os.path.abspath(juju_bin))

juju_out = run_with_pty([juju_bin, '-api-key', 'test-key', '-base-url', 'http://localhost:1/v1', '-model', 'mock-model'], cwd)
juju_out = run_with_pty([juju_bin], cwd)

# Extract banner: lines from start to the zsh box closing line
def extract_banner(text):
    lines = text.strip().split('\n')
    banner = []
    for l in lines:
        banner.append(l.rstrip())
        if '\u2514' in l:  # └
            break
    return banner

glines = extract_banner(juju_out)
flines = extract_banner(juju_out)

results = {"diffs": [], "match_count": 0}
max_lines = max(len(flines), len(glines))
for i in range(max_lines):
    fl = flines[i] if i < len(flines) else '<missing>'
    gl = glines[i] if i < len(glines) else '<missing>'
    fl_n = re.sub(r'v?\d+\.\d+\.\d+', 'VERSION', fl)
    gl_n = re.sub(r'v?\d+\.\d+\.\d+', 'VERSION', gl)
    if fl_n != gl_n:
        results["diffs"].append({"line": i, "juju": fl, "juju": gl})
    else:
        results["match_count"] += 1

with open(output_file, 'w') as f:
    json.dump(results, f)
PYEOF_BANNER

    if [[ -f "$BANNER_OUT" ]]; then
        BANNER_DIFFS=$(python3 -c "import json; d=json.load(open('$BANNER_OUT')); print(len(d['diffs']))" 2>/dev/null || echo "?")
        BANNER_MATCH=$(python3 -c "import json; d=json.load(open('$BANNER_OUT')); print(d['match_count'])" 2>/dev/null || echo "0")

        if [[ "$BANNER_DIFFS" == "0" ]]; then
            pass "Banner: all $BANNER_MATCH lines match between juju and juju"
        else
            fail "Banner: $BANNER_DIFFS lines differ"
            python3 -c "
import json
d = json.load(open('$BANNER_OUT'))
for diff in d['diffs']:
    print(f\"  line {diff['line']}:\")
    print(f\"    juju:   {diff['juju']}\")
    print(f\"    juju: {diff['juju']}\")
" 2>/dev/null || true
        fi
    else
        warn "Banner comparison produced no output"
    fi
else
    warn "juju binary not found, skipping banner comparison"
fi

}

run_section_16() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "16. Readline Navigation (arrow keys, history, tab completion)"
# ============================================================

READLINE_OUT="$TEST_DIR/readline-results.txt"

python3 << PYEOF_RL - "$JUJU" "$TEST_DIR" "$READLINE_OUT"
import subprocess, os, pty, select, time, re, sys, json, termios, struct, fcntl

def strip_ansi(s):
    s = re.sub(r'\x1b\][^\x07\x1b]*(?:\x07|\x1b\\\\)', '', s)  # OSC sequences (OSC 8 links etc.)
    s = re.sub(r'\x1b\[[0-9;]*[a-zA-Z]', '', s)
    s = re.sub(r'\x1b\[\?[0-9;]*[a-zA-Z]', '', s)
    s = re.sub(r'\x01|\x02', '', s)
    return s

def clean_output(raw_bytes, marker=0):
    """Clean PTY output: strip ANSI, normalize line endings, remove backspaces."""
    text = strip_ansi(raw_bytes[marker:].decode('utf-8', errors='replace'))
    text = text.replace('\r\n', '\n').replace('\r', '\n')
    text = re.sub(r'[\x08]+', '', text)
    return text

juju = sys.argv[1]
test_dir = sys.argv[2]
output_file = sys.argv[3]

master_fd, slave_fd = pty.openpty()

# Disable PTY local echo and canonical mode so readline controls all rendering
attrs = termios.tcgetattr(slave_fd)
attrs[3] &= ~(termios.ECHO | termios.ICANON | termios.ISIG)
attrs[6][termios.VMIN] = 1
attrs[6][termios.VTIME] = 0
termios.tcsetattr(slave_fd, termios.TCSANOW, attrs)

# Set terminal size (readline needs this for proper cursor positioning)
winsize = struct.pack("HHHH", 40, 120, 0, 0)
fcntl.ioctl(slave_fd, termios.TIOCSWINSZ, winsize)

env = dict(os.environ)
env['TERM'] = 'xterm-256color'
env['COLUMNS'] = '120'
env['LINES'] = '40'
proc = subprocess.Popen(
    [juju],
    stdin=slave_fd,
    stdout=slave_fd,
    stderr=slave_fd,
    env=env,
    cwd=test_dir
)
os.close(slave_fd)

all_output = b''
def poll_until(marker_bytes, timeout=1.0, from_pos=None):
    """Read PTY output until marker_bytes found (after from_pos) or timeout."""
    global all_output
    if from_pos is None:
        from_pos = len(all_output)
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            r = select.select([master_fd], [], [], 0.02)[0]
            if r:
                data = os.read(master_fd, 4096)
                if data:
                    all_output += data
                    if marker_bytes in all_output[from_pos:]:
                        return True
        except:
            break
    return False

def drain(timeout=0.05):
    """Drain any remaining PTY output."""
    global all_output
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            r = select.select([master_fd], [], [], 0.02)[0]
            if r:
                data = os.read(master_fd, 4096)
                if data:
                    all_output += data
        except:
            break

def send(data):
    """Send data to PTY, with per-byte pacing for escape sequences."""
    # If data contains escape sequences, send them one at a time
    # to give readline time to process each
    i = 0
    while i < len(data):
        if data[i:i+1] == b'\x1b' and i+2 < len(data):
            # Send full escape sequence (ESC [ X) as one unit
            seq_end = i + 3
            os.write(master_fd, data[i:seq_end])
            i = seq_end
            drain(0.02)  # 20ms for readline to process the escape
        else:
            os.write(master_fd, data[i:i+1])
            i += 1
    drain(0.02)

def send_line(data, expect=None, timeout=0.5):
    """Send data + newline, then poll for expected output after current position."""
    pos = len(all_output)
    os.write(master_fd, data + b'\n')
    if expect:
        poll_until(expect, timeout, from_pos=pos)
    else:
        drain(0.1)

# Wait for banner + prompt
poll_until(b'\xe2\x9d\xaf', timeout=2.0, from_pos=0)  # ❯

results = []

# TEST 1: Left arrow + insert
# Type "/hel", left 2, type "X" -> "/hXel" (unknown command)
marker = len(all_output)
send(b'/hel')
send(b'\x1b[D\x1b[D')  # left arrow twice
send(b'X')
send_line(b'', expect=b'Unknown command')
result = clean_output(all_output, marker)
results.append({"name": "Left arrow + character insert", "pass": 'Unknown command: /hXel' in result})

# TEST 2: Up arrow recalls previous
marker = len(all_output)
send(b'\x1b[A')  # up arrow
send_line(b'', expect=b'Unknown command')
result = clean_output(all_output, marker)
results.append({"name": "Up arrow recalls history", "pass": 'Unknown command: /hXel' in result})

# TEST 3: Valid slash command works (basic sanity)
marker = len(all_output)
send_line(b'/info', expect=b'Model:')
result = clean_output(all_output, marker)
results.append({"name": "Slash command /info works", "pass": 'Model:' in result})

# TEST 4: Ctrl+A (Home) moves cursor to beginning
marker = len(all_output)
send(b'/xyz')
send(b'\x01')       # Ctrl+A
send(b'!')           # "!/xyz"
send_line(b'', expect=b'\xe2\x9d\xaf')  # Wait for next prompt
result = clean_output(all_output, marker)
results.append({"name": "Ctrl+A (Home) moves cursor to start", "pass": 'Unknown command' not in result})

# TEST 5: Ctrl+U (kill line)
marker = len(all_output)
send(b'garbage text')
send(b'\x15')       # Ctrl+U
send_line(b'/env', expect=b'Working Directory')
result = clean_output(all_output, marker)
results.append({"name": "Ctrl+U kills line", "pass": 'Operating System:' in result or 'Working Directory:' in result})

# TEST 6: Backspace in middle of line
marker = len(all_output)
send(b'/infxo')
send(b'\x1b[D')     # left arrow once -> cursor on 'o'
send(b'\x7f')       # backspace -> deletes 'x' -> "/info"
send_line(b'', expect=b'Model:')
result = clean_output(all_output, marker)
results.append({"name": "Backspace in middle of line", "pass": 'Model:' in result})

# TEST 7: Tab completion
marker = len(all_output)
send(b'/hel\t')     # Tab -> should complete to "/help"
drain(0.05)
send_line(b'', expect=b'Available commands')
result = clean_output(all_output, marker)
results.append({"name": "Tab completion (/hel -> /help)", "pass": 'Available commands:' in result})

# TEST 7.5: Inline autocomplete suggestion (gray text)
# Type partial slash command and check for gray text suggestion
marker = len(all_output)
send(b'/conversation')  # Partial input (matches /conversations)
drain(0.1)  # Give time for inline suggestion to render
output_bytes = all_output[marker:]
output_text = output_bytes.decode('utf-8', errors='replace')
# Check for gray text ANSI code (ESC[90m) followed by suggestion text "s"
# Gray text: \033[90m or \x1b[90m
has_gray_ansi = '\x1b[90m' in output_text or '\033[90m' in output_text
has_suggestion = 's' in output_text if has_gray_ansi else False
send(b'\x15')  # Ctrl+U to clear line
drain(0.05)
results.append({"name": "Inline autocomplete shows gray suggestion (/conversation -> s)", "pass": has_gray_ansi and has_suggestion})

# TEST 8: Right arrow (Ctrl+F equivalent) - type text, go home, then right arrow
marker = len(all_output)
send(b'/help')
send(b'\x01')       # Ctrl+A -> start
send(b'\x1b[C' * 5) # right arrow 5 times -> end of "/help"
send_line(b'', expect=b'Available commands')
result = clean_output(all_output, marker)
results.append({"name": "Right arrow cursor movement", "pass": 'Available commands:' in result})

# TEST 9: Down arrow after up arrow (cycle history forward)
marker = len(all_output)
send(b'\x1b[A')     # up arrow -> recalls last
send(b'\x1b[A')     # up arrow again
send(b'\x1b[B')     # down arrow -> goes forward in history
send(b'\x15')       # Ctrl+U to clear
send_line(b'/info', expect=b'Model:')
result = clean_output(all_output, marker)
results.append({"name": "Down arrow navigates history forward", "pass": 'Model:' in result})

# TEST 10: Up arrow does NOT add blank lines or duplicate prompt lines
# This is a regression test for the bug where the prompt info line was part of
# readline's prompt string, causing every up-arrow press to re-render it.
marker = len(all_output)
send(b'\x1b[A')     # up arrow
send(b'\x1b[A')     # up arrow again
send(b'\x1b[A')     # up arrow third time
send(b'\x1b[B')     # down arrow
drain(0.1)
result = clean_output(all_output, marker)
# Count how many times the JUJU prompt line appears in the output
# Filter out empty lines and lines that are just cursor movements
juju_lines = [l for l in result.split('\n') if 'JUJU' in l and '[' in l and len(l.strip()) > 10]
# Allow 0 or 1 juju lines (1 can appear from the previous command's prompt redraw settling)
results.append({"name": "Up/down arrows don't duplicate prompt info line", "pass": len(juju_lines) <= 1})

# Clear the line for clean exit
send(b'\x15')       # Ctrl+U

# Clean exit
send_line(b'/exit', expect=b'Goodbye')
try:
    os.close(master_fd)
except:
    pass
try:
    proc.wait(timeout=2)
except:
    proc.kill()

with open(output_file, 'w') as f:
    json.dump(results, f)
PYEOF_RL

if [[ -f "$READLINE_OUT" ]]; then
    RL_RESULTS=$(cat "$READLINE_OUT")
    TOTAL_RL=$(python3 -c "import json; d=json.load(open('$READLINE_OUT')); print(len(d))" 2>/dev/null || echo "0")
    PASS_RL=$(python3 -c "import json; d=json.load(open('$READLINE_OUT')); print(sum(1 for r in d if r['pass']))" 2>/dev/null || echo "0")
    FAIL_RL=$(python3 -c "import json; d=json.load(open('$READLINE_OUT')); print(sum(1 for r in d if not r['pass']))" 2>/dev/null || echo "0")

    python3 -c "
import json
d = json.load(open('$READLINE_OUT'))
for r in d:
    if r['pass']:
        print(f'  \033[32mPASS\033[0m {r[\"name\"]}')
    else:
        print(f'  \033[31mFAIL\033[0m {r[\"name\"]}')
" 2>/dev/null

    if [[ "$FAIL_RL" == "0" ]]; then
        pass "All $TOTAL_RL readline navigation tests passed"
    else
        fail "$FAIL_RL/$TOTAL_RL readline navigation tests failed"
        # List failed tests
        python3 -c "
import json
d = json.load(open('$READLINE_OUT'))
for r in d:
    if not r['pass']:
        print(f'    FAILED: {r[\"name\"]}')
" 2>/dev/null || true
    fi
else
    fail "Readline test produced no output"
fi

}

run_section_17() {
  local _mode_var=$RUN_BEHAVIOR
  if ! $_mode_var; then return 0; fi
# ============================================================
section "17. Agent Behavior Tests"
# ============================================================

# Build a scenario-based mock server that supports different agent test scenarios.
# Each scenario is selected by the URL query parameter ?scenario=NAME
cat > "$TEST_DIR/agent_mock_server.go" << 'AGENTEOF'
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

var (
	mu         sync.Mutex
	scenarioCounts = make(map[string]int) // per-scenario request counter
	logDir     string
	testDir    string
	port       string
)

func main() {
	port = os.Args[1]
	logDir = os.Getenv("LOG_DIR"); if logDir == "" { logDir = "/tmp" }
	testDir = os.Getenv("TEST_DIR"); if testDir == "" { testDir = logDir }

	// Use a custom mux to route /scenario-name/v1/chat/completions
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		// Route: /{scenario}/v1/chat/completions
		if strings.Contains(path, "/v1/chat/completions") {
			handleChat(w, r)
			return
		}
		// Route: /{scenario}/v1/models or /v1/models
		if strings.Contains(path, "/v1/models") || path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"data":[{"id":"mock-model"}]}`)
			return
		}
		// Route: /test-page (for fetch scenario)
		if path == "/test-page" {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<html><body><h1>Test Page</h1><p>This is test content for the fetch tool.</p></body></html>`)
			return
		}
		http.NotFound(w, r)
	})
	log.Fatal(http.ListenAndServe(":"+port, mux))
}

func handleChat(w http.ResponseWriter, r *http.Request) {
	// Extract scenario from URL path: /{scenario}/v1/chat/completions
	path := r.URL.Path
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	scenario := "unknown"
	if len(parts) >= 3 && parts[1] == "v1" {
		scenario = parts[0]
	}
	mu.Lock()
	scenarioCounts[scenario]++
	turn := scenarioCounts[scenario]
	mu.Unlock()

	body, _ := io.ReadAll(r.Body); defer r.Body.Close()

	// Log request
	tag := scenario
	os.WriteFile(fmt.Sprintf("%s/agent-req-%s-%d.json", logDir, tag, turn), body, 0644)

	// Detect tool results in messages
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
		Tools []interface{} `json:"tools"`
	}
	json.Unmarshal(body, &req)
	toolResultCount := 0
	for _, m := range req.Messages { if m.Role == "tool" { toolResultCount++ } }

	// Title gen requests (no tools) get a short response
	if len(req.Tools) == 0 {
		w.Header().Set("Content-Type", "text/event-stream")
		sendText(w, "Title")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	f, _ := w.(http.Flusher)

	switch scenario {
	case "multi-turn":
		handleMultiTurn(w, f, turn, toolResultCount)
	case "parallel-tools":
		handleParallelTools(w, f, turn, toolResultCount)
	case "tool-error-recovery":
		handleToolErrorRecovery(w, f, turn, toolResultCount)
	case "tool-error-limit":
		handleToolErrorLimit(w, f, turn, toolResultCount)
	case "remove-undo":
		handleRemoveUndo(w, f, turn, toolResultCount)
	case "fetch":
		handleFetch(w, f, turn, toolResultCount)
	case "todo-lifecycle":
		handleTodoLifecycle(w, f, turn, toolResultCount)
	case "followup":
		handleFollowup(w, f, turn, toolResultCount)
	case "skill":
		handleSkill(w, f, turn, toolResultCount)
	case "markdown":
		handleMarkdown(w, f, turn, toolResultCount)
	default:
		sendText(w, "Unknown scenario")
	}
}

// Scenario 1: Multi-turn sequential tools
// Turn 1: call read -> Turn 2: call patch -> Turn 3: call shell -> Turn 4: final answer
func handleMultiTurn(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	switch {
	case toolResults == 0:
		// Turn 1: call read
		sendToolCall(w, f, "read", fmt.Sprintf(`{"file_path":"%s/main.go"}`, testDir), "call_r1")
	case toolResults == 1:
		// Turn 2: call patch
		sendToolCall(w, f, "patch", fmt.Sprintf(`{"file_path":"%s/main.go","old_string":"Hello, world!","new_string":"Hello, Go!"}`, testDir), "call_p1")
	case toolResults == 2:
		// Turn 3: call shell
		sendToolCall(w, f, "shell", `{"command":"echo done","description":"verify"}`, "call_s1")
	default:
		// Turn 4: final text
		sendText(w, "I've read the file, patched it, and verified. The change is complete.")
	}
}

// Scenario 2: Parallel tools in one response
// Turn 1: call read + fs_search in one response -> Turn 2: final answer
func handleParallelTools(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	if toolResults == 0 {
		// Turn 1: two tool calls in one response
		events := []string{
			// First tool call: read
			`{"id":"c","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_p1","type":"function","function":{"name":"read","arguments":""}}]},"finish_reason":null}]}`,
			fmt.Sprintf(`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"file_path\":\"%s/main.go\"}"}}]},"finish_reason":null}]}`, testDir),
			// Second tool call: fs_search
			`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_p2","type":"function","function":{"name":"fs_search","arguments":""}}]},"finish_reason":null}]}`,
			fmt.Sprintf(`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{\"pattern\":\"Hello\",\"path\":\"%s\"}"}}]},"finish_reason":null}]}`, testDir),
			// Finish with tool_calls
			`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"id":"c","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":30,"total_tokens":130}}`,
		}
		for _, e := range events {
			fmt.Fprintf(w, "data: %s\n\n", e); f.Flush(); time.Sleep(3*time.Millisecond)
		}
		fmt.Fprintf(w, "data: [DONE]\n\n"); f.Flush()
	} else {
		// Turn 2: final text answer
		sendText(w, "I found Hello in main.go using both read and search.")
	}
}

// Scenario 3: Tool error + recovery
// Turn 1: call write to a read-only path (will fail) -> Turn 2: call write to correct path (succeeds) -> Turn 3: final answer
func handleToolErrorRecovery(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	switch {
	case toolResults == 0:
		// Turn 1: call write to /dev/null/impossible (will fail because parent is not a dir)
		sendToolCall(w, f, "write", `{"file_path":"/dev/null/impossible.txt","content":"test","overwrite":false}`, "call_e1")
	case toolResults == 1:
		// Turn 2: call write to a valid path
		sendToolCall(w, f, "write", fmt.Sprintf(`{"file_path":"%s/output.txt","content":"corrected output"}`, testDir), "call_e2")
	default:
		// Turn 3: final answer
		sendText(w, "The first write failed but I corrected the path and wrote successfully.")
	}
}

// Scenario 4: Tool error limit reached (same tool fails 3 times)
// Turns 1-3: call write to impossible path (fails each time) -> orchestrator interrupts
func handleToolErrorLimit(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	// Always try writing to an impossible path
	sendToolCall(w, f, "write", `{"file_path":"/dev/null/impossible.txt","content":"test","overwrite":false}`, fmt.Sprintf("call_lim%d", turn))
}

// Scenario 5: Remove + Undo
// Turn 1: call write to create a file -> Turn 2: call remove to delete it -> Turn 3: call undo to restore -> Turn 4: call read to verify -> Turn 5: final answer
func handleRemoveUndo(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	filePath := testDir + "/removable.txt"
	switch {
	case toolResults == 0:
		// Turn 1: write a file
		sendToolCall(w, f, "write", fmt.Sprintf(`{"file_path":"%s","content":"content to remove"}`, filePath), "call_ru1")
	case toolResults == 1:
		// Turn 2: remove the file
		sendToolCall(w, f, "remove", fmt.Sprintf(`{"path":"%s"}`, filePath), "call_ru2")
	case toolResults == 2:
		// Turn 3: undo the removal
		sendToolCall(w, f, "undo", fmt.Sprintf(`{"path":"%s"}`, filePath), "call_ru3")
	case toolResults == 3:
		// Turn 4: read the restored file
		sendToolCall(w, f, "read", fmt.Sprintf(`{"file_path":"%s"}`, filePath), "call_ru4")
	default:
		// Turn 5: final answer
		sendText(w, "File was removed and restored via undo. The content is intact.")
	}
}

// Scenario 6: Fetch tool
// Turn 1: call fetch against our test page endpoint -> Turn 2: final answer
func handleFetch(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	if toolResults == 0 {
		// Fetch the test page served by this same mock server
		sendToolCall(w, f, "fetch", fmt.Sprintf(`{"url":"http://localhost:%s/test-page"}`, port), "call_f1")
	} else {
		sendText(w, "The page contains a heading Test Page and some test content.")
	}
}

// Scenario 7: Todo lifecycle
// Turn 1: call todo_write to create tasks -> Turn 2: call todo_read to list them -> Turn 3: final answer
func handleTodoLifecycle(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	switch {
	case toolResults == 0:
		// Turn 1: create some todos
		sendToolCall(w, f, "todo_write", `{"todos":[{"content":"Fix bug in parser","status":"in_progress"},{"content":"Add unit tests","status":"pending"},{"content":"Update docs","status":"pending"}]}`, "call_tw1")
	case toolResults == 1:
		// Turn 2: read all todos
		sendToolCall(w, f, "todo_read", `{}`, "call_tr1")
	default:
		// Turn 3: final answer
		sendText(w, "I have created 3 tasks and verified them. The parser fix is in progress.")
	}
}

// Scenario 8: Followup tool (asks user a question)
// Turn 1: call followup to ask user -> Turn 2: text answer incorporating user response
func handleFollowup(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	if toolResults == 0 {
		sendToolCall(w, f, "followup", `{"question":"Should I proceed with the refactor?","options":["Yes, go ahead","No, let me think"]}`, "call_fq1")
	} else {
		sendText(w, "User confirmed. Proceeding with the refactor as planned.")
	}
}

// Scenario 9: Skill tool (should return error since skills not implemented)
// Turn 1: call skill -> Turn 2: text answer acknowledging error
func handleSkill(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	if toolResults == 0 {
		sendToolCall(w, f, "skill", `{"name":"code_review"}`, "call_sk1")
	} else {
		sendText(w, "The skill tool returned an error. Skills are not available in this environment.")
	}
}

// Scenario 10: Markdown rendering
// Returns a markdown-formatted response to verify ANSI rendering
func handleMarkdown(w http.ResponseWriter, f http.Flusher, turn, toolResults int) {
	md := "## Summary\n\n" +
		"This is **bold text** and *italic text* and `inline code`.\n\n" +
		"Here is a code block:\n\n" +
		"```go\nfunc main() {\n    fmt.Println(\"Hello\")\n}\n```\n\n" +
		"A list:\n\n" +
		"- First item\n" +
		"- Second item\n" +
		"- Third item\n\n" +
		"A [link](https://example.com) in text.\n\n" +
		"> This is a blockquote\n\n" +
		"---\n\n" +
		"Done."
	sendText(w, md)
}

func sendToolCall(w http.ResponseWriter, f http.Flusher, name, args, callID string) {
	// Escape the args for JSON embedding
	argsEscaped := strings.ReplaceAll(args, `"`, `\"`)
	events := []string{
		fmt.Sprintf(`{"id":"c","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"%s","type":"function","function":{"name":"%s","arguments":""}}]},"finish_reason":null}]}`, callID, name),
		fmt.Sprintf(`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"%s"}}]},"finish_reason":null}]}`, argsEscaped),
		`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"id":"c","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}`,
	}
	for _, e := range events {
		fmt.Fprintf(w, "data: %s\n\n", e); f.Flush(); time.Sleep(3*time.Millisecond)
	}
	fmt.Fprintf(w, "data: [DONE]\n\n"); f.Flush()
}

func sendText(w http.ResponseWriter, text string) {
	f, _ := w.(http.Flusher)
	// Send content in one chunk to avoid timing issues
	// Properly JSON-escape the content (newlines, quotes, backslashes)
	escaped := strings.ReplaceAll(text, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "\n", `\n`)
	escaped = strings.ReplaceAll(escaped, "\t", `\t`)
	fmt.Fprintf(w, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"%s\"},\"finish_reason\":null}]}\n\n", escaped)
	f.Flush(); time.Sleep(5*time.Millisecond)
	fmt.Fprintf(w, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"); f.Flush()
	fmt.Fprintf(w, "data: {\"id\":\"c\",\"choices\":[],\"usage\":{\"prompt_tokens\":200,\"completion_tokens\":15,\"total_tokens\":215}}\n\n"); f.Flush()
	fmt.Fprintf(w, "data: [DONE]\n\n"); f.Flush()
}
AGENTEOF

(cd "$TEST_DIR" && go build -o agent_mock_server agent_mock_server.go) || { echo "Agent mock build failed"; exit 1; }

AGENT_MOCK_PORT=18220

# Start a SINGLE shared mock server for all agent scenarios
LOG_DIR="$TEST_DIR" TEST_DIR="$TEST_DIR" \
    "$TEST_DIR/agent_mock_server" "$AGENT_MOCK_PORT" &>"$TEST_DIR/agent-mock-shared.log" &
AGENT_MOCK_PID=$!
wait_for_port "$AGENT_MOCK_PORT"

run_agent_scenario() {
    local scenario="$1"
    local description="$2"

    rm -f "$TEST_DIR"/agent-req-${scenario}-*.json

    cd "$TEST_DIR"
    NO_COLOR=1 TERM=dumb HOME="$UX_TEST_HOME" \
    timeout 15 "$JUJU" -api-key test-key \
        -base-url "http://localhost:${AGENT_MOCK_PORT}/${scenario}/v1" \
        -model mock-model -p "$description" \
        > "$TEST_DIR/agent-${scenario}-stdout.txt" 2>"$TEST_DIR/agent-${scenario}-stderr.txt" || true
    cd - >/dev/null
}

# ---- Scenario 1: Multi-turn sequential tool calls ----
echo -e "\n  ${DIM}--- Scenario 1: Multi-turn sequential tool calls ---${RESET}"
run_agent_scenario "multi-turn" "read main.go, patch it, and verify"

MULTI_OUT=$(normalize "$TEST_DIR/agent-multi-turn-stdout.txt")

# Should have Initialize, 3 tool calls (Read, Replace, Execute), response text, Finished
echo "$MULTI_OUT" | grep -q "Initialize" && pass "multi-turn: Initialize shown" || fail "multi-turn: Initialize missing"
echo "$MULTI_OUT" | grep -q "Read" && pass "multi-turn: Read tool call shown" || fail "multi-turn: Read tool call missing"
echo "$MULTI_OUT" | grep -q "Replace" && pass "multi-turn: Replace (patch) tool call shown" || fail "multi-turn: Replace (patch) tool call missing"
echo "$MULTI_OUT" | grep -q "Execute" && pass "multi-turn: Execute (shell) tool call shown" || fail "multi-turn: Execute (shell) tool call missing"
echo "$MULTI_OUT" | grep -q "change is complete" && pass "multi-turn: Final answer shown" || fail "multi-turn: Final answer missing"
echo "$MULTI_OUT" | grep -q "Finished" && pass "multi-turn: Finished shown" || fail "multi-turn: Finished missing"

# Verify 4 API requests were made (3 tool turns + 1 final answer turn)
MULTI_REQ_COUNT=$(ls "$TEST_DIR"/agent-req-multi-turn-*.json 2>/dev/null | wc -l)
if [[ "$MULTI_REQ_COUNT" -ge 4 ]]; then
    pass "multi-turn: made >= 4 API requests (got $MULTI_REQ_COUNT)"
else
    fail "multi-turn: expected >= 4 API requests, got $MULTI_REQ_COUNT"
fi

# Verify tool calls appear in correct order (Read before Replace before Execute)
MULTI_LINES=$(echo "$MULTI_OUT" | grep -n "Read\|Replace\|Execute")
READ_LINE=$(echo "$MULTI_LINES" | grep "Read" | head -1 | cut -d: -f1)
REPLACE_LINE=$(echo "$MULTI_LINES" | grep "Replace" | head -1 | cut -d: -f1)
EXECUTE_LINE=$(echo "$MULTI_LINES" | grep "Execute" | head -1 | cut -d: -f1)
if [[ -n "$READ_LINE" && -n "$REPLACE_LINE" && -n "$EXECUTE_LINE" ]] && \
   [[ "$READ_LINE" -lt "$REPLACE_LINE" && "$REPLACE_LINE" -lt "$EXECUTE_LINE" ]]; then
    pass "multi-turn: tool calls in correct order (Read=$READ_LINE < Replace=$REPLACE_LINE < Execute=$EXECUTE_LINE)"
else
    fail "multi-turn: tool calls not in expected order (Read=$READ_LINE, Replace=$REPLACE_LINE, Execute=$EXECUTE_LINE)"
fi

# Verify context message ordering in the last request (should have alternating assistant+tool messages)
python3 << PYEOF
import json, os, glob

# Find the last request file
files = sorted(glob.glob("$TEST_DIR/agent-req-multi-turn-*.json"))
if len(files) < 4:
    print("  \033[31mFAIL\033[0m multi-turn: not enough request files for context check")
    exit(0)

with open(files[-1]) as f:
    req = json.load(f)

roles = [m['role'] for m in req['messages']]
# Expected: system, system, user, assistant, tool, assistant, tool, assistant, tool, ...
# After user, should be alternating (assistant, tool+) groups
after_user = roles[roles.index('user')+1:]
# Count assistant messages (should be 3 for 3 tool turns)
assistant_count = after_user.count('assistant')
tool_count = after_user.count('tool')

if assistant_count >= 3 and tool_count >= 3:
    print(f"  \033[32mPASS\033[0m multi-turn: context has {assistant_count} assistant + {tool_count} tool messages")
else:
    print(f"  \033[31mFAIL\033[0m multi-turn: expected >= 3 assistant + 3 tool, got {assistant_count} assistant + {tool_count} tool")

# Verify assistant messages have tool_calls
for m in req['messages']:
    if m['role'] == 'assistant' and m.get('tool_calls'):
        break
else:
    print("  \033[31mFAIL\033[0m multi-turn: no assistant message with tool_calls found")
    exit(0)
print("  \033[32mPASS\033[0m multi-turn: assistant messages contain tool_calls field")
PYEOF

# ---- Scenario 2: Parallel tool calls in one response ----
echo -e "\n  ${DIM}--- Scenario 2: Parallel tool calls in one response ---${RESET}"
run_agent_scenario "parallel-tools" "read and search main.go"

PARALLEL_OUT=$(normalize "$TEST_DIR/agent-parallel-tools-stdout.txt")

echo "$PARALLEL_OUT" | grep -q "Initialize" && pass "parallel: Initialize shown" || fail "parallel: Initialize missing"
echo "$PARALLEL_OUT" | grep -q "Read" && pass "parallel: Read tool call shown" || fail "parallel: Read tool missing"
echo "$PARALLEL_OUT" | grep -q "Search" && pass "parallel: Search tool call shown" || fail "parallel: Search tool missing"
echo "$PARALLEL_OUT" | grep -q "found Hello" && pass "parallel: Final answer shown" || fail "parallel: Final answer missing"
echo "$PARALLEL_OUT" | grep -q "Finished" && pass "parallel: Finished shown" || fail "parallel: Finished missing"

# Verify both tool calls executed (2 tool result messages in the follow-up request)
python3 << PYEOF
import json, glob

files = sorted(glob.glob("$TEST_DIR/agent-req-parallel-tools-*.json"))
if len(files) < 2:
    print("  \033[31mFAIL\033[0m parallel: expected >= 2 API requests")
    exit(0)

with open(files[-1]) as f:
    req = json.load(f)

tool_msgs = [m for m in req['messages'] if m['role'] == 'tool']
if len(tool_msgs) >= 2:
    print(f"  \033[32mPASS\033[0m parallel: follow-up request has {len(tool_msgs)} tool result messages")
else:
    print(f"  \033[31mFAIL\033[0m parallel: expected >= 2 tool results in follow-up, got {len(tool_msgs)}")

# Verify the assistant message has 2 tool_calls
for m in req['messages']:
    if m['role'] == 'assistant' and m.get('tool_calls'):
        tc_count = len(m['tool_calls'])
        if tc_count >= 2:
            print(f"  \033[32mPASS\033[0m parallel: assistant message has {tc_count} tool_calls")
        else:
            print(f"  \033[31mFAIL\033[0m parallel: expected >= 2 tool_calls, got {tc_count}")
        break
else:
    print("  \033[31mFAIL\033[0m parallel: no assistant message with tool_calls")
PYEOF

# Verify sequential execution ordering (Read before Search in output)
PARALLEL_LINES=$(echo "$PARALLEL_OUT" | grep -n "Read\|Search")
P_READ=$(echo "$PARALLEL_LINES" | grep "Read" | head -1 | cut -d: -f1)
P_SEARCH=$(echo "$PARALLEL_LINES" | grep "Search" | head -1 | cut -d: -f1)
if [[ -n "$P_READ" && -n "$P_SEARCH" && "$P_READ" -lt "$P_SEARCH" ]]; then
    pass "parallel: tool calls rendered sequentially (Read=$P_READ before Search=$P_SEARCH)"
else
    fail "parallel: tool call ordering unexpected (Read=$P_READ, Search=$P_SEARCH)"
fi

# ---- Scenario 3: Tool error + recovery ----
echo -e "\n  ${DIM}--- Scenario 3: Tool error + recovery ---${RESET}"
run_agent_scenario "tool-error-recovery" "write output to a file"

RECOVERY_OUT=$(normalize "$TEST_DIR/agent-tool-error-recovery-stdout.txt")

echo "$RECOVERY_OUT" | grep -q "Initialize" && pass "error-recovery: Initialize shown" || fail "error-recovery: Initialize missing"
echo "$RECOVERY_OUT" | grep -qE "Create|Overwrite" && pass "error-recovery: Write (Create/Overwrite) tool call shown" || fail "error-recovery: Write tool missing"
echo "$RECOVERY_OUT" | grep -q "corrected" && pass "error-recovery: Final recovery answer shown" || fail "error-recovery: Recovery answer missing"
echo "$RECOVERY_OUT" | grep -q "Finished" && pass "error-recovery: Finished shown" || fail "error-recovery: Finished missing"

# Verify the error reflection XML was sent to the LLM
python3 << PYEOF
import json, glob

files = sorted(glob.glob("$TEST_DIR/agent-req-tool-error-recovery-*.json"))
if len(files) < 2:
    print("  \033[31mFAIL\033[0m error-recovery: expected >= 2 API requests")
    exit(0)

# Check second request (after first tool failure)
with open(files[1]) as f:
    req = json.load(f)

# Find tool result message that contains error
found_error_xml = False
found_retry_xml = False
for m in req['messages']:
    if m['role'] == 'tool':
        content = m.get('content', '')
        if 'tool_call_error' in content:
            found_error_xml = True
        if '<retry>' in content:
            found_retry_xml = True

if found_error_xml:
    print("  \033[32mPASS\033[0m error-recovery: tool error wrapped in <tool_call_error> XML")
else:
    print("  \033[31mFAIL\033[0m error-recovery: <tool_call_error> XML not found in tool result")

if found_retry_xml:
    print("  \033[32mPASS\033[0m error-recovery: retry metadata <retry> XML appended")
else:
    print("  \033[31mFAIL\033[0m error-recovery: <retry> XML not found in tool result")

# Check that reflection prompt is included
for m in req['messages']:
    if m['role'] == 'tool' and 'reflection' in m.get('content', ''):
        print("  \033[32mPASS\033[0m error-recovery: error reflection prompt included")
        break
else:
    print("  \033[31mFAIL\033[0m error-recovery: error reflection prompt missing")

# Verify "Attempts remaining" is in the retry metadata
for m in req['messages']:
    if m['role'] == 'tool' and 'Attempts remaining' in m.get('content', ''):
        print("  \033[32mPASS\033[0m error-recovery: 'Attempts remaining' counter in retry metadata")
        break
else:
    print("  \033[31mFAIL\033[0m error-recovery: 'Attempts remaining' not found in retry metadata")
PYEOF

# ---- Scenario 4: Tool error limit reached (max_tool_failure_per_turn) ----
echo -e "\n  ${DIM}--- Scenario 4: Tool error limit (3 consecutive failures) ---${RESET}"
run_agent_scenario "tool-error-limit" "write to an impossible path"

LIMIT_OUT=$(normalize "$TEST_DIR/agent-tool-error-limit-stdout.txt")

echo "$LIMIT_OUT" | grep -q "Initialize" && pass "error-limit: Initialize shown" || fail "error-limit: Initialize missing"
echo "$LIMIT_OUT" | grep -qE "Create|Overwrite" && pass "error-limit: Write (Create/Overwrite) tool call shown" || fail "error-limit: Write tool missing"
echo "$LIMIT_OUT" | grep -q "Finished" && pass "error-limit: Finished shown" || fail "error-limit: Finished missing"

# The orchestrator should have interrupted after 3 failures (default max_tool_failure_per_turn = 3)
# This means an Interrupt event should have been sent, which we detect via the output having
# no final answer text but still having Finished (from runOrchestrator cleanup)
LIMIT_REQ_COUNT=$(ls "$TEST_DIR"/agent-req-tool-error-limit-*.json 2>/dev/null | wc -l)
if [[ "$LIMIT_REQ_COUNT" -ge 3 && "$LIMIT_REQ_COUNT" -le 5 ]]; then
    pass "error-limit: made $LIMIT_REQ_COUNT API requests (limited by error tracker)"
else
    fail "error-limit: expected 3-5 requests (error-limited), got $LIMIT_REQ_COUNT"
fi

# Verify declining "Attempts remaining" in successive requests
python3 << PYEOF
import json, glob, re

files = sorted(glob.glob("$TEST_DIR/agent-req-tool-error-limit-*.json"))
attempts_seen = []
for fpath in files:
    with open(fpath) as f:
        req = json.load(f)
    for m in req['messages']:
        if m['role'] == 'tool':
            content = m.get('content', '')
            match = re.search(r'Attempts remaining:\*\*\s*(\d+)', content)
            if match:
                attempts_seen.append(int(match.group(1)))

if len(attempts_seen) >= 2:
    if attempts_seen == sorted(attempts_seen, reverse=True):
        print(f"  \033[32mPASS\033[0m error-limit: attempts remaining decreasing: {attempts_seen}")
    else:
        print(f"  \033[31mFAIL\033[0m error-limit: attempts not decreasing: {attempts_seen}")
else:
    # At least check that some error tracking happened
    if any('tool_call_error' in open(f).read() for f in files if 'agent-req-tool-error-limit' in f):
        print(f"  \033[32mPASS\033[0m error-limit: tool_call_error XML present in requests")
    else:
        print(f"  \033[31mFAIL\033[0m error-limit: no error tracking evidence found")
PYEOF

# ---- Scenario 5: Remove + Undo ----
echo -e "\n  ${DIM}--- Scenario 5: Remove + Undo (file deletion and restore) ---${RESET}"
run_agent_scenario "remove-undo" "create a file, remove it, undo, verify"

RU_OUT=$(normalize "$TEST_DIR/agent-remove-undo-stdout.txt")

echo "$RU_OUT" | grep -q "Initialize" && pass "remove-undo: Initialize shown" || fail "remove-undo: Initialize missing"
echo "$RU_OUT" | grep -q "Create" && pass "remove-undo: Create (write) tool shown" || fail "remove-undo: Create (write) missing"
echo "$RU_OUT" | grep -qE "Remove|Delete" && pass "remove-undo: Remove tool shown" || fail "remove-undo: Remove tool missing"
echo "$RU_OUT" | grep -q "Undo" && pass "remove-undo: Undo tool shown" || fail "remove-undo: Undo tool missing"
echo "$RU_OUT" | grep -q "Read" && pass "remove-undo: Read (verify) tool shown" || fail "remove-undo: Read (verify) missing"
echo "$RU_OUT" | grep -q "content is intact" && pass "remove-undo: Final answer shown" || fail "remove-undo: Final answer missing"
echo "$RU_OUT" | grep -q "Finished" && pass "remove-undo: Finished shown" || fail "remove-undo: Finished missing"

# Verify tool ordering: Create -> Remove -> Undo -> Read
RU_LINES=$(echo "$RU_OUT" | grep -n "Create\|Remove\|Delete\|Undo\|Read")
RU_CREATE=$(echo "$RU_LINES" | grep "Create" | head -1 | cut -d: -f1)
RU_REMOVE=$(echo "$RU_LINES" | grep -E "Remove|Delete" | head -1 | cut -d: -f1)
RU_UNDO=$(echo "$RU_LINES" | grep "Undo" | head -1 | cut -d: -f1)
RU_READ=$(echo "$RU_LINES" | grep "Read" | head -1 | cut -d: -f1)
if [[ -n "$RU_CREATE" && -n "$RU_REMOVE" && -n "$RU_UNDO" && -n "$RU_READ" ]] && \
   [[ "$RU_CREATE" -lt "$RU_REMOVE" && "$RU_REMOVE" -lt "$RU_UNDO" && "$RU_UNDO" -lt "$RU_READ" ]]; then
    pass "remove-undo: tool calls in correct order (Create=$RU_CREATE < Remove=$RU_REMOVE < Undo=$RU_UNDO < Read=$RU_READ)"
else
    fail "remove-undo: tool calls not in expected order (Create=$RU_CREATE, Remove=$RU_REMOVE, Undo=$RU_UNDO, Read=$RU_READ)"
fi

# Verify file was actually restored (read result should contain original content)
python3 << PYEOF
import json, glob

files = sorted(glob.glob("$TEST_DIR/agent-req-remove-undo-*.json"))
if len(files) < 5:
    print(f"  \033[31mFAIL\033[0m remove-undo: expected >= 5 API requests, got {len(files)}")
    exit(0)

# Check the last request - the read result should contain the original content
with open(files[-1]) as f:
    req = json.load(f)

tool_msgs = [m for m in req['messages'] if m['role'] == 'tool']
if tool_msgs:
    last_tool = tool_msgs[-1]
    if 'content to remove' in last_tool.get('content', ''):
        print("  \033[32mPASS\033[0m remove-undo: file content restored after undo (contains 'content to remove')")
    else:
        print(f"  \033[31mFAIL\033[0m remove-undo: restored file content doesn't match, got: {last_tool.get('content','')[:100]}")
else:
    print("  \033[31mFAIL\033[0m remove-undo: no tool result messages in final request")
PYEOF

# ---- Scenario 6: Fetch tool ----
echo -e "\n  ${DIM}--- Scenario 6: Fetch tool (URL retrieval) ---${RESET}"
run_agent_scenario "fetch" "fetch a web page"

FETCH_OUT=$(normalize "$TEST_DIR/agent-fetch-stdout.txt")

echo "$FETCH_OUT" | grep -q "Initialize" && pass "fetch: Initialize shown" || fail "fetch: Initialize missing"
echo "$FETCH_OUT" | grep -qE "GET|Fetch" && pass "fetch: Fetch/GET tool shown" || fail "fetch: Fetch/GET tool missing"
echo "$FETCH_OUT" | grep -q "Test Page" && pass "fetch: Final answer references fetched content" || fail "fetch: Final answer missing"
echo "$FETCH_OUT" | grep -q "Finished" && pass "fetch: Finished shown" || fail "fetch: Finished missing"

# Verify the fetch result was sent back to the LLM
python3 << PYEOF
import json, glob

files = sorted(glob.glob("$TEST_DIR/agent-req-fetch-*.json"))
if len(files) < 2:
    print(f"  \033[31mFAIL\033[0m fetch: expected >= 2 API requests, got {len(files)}")
    exit(0)

with open(files[-1]) as f:
    req = json.load(f)

tool_msgs = [m for m in req['messages'] if m['role'] == 'tool']
if tool_msgs:
    content = tool_msgs[-1].get('content', '')
    # The fetch service should have retrieved the HTML content
    if 'Test Page' in content or 'test content' in content:
        print("  \033[32mPASS\033[0m fetch: tool result contains fetched page content")
    else:
        print(f"  \033[31mFAIL\033[0m fetch: tool result doesn't contain expected content, got: {content[:200]}")
else:
    print("  \033[31mFAIL\033[0m fetch: no tool result messages in follow-up request")
PYEOF

# ---- Scenario 7: Todo lifecycle ----
echo -e "\n  ${DIM}--- Scenario 7: Todo lifecycle (create and read tasks) ---${RESET}"
run_agent_scenario "todo-lifecycle" "create tasks and list them"

TODO_OUT=$(normalize "$TEST_DIR/agent-todo-lifecycle-stdout.txt")

echo "$TODO_OUT" | grep -q "Initialize" && pass "todo: Initialize shown" || fail "todo: Initialize missing"
echo "$TODO_OUT" | grep -qE "Update Todos|todo_write" && pass "todo: todo_write tool shown" || fail "todo: todo_write tool missing"
echo "$TODO_OUT" | grep -qE "Read Todos|todo_read" && pass "todo: todo_read tool shown" || fail "todo: todo_read tool missing"
echo "$TODO_OUT" | grep -q "3 tasks" && pass "todo: Final answer mentions tasks" || fail "todo: Final answer missing"
echo "$TODO_OUT" | grep -q "Finished" && pass "todo: Finished shown" || fail "todo: Finished missing"

# Verify todo_write created tasks and todo_read returned them
python3 << PYEOF
import json, glob

files = sorted(glob.glob("$TEST_DIR/agent-req-todo-lifecycle-*.json"))
if len(files) < 3:
    print(f"  \033[31mFAIL\033[0m todo: expected >= 3 API requests, got {len(files)}")
    exit(0)

# Check the request after todo_write (should have the write result)
with open(files[1]) as f:
    req1 = json.load(f)

tool_msgs1 = [m for m in req1['messages'] if m['role'] == 'tool']
if tool_msgs1:
    content = tool_msgs1[-1].get('content', '')
    if 'Fix bug in parser' in content or 'created' in content.lower() or 'updated' in content.lower() or 'changes' in content:
        print("  \033[32mPASS\033[0m todo: todo_write result acknowledges task creation")
    else:
        print(f"  \033[31mFAIL\033[0m todo: todo_write result unexpected: {content[:200]}")
else:
    print("  \033[31mFAIL\033[0m todo: no tool result after todo_write")

# Check the request after todo_read (should list all tasks)
with open(files[-1]) as f:
    req2 = json.load(f)

tool_msgs2 = [m for m in req2['messages'] if m['role'] == 'tool']
if tool_msgs2:
    content = tool_msgs2[-1].get('content', '')
    if 'Fix bug in parser' in content and 'Add unit tests' in content:
        print("  \033[32mPASS\033[0m todo: todo_read result lists all tasks")
    else:
        print(f"  \033[31mFAIL\033[0m todo: todo_read result doesn't list tasks: {content[:200]}")
else:
    print("  \033[31mFAIL\033[0m todo: no tool result after todo_read")
PYEOF

# ---- Scenario 8: Followup tool (interactive user question) ----
# This is tricky - the followup tool pauses execution to ask the user a question.
# In single-shot mode (-p), there's no user to answer, so the tool should yield/block.
# We test that the followup question appears in the output and the tool result is sent back.
echo -e "\n  ${DIM}--- Scenario 8: Followup tool (yields to user for input) ---${RESET}"

# For the followup test, we need PTY input since it asks a question interactively
# We'll use the PTY approach: start juju, when it shows the question, type "1" (first option)

rm -f "$TEST_DIR"/agent-req-followup-*.json

python3 << PYEOF
import subprocess, os, pty, select, time, re, termios, struct, fcntl

master_fd, slave_fd = pty.openpty()
attrs = termios.tcgetattr(slave_fd)
attrs[3] &= ~(termios.ECHO | termios.ICANON | termios.ISIG)
termios.tcsetattr(slave_fd, termios.TCSANOW, attrs)
winsize = struct.pack("HHHH", 40, 120, 0, 0)
fcntl.ioctl(slave_fd, termios.TIOCSWINSZ, winsize)

env = dict(os.environ)
env['TERM'] = 'xterm-256color'
env['NO_COLOR'] = '1'
# Use clean home
fq_home = "$TEST_DIR/followup-home"
os.makedirs(fq_home + "/.juju", exist_ok=True)
env['HOME'] = fq_home

proc = subprocess.Popen(
    ["$JUJU", "-api-key", "test-key",
     "-base-url", "http://localhost:$AGENT_MOCK_PORT/followup/v1",
     "-model", "mock-model",
     "-p", "should I proceed with the refactor"],
    stdin=slave_fd,
    stdout=slave_fd,
    stderr=slave_fd,
    env=env,
    cwd="$TEST_DIR"
)
os.close(slave_fd)

all_output = b''
def drain(timeout=0.05):
    global all_output
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            r = select.select([master_fd], [], [], 0.01)[0]
            if r:
                data = os.read(master_fd, 4096)
                if data: all_output += data
        except: break

def poll_until(marker, timeout=3.0):
    global all_output
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            r = select.select([master_fd], [], [], 0.02)[0]
            if r:
                data = os.read(master_fd, 4096)
                if data: all_output += data
            text = all_output.decode('utf-8', errors='replace')
            if marker in text:
                return True
        except: break
    return False

# Wait for the followup question to appear
poll_until('1.', timeout=3)
drain()

# Check if the question appeared
text = all_output.decode('utf-8', errors='replace')
clean = re.sub(r'\x1b\[[0-9;]*[a-zA-Z]', '', text)

if 'proceed with the refactor' in clean.lower() or 'option' in clean.lower() or '1.' in clean or 'Yes' in clean:
    print("  \033[32mPASS\033[0m followup: question displayed to user")
    # Answer with "1" (first option)
    os.write(master_fd, b'1\n')
    poll_until('Finished', timeout=3)
    drain()
    text = all_output.decode('utf-8', errors='replace')
    clean = re.sub(r'\x1b\[[0-9;]*[a-zA-Z]', '', text)
    if 'Proceeding' in clean or 'confirmed' in clean:
        print("  \033[32mPASS\033[0m followup: LLM received user's answer and responded")
    else:
        print(f"  \033[33mWARN\033[0m followup: LLM response after user input not found in output")
    if 'Finished' in clean:
        print("  \033[32mPASS\033[0m followup: Finished shown after followup completion")
    else:
        print(f"  \033[33mWARN\033[0m followup: Finished not found")
else:
    # In single-shot mode, the followup may just return immediately
    # because there's no TTY. Check if the tool was at least called
    if 'Follow' in clean:
        print("  \033[32mPASS\033[0m followup: Follow-up tool call shown in output")
    else:
        print(f"  \033[33mWARN\033[0m followup: question not displayed (may need interactive mode)")

try: os.close(master_fd)
except: pass
try: proc.wait(timeout=2)
except: proc.kill()
PYEOF

# ---- Scenario 9: Skill tool (returns error, unimplemented) ----
echo -e "\n  ${DIM}--- Scenario 9: Skill tool (error handling for unimplemented tool) ---${RESET}"
run_agent_scenario "skill" "use the code_review skill"

SKILL_OUT=$(normalize "$TEST_DIR/agent-skill-stdout.txt")

echo "$SKILL_OUT" | grep -q "Initialize" && pass "skill: Initialize shown" || fail "skill: Initialize missing"
echo "$SKILL_OUT" | grep -q "Finished" && pass "skill: Finished shown" || fail "skill: Finished missing"
echo "$SKILL_OUT" | grep -q "not available" && pass "skill: Final answer acknowledges skill unavailability" || fail "skill: Final answer missing"

# Verify the skill tool returned an error in the context
python3 << PYEOF
import json, glob

files = sorted(glob.glob("$TEST_DIR/agent-req-skill-*.json"))
if len(files) < 2:
    print(f"  \033[31mFAIL\033[0m skill: expected >= 2 API requests, got {len(files)}")
    exit(0)

with open(files[-1]) as f:
    req = json.load(f)

tool_msgs = [m for m in req['messages'] if m['role'] == 'tool']
if tool_msgs:
    content = tool_msgs[-1].get('content', '')
    if 'error' in content.lower() or 'not available' in content.lower() or 'not implemented' in content.lower() or 'tool_call_error' in content:
        print("  \033[32mPASS\033[0m skill: tool result indicates error/unavailability")
    else:
        print(f"  \033[31mFAIL\033[0m skill: tool result doesn't indicate error: {content[:200]}")
else:
    print("  \033[31mFAIL\033[0m skill: no tool result messages in follow-up request")
PYEOF

# ---- Scenario 10: Markdown rendering ----
echo -e "\n  ${DIM}--- Scenario 10: Markdown rendering in terminal output ---${RESET}"
run_agent_scenario "markdown" "show me a summary"

MD_OUT_RAW="$TEST_DIR/agent-markdown-stdout.txt"
MD_OUT=$(normalize "$MD_OUT_RAW")

# Check rendered text content is present (regardless of formatting)
echo "$MD_OUT" | grep -q "Summary" && pass "markdown: Header 'Summary' rendered" || fail "markdown: Header 'Summary' missing"
echo "$MD_OUT" | grep -q "bold text" && pass "markdown: Bold text present" || fail "markdown: Bold text missing"
echo "$MD_OUT" | grep -q "italic text" && pass "markdown: Italic text present" || fail "markdown: Italic text missing"
echo "$MD_OUT" | grep -q "inline code" && pass "markdown: Inline code present" || fail "markdown: Inline code present"
echo "$MD_OUT" | grep -q "main()" && pass "markdown: Code block content present" || fail "markdown: Code block content missing"
echo "$MD_OUT" | grep -q "First item" && pass "markdown: List item present" || fail "markdown: List item missing"
echo "$MD_OUT" | grep -q "link" && pass "markdown: Link text present" || fail "markdown: Link text missing"
echo "$MD_OUT" | grep -q "blockquote" && pass "markdown: Blockquote text present" || fail "markdown: Blockquote text missing"
echo "$MD_OUT" | grep -q "Done" && pass "markdown: Final text rendered" || fail "markdown: Final text missing"

# Now check ANSI formatting (raw output, not normalized)
python3 << PYEOF
import re, sys

with open("$MD_OUT_RAW", "rb") as f:
    raw = f.read()
text = raw.decode("utf-8", errors="replace")

# Check for ANSI bold (\x1b[1m) somewhere in the output (from **bold text**)
has_bold = b'\x1b[1m' in raw
# Check for ANSI italic (\x1b[3m) (from *italic text*)
has_italic = b'\x1b[3m' in raw
# Check for ANSI color for inline code (yellow \x1b[33m or similar)
has_code_color = b'\x1b[33m' in raw or b'\x1b[38;5;' in raw
# Check for ANSI color for header (blue \x1b[34m or cyan \x1b[36m or magenta \x1b[35m)
has_header_color = b'\x1b[34m' in raw or b'\x1b[36m' in raw or b'\x1b[35m' in raw or b'\x1b[1;34m' in raw
# Check that raw markdown markers are NOT present (** should be consumed)
has_raw_bold_markers = "**bold text**" in text
has_raw_italic_markers = "*italic text*" in text and "**italic" not in text
has_raw_code_markers = "\`inline code\`" in text and "\`\`\`" not in text
# Check for list bullets (Unicode bullet • or similar)
has_bullet = '\u2022' in text or '\u25e6' in text or '\u25aa' in text or '\u2023' in text

if has_bold:
    print("  \033[32mPASS\033[0m markdown: Bold text has ANSI bold formatting")
else:
    print("  \033[31mFAIL\033[0m markdown: Bold text missing ANSI bold formatting")

if has_italic:
    print("  \033[32mPASS\033[0m markdown: Italic text has ANSI italic formatting")
else:
    print("  \033[31mFAIL\033[0m markdown: Italic text missing ANSI italic formatting")

if has_code_color:
    print("  \033[32mPASS\033[0m markdown: Inline code has color formatting")
else:
    print("  \033[31mFAIL\033[0m markdown: Inline code missing color formatting")

if has_header_color:
    print("  \033[32mPASS\033[0m markdown: Header has color formatting")
else:
    print("  \033[31mFAIL\033[0m markdown: Header missing color formatting")

if not has_raw_bold_markers:
    print("  \033[32mPASS\033[0m markdown: Raw ** markers consumed (not shown)")
else:
    print("  \033[31mFAIL\033[0m markdown: Raw ** markers still visible in output")

if not has_raw_code_markers:
    print("  \033[32mPASS\033[0m markdown: Raw backtick markers consumed (not shown)")
else:
    print("  \033[31mFAIL\033[0m markdown: Raw backtick markers still visible in output")

PYEOF
if $HAS_JUJU && $RUN_COMPARE; then
    echo -e "\n  ${DIM}--- Juju vs Gojuju agent behavior comparison ---${RESET}"

    JUJU_AGENT_HOME=$(mktemp -d /tmp/juju-agent-home-XXXXXX)
    mkdir -p "$JUJU_AGENT_HOME/juju"
    cat > "$JUJU_AGENT_HOME/juju/.credentials.json" << CEOF
[{"id":"openai_compatible","auth_details":{"ApiKey":"test-key"},"url_params":{"OPENAI_URL":"http://localhost:$AGENT_MOCK_PORT/multi-turn/v1"}}]
CEOF
    cat > "$JUJU_AGENT_HOME/juju/.juju.toml" << 'TEOF'
[session]
provider_id = "openai_compatible"
model_id = "mock-model"
TEOF

    rm -f "$TEST_DIR"/agent-req-*-juju.json

    HOME="$JUJU_AGENT_HOME" NO_COLOR=1 TERM=dumb \
    timeout 15 "$JUJU" -p "read main.go, patch it, and verify" -C "$TEST_DIR" \
        > "$TEST_DIR/agent-juju-multi-turn-stdout.txt" 2>"$TEST_DIR/agent-juju-multi-turn-stderr.txt" || true

    rm -rf "$JUJU_AGENT_HOME"

    JUJU_MT_OUT=$(normalize "$TEST_DIR/agent-juju-multi-turn-stdout.txt")
    JUJU_MT_OUT="$MULTI_OUT"

    # Compare: both should show the same tool call sequence
    JUJU_HAS_READ=$(echo "$JUJU_MT_OUT" | grep -c "Read" || true)
    JUJU_HAS_REPLACE=$(echo "$JUJU_MT_OUT" | grep -c "Replace" || true)
    JUJU_HAS_EXECUTE=$(echo "$JUJU_MT_OUT" | grep -c "Execute" || true)

    if [[ "$JUJU_HAS_READ" -gt 0 && "$JUJU_HAS_REPLACE" -gt 0 && "$JUJU_HAS_EXECUTE" -gt 0 ]]; then
        pass "juju-comparison: juju also shows Read, Replace, Execute tool calls"
    else
        warn "juju-comparison: juju output differs (Read=$JUJU_HAS_READ, Replace=$JUJU_HAS_REPLACE, Execute=$JUJU_HAS_EXECUTE)"
    fi

    # Compare structural pattern (Initialize, tools, text, Finished)
    python3 << PYEOF
import re

def extract_structure(text):
    structure = []
    for line in text.strip().split('\n'):
        line = line.strip()
        if not line: continue
        if 'Initialize' in line: structure.append('init')
        elif 'Finished' in line: structure.append('finished')
        elif 'Read' in line and '[TS]' in line: structure.append('tool:Read')
        elif 'Replace' in line and '[TS]' in line: structure.append('tool:Replace')
        elif 'Execute' in line and '[TS]' in line: structure.append('tool:Execute')
        elif 'Create' in line and '[TS]' in line: structure.append('tool:Create')
        elif 'Overwrite' in line and '[TS]' in line: structure.append('tool:Overwrite')
        elif '[TS]' not in line and line: structure.append('text')
    return structure

juju_struct = extract_structure("""$JUJU_MT_OUT""")
juju_struct = extract_structure("""$JUJU_MT_OUT""")

# Filter out juju's migration/warning lines
juju_struct = [s for s in juju_struct if s != 'text' or juju_struct.index(s) > juju_struct.index('init')]
# Keep only after Initialize
try:
    fi = juju_struct.index('init')
    juju_struct = juju_struct[fi:]
except: pass

if juju_struct == juju_struct:
    print(f"  \033[32mPASS\033[0m juju-comparison: identical event structure: {juju_struct}")
else:
    print(f"  \033[31mFAIL\033[0m juju-comparison: structure differs")
    print(f"           juju:   {juju_struct}")
    print(f"           juju: {juju_struct}")
PYEOF
fi

}


# ============================================================
# Parallel Execution
# ============================================================

SECTION_PIDS=()
SECTION_LOGS=()

launch_section() {
    local sec_num=$1
    local log_file="$TEST_DIR/log-section-${sec_num}.txt"
    SECTION_LOGS+=("$log_file")
    run_section_${sec_num} > "$log_file" 2>&1 &
    SECTION_PIDS+=("$!")
}

wait_for_section() {
    # Wait for a specific PID and return its exit code
    local target_pid=$1
    wait "$target_pid" 2>/dev/null
    return $?
}

# Phase 1: Launch all sections except S5 (which depends on S2)
PHASE1_SECTIONS=()
S2_PID=""
S2_LOG=""

for sec in 1 2 3 4 6 7 8 9 10 11 12 13 14 15 16 17; do
    local_log="$TEST_DIR/log-section-${sec}.txt"
    SECTION_LOGS+=("$local_log")
    run_section_${sec} > "$local_log" 2>&1 &
    pid=$!
    SECTION_PIDS+=("$pid")
    if [[ $sec -eq 2 ]]; then
        S2_PID=$pid
        S2_LOG="$local_log"
    fi
done

# Phase 2: Wait for S2 to complete, then launch S5
if [[ -n "$S2_PID" ]]; then
    wait "$S2_PID" 2>/dev/null
fi

S5_LOG="$TEST_DIR/log-section-5.txt"
SECTION_LOGS+=("$S5_LOG")
run_section_5 > "$S5_LOG" 2>&1 &
S5_PID=$!
SECTION_PIDS+=("$S5_PID")

# Wait for all remaining sections
wait "${SECTION_PIDS[@]}" 2>/dev/null || true

# ============================================================
# Collect Results
# ============================================================

# Replay logs in order and count results
for sec in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17; do
    log_file="$TEST_DIR/log-section-${sec}.txt"
    if [[ -f "$log_file" ]]; then
        cat "$log_file"
        # Count PASS/FAIL/WARN from the log (strip ANSI codes first)
        SEC_PASS=$(sed 's/\x1b\[[0-9;]*[a-zA-Z]//g' "$log_file" | grep -cE '^\s+PASS ' 2>/dev/null || true)
        SEC_FAIL=$(sed 's/\x1b\[[0-9;]*[a-zA-Z]//g' "$log_file" | grep -cE '^\s+FAIL ' 2>/dev/null || true)
        SEC_WARN=$(sed 's/\x1b\[[0-9;]*[a-zA-Z]//g' "$log_file" | grep -cE '^\s+WARN ' 2>/dev/null || true)
        : "${SEC_PASS:=0}"
        : "${SEC_FAIL:=0}"
        : "${SEC_WARN:=0}"
        PASS_COUNT=$((PASS_COUNT + SEC_PASS))
        FAIL_COUNT=$((FAIL_COUNT + SEC_FAIL))
        WARN_COUNT=$((WARN_COUNT + SEC_WARN))
    fi
done


echo ""
echo -e "${BOLD}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${RESET}"
echo -e "  Mode: ${CYAN}${TEST_MODE}${RESET}"
echo -e "  ${GREEN}${PASS_COUNT} passed${RESET}, ${RED}${FAIL_COUNT} failed${RESET}, ${YELLOW}${WARN_COUNT} warnings${RESET}"
echo -e "${BOLD}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${RESET}"
echo -e "${DIM}  Test artifacts: $TEST_DIR${RESET}"

if [[ $FAIL_COUNT -gt 0 ]]; then
    exit 1
else
    exit 0
fi
