# Gojuju: Features to Adopt from Claude Code CLI

This document catalogs features present in the Claude Code CLI (sourcemap repo)
that are missing or incomplete in juju, with precise code references.

---

## 1. Sub-Agent Tool (AgentTool)

Claude Code has a dedicated sub-agent tool that spawns a nested agentic loop with
restricted (read-only) tools. The parent context window only sees the final summary,
not intermediate tool calls, which is the key mechanism for saving context space
during investigation.

**Sourcemap references:**
- `src/tools/AgentTool/AgentTool.tsx:36-208` -- full AgentTool implementation
- `src/tools/AgentTool/prompt.ts:1-40` -- sub-agent prompt and tool filtering
- `src/tools/AgentTool/constants.ts:1` -- tool name constant
- `src/query.ts:124-241` -- recursive agentic loop that sub-agents use
- `tools.go:724-788` -- Go port of RunSubAgent (reference implementation)
- `tools.go:266-281` -- tool name constants including Agent

**Gojuju gap:** No sub-agent tool exists. The orchestrator (`pkg/orchestrator/orchestrator.go:67-186`)
runs a single flat loop. There is no mechanism to delegate investigation to a nested
loop with restricted tools.

**Implementation notes:**
- Add a new tool kind in `pkg/tools/catalog.go:13-27`
- Register it in `pkg/cli/app.go:143-258`
- Create a nested orchestrator call that filters tools to read-only set
- Exclude the agent tool itself from the nested loop (prevent recursion)

---

## 2. Architect Tool (Planning-Only Sub-Loop)

Claude Code has an Architect tool that runs a sub-loop instructed to ONLY plan,
never write code. It uses a separate system prompt and a restricted tool set
(Bash, LS, Read, Write, Glob, Grep).

**Sourcemap references:**
- `src/tools/ArchitectTool/ArchitectTool.tsx` -- full implementation
- `src/tools/ArchitectTool/prompt.ts:1-12` -- architect system prompt
- `tools.go:794-872` -- Go port of RunArchitect (reference implementation)
- `tools.go:377-388` -- ArchitectSystemPrompt constant

**Gojuju gap:** No architect/planning tool exists. The only way to get planning
is to ask the model to think, but there is no structured sub-loop with restricted
tools and a planning-only system prompt.

---

## 3. Think Tool (No-Op Reasoning)

Claude Code has a Think tool that does nothing except log the model's thought process.
It exists to give the model a structured place to externalize complex reasoning.

**Sourcemap references:**
- `src/tools/ThinkTool/ThinkTool.tsx:1-40` -- implementation (no-op)
- `src/tools/ThinkTool/prompt.ts:1-12` -- usage description
- `tools.go:392-401` -- ThinkToolPrompt constant (Go port)

**Gojuju gap:** No think tool. The model can reason in its text output, but has
no explicit "think" tool to invoke. This is a simple addition since the tool does
nothing -- it just returns success.

---

## 4. Permission System

Claude Code has a sophisticated permission system: safe command allowlisting,
prefix-based wildcard matching, persistent per-project permission storage,
interactive approval prompts, and separate handling for file edit vs bash tools.

**Sourcemap references:**
- `src/permissions.ts:18-27` -- safe commands set (git status, git diff, etc.)
- `src/permissions.ts:29-59` -- bash command permission checking with prefix matching
- `src/permissions.ts:154-222` -- main permission check flow
- `src/permissions.ts:224-251` -- saving permissions to project config
- `src/permissions.ts:253-267` -- permission key generation (e.g., `Bash(npm:*)`)
- `src/hooks/useCanUseTool.ts` -- interactive permission prompt UI
- `tools.go:170-257` -- Go port of permission checking (reference)

**Gojuju gap:** No permission system at all. All tools execute without any
approval. See `pkg/orchestrator/orchestrator.go:315-331` -- `executeToolCalls`
runs tools directly without any permission check gate.

**Implementation notes:**
- Add a `PermissionCheckFunc` callback to `pkg/orchestrator/orchestrator.go:36`
- Call it before tool execution in `executeToolCallsSerial` (`pkg/orchestrator/orchestrator.go:386-423`)
- Store allowed tools in a per-project config file
- Implement interactive prompt via readline in `pkg/cli/app.go`

---

## 5. Prompt Cache Breakpoints

Claude Code applies `cache_control: ephemeral` markers to the last 2 messages
in each API call, and to all system prompt blocks. This enables Anthropic's
prompt caching to significantly reduce costs on repeated turns.

**Sourcemap references:**
- `compactions.go:420-427` -- ShouldAddCacheBreakpoint logic (last 2 messages)
- `compactions.go:768-784` -- BuildSystemPromptBlocks with cache_control
- `src/services/claude.ts` (line ~472-480) -- original TS implementation

**Gojuju gap:** The provider (`pkg/provider/provider.go:379-469`) builds OpenAI-format
requests without any cache control markers. The `buildRequest` method does not
add any caching hints.

**Implementation notes:**
- This is Anthropic-specific; only relevant if targeting the Anthropic API
- Would need a separate Anthropic provider or protocol detection

---

## 6. CLAUDE.md / Code Style Context

Claude Code reads `CLAUDE.md` files from the project directory (and parent
directories) to inject code style preferences and project-specific instructions
into the system context. It memoizes and caches this across the conversation.

**Sourcemap references:**
- `src/utils/style.ts:9-27` -- reads CLAUDE.md up the directory tree
- `src/context.ts:24-48` -- finds additional CLAUDE.md in subdirectories
- `src/context.ts:157-180` -- memoized context assembly (directoryStructure, gitStatus, codeStyle, claudeFiles, readme)
- `src/constants/prompts.ts:29-35` -- system prompt section about CLAUDE.md
- `compactions.go:796-900` -- Go port of ContextProvider (reference)

**Gojuju gap:** `buildSystemInfoBlock` (`pkg/cli/app.go:2070-2137`) includes
file listing and workspace extensions, but does NOT read CLAUDE.md files or inject
code style context. There is no equivalent of the `ContextProvider` with memoized
sections.

**Implementation notes:**
- Walk up from CWD looking for CLAUDE.md files
- Inject their contents as a context section in the system prompt
- Add caching/memoization to avoid re-reading on every turn
- Invalidate cache on `/compact`

---

## 7. Git Status Context in System Prompt

Claude Code injects a detailed git status snapshot (branch, main branch, status,
recent commits, user's recent commits) into the system context at conversation start.

**Sourcemap references:**
- `src/context.ts:85-152` -- getGitStatus with branch, mainBranch, status, log, authorLog
- `compactions.go:824-837` -- TruncateGitStatus (200-line limit)
- `compactions.go:807` -- FetchGitStatus function signature

**Gojuju gap:** `buildSystemInfoBlock` (`pkg/cli/app.go:2070-2137`) does not
include git status. While `gitBranch` (`pkg/cli/app.go:2161-2169`) is used in
the prompt line, it is not injected into the system prompt context.

**Implementation notes:**
- Run `git status --short`, `git log --oneline -n 5`, `git branch --show-current`
- Truncate status to 200 lines
- Inject as a `<context name="gitStatus">` block in the system prompt

---

## 8. README Context in System Prompt

Claude Code reads the project's README.md and injects it into the system context.

**Sourcemap references:**
- `src/context.ts:71-83` -- getReadme (memoized, reads README.md from CWD)
- `compactions.go:818-819` -- FetchReadme function signature

**Gojuju gap:** Not implemented. `buildSystemInfoBlock` does not read or inject README.

---

## 9. MCP (Model Context Protocol) Client

Claude Code has a full MCP client that connects to external tool servers (stdio or
SSE transport), discovers tools and prompts dynamically, and exposes them as
additional tools to the model.

**Sourcemap references:**
- `src/services/mcpClient.ts:1-559` -- full MCP client implementation
- `src/services/mcpClient.ts:224-281` -- server connection (stdio/SSE transports)
- `src/services/mcpClient.ts:397-436` -- dynamic tool discovery
- `src/services/mcpClient.ts:486-522` -- MCP prompt/command discovery
- `src/tools/MCPTool/MCPTool.tsx` -- MCP tool wrapper
- `src/services/mcpClient.ts:82-131` -- addMcpServer (project/global/mcprc scopes)

**Gojuju gap:** No MCP support at all. The tool registry (`pkg/tools/registry.go:1-95`)
only supports statically registered tools.

---

## 10. Memory Tools (MemoryRead / MemoryWrite)

Claude Code has memory tools that persist information across conversations in a
dedicated memory directory. Currently disabled (isEnabled: false) but implemented.

**Sourcemap references:**
- `src/tools/MemoryReadTool/MemoryReadTool.tsx:1-118` -- reads from MEMORY_DIR
- `src/tools/MemoryWriteTool/MemoryWriteTool.tsx:1-76` -- writes to MEMORY_DIR
- `tools.go:279-280` -- ToolNameMemoryRead/MemoryWrite constants

**Gojuju gap:** No memory tools. Cross-conversation state only exists through
session recordings (`pkg/domain/session_recording.go`, `pkg/domain/session_store.go`),
which store conversation history but not structured memory.

---

## 12. Bash Tool Timeout Support

Claude Code supports an optional timeout parameter for bash commands (default 30 min,
max 10 min configurable).

**Sourcemap references:**
- `src/tools/BashTool/prompt.ts:56` -- timeout documentation (up to 600000ms)
- `src/tools/BashTool/BashTool.tsx` -- timeout handling in call()

**Gojuju gap:** The `ShellInput` struct (`pkg/tools/catalog.go:117-124`) has no
timeout field. Shell execution (`pkg/services/shell/service.go`) uses the context
for cancellation but has no per-command timeout.

---

## 13. Persistent Shell Session

Claude Code runs bash commands in a persistent shell session where environment
variables, virtual environments, and working directory persist between commands.

**Sourcemap references:**
- `src/utils/PersistentShell.ts` -- persistent shell implementation
- `src/tools/BashTool/prompt.ts:59` -- "All commands share the same shell session"

**Gojuju gap:** Each shell command in `pkg/services/shell/service.go` spawns a
new process. State (env vars, venvs, directory) does not persist between calls.

---

## 14. Git Commit and PR Workflows

Claude Code has detailed, structured workflows for git commits and PR creation
baked into the BashTool prompt, including commit message formatting, pre-commit
hook handling, and `gh` CLI integration.

**Sourcemap references:**
- `src/tools/BashTool/prompt.ts:68-123` -- git commit workflow
- `src/tools/BashTool/prompt.ts:124-174` -- PR creation workflow

**Gojuju gap:** The shell tool description (`pkg/tools/catalog.go:374-422`)
has no guidance about git workflows. The `/commit` slash command
(`pkg/cli/app.go:1901-1903`) is a stub returning "not yet implemented".

---

## 15. Notebook Tools (NotebookRead / NotebookEdit)

Claude Code has dedicated tools for reading and editing Jupyter notebooks
with cell-level granularity.

**Sourcemap references:**
- `src/tools/NotebookReadTool/NotebookReadTool.tsx` -- reads .ipynb files
- `src/tools/NotebookReadTool/prompt.ts` -- notebook read prompt
- `src/tools/NotebookEditTool/NotebookEditTool.tsx` -- edits notebook cells
- `src/tools/NotebookEditTool/prompt.ts` -- notebook edit prompt
- `tools.go:274-275` -- ToolNameNotebookRead/NotebookEdit constants

**Gojuju gap:** No notebook tools. The read tool (`pkg/tools/catalog.go:317-328`)
mentions Jupyter as "read as plain JSON text" but provides no structured cell
editing.

---

## 16. Synthetic Message Handling

Claude Code tracks synthetic assistant messages (interrupts, cancellations,
rejections) and excludes them from token counting. This prevents inflated
context window usage after user interrupts.

**Sourcemap references:**
- `compactions.go:104-110` -- SyntheticAssistantMessages set (5 messages)
- `compactions.go:172-183` -- IsSynthetic() check
- `compactions.go:192-200` -- CountTokens skips synthetic messages
- `src/utils/messages.tsx` (line ~36-51) -- original TS synthetic messages

**Gojuju gap:** No synthetic message tracking. When the user cancels
(`pkg/cli/app.go:523-548`), the context is simply left as-is. The
`totalUsage` counter (`pkg/cli/app.go:1460-1462`) accumulates all usage
without filtering synthetic messages.

---

## 17. Message Normalization for API (Merge Consecutive Tool Results)

Claude Code merges consecutive user messages that contain tool_result blocks
into a single user message before sending to the API. This is required by the
Anthropic API.

**Sourcemap references:**
- `compactions.go:571-597` -- NormalizeMessagesForAPI
- `src/utils/messages.tsx` (line ~772-821) -- original TS implementation

**Gojuju gap:** The provider (`pkg/provider/provider.go:388-432`) converts
messages one-to-one. Tool results are sent as individual `role: "tool"` messages
(OpenAI format), which is correct for OpenAI but would not work with Anthropic.

---

## 18. Binary Feedback (A/B Testing Responses)

Claude Code can generate two responses in parallel and let the user pick the
better one (binary feedback). This is used for internal quality evaluation.

**Sourcemap references:**
- `src/query.ts:71-109` -- queryWithBinaryFeedback
- `src/components/binary-feedback/BinaryFeedback.tsx` -- UI component
- `src/components/binary-feedback/utils.ts` -- eligibility checks

**Gojuju gap:** Not implemented. Single response path only.

---

## 19. Cost Tracking

Claude Code tracks per-message cost in USD and includes it in the conversation
metadata.

**Sourcemap references:**
- `src/query.ts:34` -- `costUSD` field on Response type
- `src/query.ts:43` -- `costUSD` on AssistantMessage
- `src/commands/cost.ts` -- /cost command

**Gojuju gap:** Only raw token counts are tracked (`pkg/domain/usage.go:30-42`).
The `Usage` struct has a `Cost *float64` field but it is never populated.
No `/cost` command exists.

---

## 20. Max Output Tokens Per Model

Claude Code adjusts the max output tokens based on the model (8192 for Haiku/3.5,
20000 for others).

**Sourcemap references:**
- `compactions.go:405-414` -- GetMaxOutputTokens per model
- `src/services/claude.ts` (line ~940-948) -- original TS

**Gojuju gap:** Max tokens are passed through from agent config
(`pkg/domain/agent.go:17`) but there is no per-model adjustment.
The `MaxTokens` field in `Agent` is user-configured or nil.

---

## 21. Sticker Request Tool

Claude Code has a novelty StickerRequestTool that lets users request physical
Claude stickers.

**Sourcemap references:**
- `src/tools/StickerRequestTool/StickerRequestTool.tsx` -- implementation
- `src/tools/StickerRequestTool/prompt.ts` -- prompt
- `tools.go:276` -- ToolNameSticker constant

**Gojuju gap:** Not implemented (low priority, novelty feature).

---

## 22. File Read Max Output Size Enforcement

Claude Code enforces a 0.25 MB maximum on file content returned to the model.

**Sourcemap references:**
- `compactions.go:64-65` -- FileReadMaxOutputSize = 256 * 1024
- `compactions.go:330-357` -- TruncateFileLines with offset, limit, line truncation

**Gojuju gap:** The read tool implementation (`pkg/tools/read/implementation.go`)
reads files but the max output size enforcement may not match the 256KB limit
from Claude Code. The constants exist in `pkg/domain/context_window.go:32-36`
but enforcement should be verified.

---

## 23. Malicious Code Refusal

Claude Code's system prompt includes explicit instructions to refuse working on
malicious code, even if claimed to be educational.

**Sourcemap references:**
- `src/constants/prompts.ts:20-22` -- "IMPORTANT: Refuse to write code or explain code that may be used maliciously"
- `src/constants/prompts.ts:123-125` -- repeated malware refusal instruction

**Gojuju gap:** The system prompt in `pkg/cli/app.go:2267-2349` does not include
any malicious code refusal instructions.
