package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/dkropachev/juju/pkg/domain"
	"github.com/dkropachev/juju/pkg/provider"
	"github.com/dkropachev/juju/pkg/tools"
)

// ToolHandler is a function that executes a tool call and returns a result.
type ToolHandler func(ctx context.Context, toolCall domain.ToolCallFull) domain.ToolResult

// ResponseHandler receives streaming responses from the orchestrator.
type ResponseHandler func(resp domain.ChatResponse)

// Orchestrator manages the agent loop - sending messages to the LLM,
// executing tool calls, and managing conversation state.
type Orchestrator struct {
	provider               *provider.ChatCompletionProvider
	conversation           domain.Conversation
	environment            domain.Environment
	toolDefinitions        []domain.ToolDefinition
	initialToolChoice      *domain.ToolChoice
	clearInitialToolChoice bool
	agent                  domain.Agent
	errorTracker           domain.ToolErrorTracker
	toolHandler            ToolHandler
	responseHandler        ResponseHandler
	recorder               *domain.SessionRecorder
	requestObserver        func(*domain.Context)
	checkpoint             func()
	fallbackHandler        func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error)
	agentFallbackAttempts  int
}

// Config holds configuration for creating an Orchestrator.
type Config struct {
	Provider               *provider.ChatCompletionProvider
	Conversation           domain.Conversation
	Environment            domain.Environment
	ToolDefinitions        []domain.ToolDefinition
	InitialToolChoice      *domain.ToolChoice
	ClearInitialToolChoice bool
	Agent                  domain.Agent
	ToolHandler            ToolHandler
	ResponseHandler        ResponseHandler
	Recorder               *domain.SessionRecorder
	RequestObserver        func(*domain.Context)
	Checkpoint             func()
	FallbackHandler        func(ctx context.Context, req domain.FallbackRequest) (*domain.FallbackDecision, error)
}

// New creates a new Orchestrator from the given configuration.
func New(cfg Config) *Orchestrator {
	maxFailures := cfg.Agent.GetMaxToolFailurePerTurn()
	return &Orchestrator{
		provider:               cfg.Provider,
		conversation:           cfg.Conversation,
		environment:            cfg.Environment,
		toolDefinitions:        cfg.ToolDefinitions,
		initialToolChoice:      cfg.InitialToolChoice,
		clearInitialToolChoice: cfg.ClearInitialToolChoice,
		agent:                  cfg.Agent,
		errorTracker:           domain.NewToolErrorTracker(maxFailures),
		toolHandler:            cfg.ToolHandler,
		responseHandler:        cfg.ResponseHandler,
		recorder:               cfg.Recorder,
		requestObserver:        cfg.RequestObserver,
		checkpoint:             cfg.Checkpoint,
		fallbackHandler:        cfg.FallbackHandler,
	}
}

// Run executes the main agent loop. It sends the conversation context to the LLM,
// processes responses, executes tool calls, and repeats until the task is complete
// or limits are reached.
func (o *Orchestrator) Run(ctx context.Context) error {
	// Build the initial context from the conversation
	convCtx := o.buildContext()

	requestCount := 0
	maxRequests := o.agent.GetMaxRequestsPerTurn()

	shouldYield := false
	isComplete := false

	for !shouldYield {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// Record LLM request start
		if o.recorder != nil {
			o.recorder.RecordLLMRequestStart(requestCount, len(convCtx.Messages))
		}

		// Execute a chat turn with retry
		content, toolCalls, reasoning, usage, finishReason, err := o.executeChatTurnWithRetry(ctx, convCtx)
		if err != nil {
			return fmt.Errorf("chat turn failed: %w", err)
		}

		// Record LLM response
		if o.recorder != nil {
			o.recorder.RecordLLMResponseDone(content, toolCalls, reasoning, usage, finishReason)
		}
		o.runCheckpoint()

		// Determine if the task is complete
		// Turn is completed if finish_reason is 'stop' AND no tool calls.
		// Gemini models return stop as finish reason with tool calls, so we must check both.
		isComplete = finishReason != nil && *finishReason == domain.FinishReasonStop && len(toolCalls) == 0
		shouldYield = isComplete

		// Execute tool calls sequentially
		var toolRecords []domain.ToolCallRecord
		if len(toolCalls) > 0 {
			toolRecords, err = o.executeToolCalls(ctx, toolCalls)
			if err != nil {
				return fmt.Errorf("tool execution failed: %w", err)
			}
		}

		// Update error tracker
		o.errorTracker.AdjustRecord(toolRecords)

		if requestCount == 0 && o.clearInitialToolChoice {
			convCtx.ToolChoice = nil
		}

		// Augment failed tool results with retry metadata
		for i := range toolRecords {
			if toolRecords[i].Result.Output.IsError {
				attemptsLeft := o.errorTracker.RemainingAttempts(toolRecords[i].Call.Name)
				retryMsg := fmt.Sprintf("<retry>Tool call failed\n- **Attempts remaining:** %d\n- **Next steps:** Analyze the error, identify the root cause, and adjust your approach before retrying.</retry>",
					attemptsLeft)
				retryText := retryMsg
				toolRecords[i].Result.Output.Values = append(toolRecords[i].Result.Output.Values,
					domain.ToolValue{Text: &retryText})
			}
		}

		// Append assistant message (with embedded tool calls) to context
		convCtx.AppendAssistantMessage(content, toolCalls, reasoning, usage)

		// Append each tool result as a separate message
		for _, record := range toolRecords {
			convCtx.AppendToolResult(record.Result)
		}

		if !shouldYield {
			if req, ok := o.buildAgentFallbackRequest(content, toolRecords); ok {
				outcome := domain.FallbackOutcomeNoop
				summary := "fallback returned no action"
				var details json.RawMessage
				if o.fallbackHandler != nil {
					decision, fallbackErr := o.fallbackHandler(ctx, req)
					if fallbackErr != nil {
						outcome = domain.FallbackOutcomeError
						summary = fallbackErr.Error()
						details, _ = json.Marshal(map[string]string{"error": fallbackErr.Error()})
					} else if decision != nil {
						outcome = decision.Outcome
						summary = firstNonEmpty(decision.Summary, decision.StopReason, "fallback completed")
						details, _ = json.Marshal(decision)
						switch decision.Outcome {
						case domain.FallbackOutcomeRetrySameLayer, domain.FallbackOutcomeDecompose:
							guidance := strings.TrimSpace(firstNonEmpty(decision.Guidance, decision.Prompt))
							if guidance != "" {
								convCtx.AppendSystemMessage(fmt.Sprintf("<fallback layer=\"agent\" trigger=\"%s\">%s</fallback>", req.Trigger, guidance))
							}
						case domain.FallbackOutcomeStop:
							if o.recorder != nil {
								o.recorder.RecordInterrupt(firstNonEmpty(decision.StopReason, decision.Summary, "agent fallback requested stop"))
							}
							o.sendResponse(domain.ChatResponse{
								Interrupt: &domain.InterruptResponse{
									Reason: firstNonEmpty(decision.StopReason, decision.Summary, "agent fallback requested stop"),
								},
							})
							shouldYield = true
						}
					}
				}
				attempt := domain.FallbackAttempt{
					Layer:   domain.FallbackLayerAgent,
					Trigger: req.Trigger,
					Attempt: req.Attempt,
					Outcome: outcome,
					Summary: summary,
					Details: details,
				}
				if req.ToolName != "" {
					attempt.ToolName = req.ToolName
				}
				if o.recorder != nil {
					o.recorder.RecordFallbackAttempt(attempt)
				}
				o.sendResponse(domain.ChatResponse{
					FallbackAttempt: &domain.FallbackAttemptResponse{Attempt: attempt},
				})
				o.agentFallbackAttempts++
			}
		}

		// Check error limits
		if o.errorTracker.LimitReached() {
			if o.recorder != nil {
				o.recorder.RecordInterrupt(domain.InterruptReasonMaxToolFailure)
			}
			o.sendResponse(domain.ChatResponse{
				Interrupt: &domain.InterruptResponse{
					Reason: domain.InterruptReasonMaxToolFailure,
				},
			})
			shouldYield = true
		}

		requestCount++

		// Check request limits
		if !shouldYield && requestCount >= maxRequests {
			if o.recorder != nil {
				o.recorder.RecordInterrupt(domain.InterruptReasonMaxRequests)
			}
			o.sendResponse(domain.ChatResponse{
				Interrupt: &domain.InterruptResponse{
					Reason: domain.InterruptReasonMaxRequests,
				},
			})
			shouldYield = true
		}

		// Record turn completion
		if o.recorder != nil {
			toolErrors := 0
			for _, r := range toolRecords {
				if r.Result.Output.IsError {
					toolErrors++
				}
			}
			o.recorder.RecordTurnComplete(requestCount, isComplete, len(toolCalls), toolErrors)
		}
		o.runCheckpoint()
	}

	// Signal Task Completion
	if isComplete {
		o.sendResponse(domain.ChatResponse{
			TaskComplete: true,
		})
	}

	return nil
}

func (o *Orchestrator) buildAgentFallbackRequest(content string, toolRecords []domain.ToolCallRecord) (domain.FallbackRequest, bool) {
	if o == nil || o.fallbackHandler == nil || o.agentFallbackAttempts >= 1 || len(toolRecords) == 0 {
		return domain.FallbackRequest{}, false
	}
	allNonSuccess := true
	trigger := domain.FallbackTriggerPlanningStall
	var toolName domain.ToolName
	var b strings.Builder
	if strings.TrimSpace(content) != "" {
		b.WriteString("assistant_content:\n")
		b.WriteString(content)
		b.WriteString("\n")
	}
	for _, record := range toolRecords {
		toolName = record.Call.Name
		text, _ := firstToolOutputText(record.Result.Output)
		if !record.Result.Output.IsError {
			status := toolProxyStatus(record.Result)
			if record.Call.Name != "tool_proxy" || status == "" || status == "completed" {
				allNonSuccess = false
			}
			if status == "no_match" {
				trigger = domain.FallbackTriggerNoMatch
			} else if status == "ambiguous" {
				trigger = domain.FallbackTriggerAmbiguous
			}
		} else {
			trigger = domain.FallbackTriggerToolFailure
		}
		b.WriteString(fmt.Sprintf("tool=%s\n", record.Call.Name))
		if text != "" {
			b.WriteString(text)
			b.WriteString("\n")
		}
	}
	if !allNonSuccess {
		return domain.FallbackRequest{}, false
	}
	return domain.FallbackRequest{
		Layer:      domain.FallbackLayerAgent,
		Trigger:    trigger,
		Attempt:    o.agentFallbackAttempts + 1,
		ToolName:   toolName,
		Context:    b.String(),
		AllowWrite: true,
	}, true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func toolProxyStatus(result domain.ToolResult) string {
	if result.Name != "tool_proxy" {
		return ""
	}
	text, ok := firstToolOutputText(result.Output)
	if !ok {
		return ""
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Status)
}

func firstToolOutputText(output domain.ToolOutput) (string, bool) {
	for _, value := range output.Values {
		if value.Text != nil {
			return *value.Text, true
		}
	}
	return "", false
}

// executeChatTurnWithRetry calls the LLM with exponential backoff retry.
func (o *Orchestrator) executeChatTurnWithRetry(ctx context.Context, convCtx *domain.Context) (
	content string,
	toolCalls []domain.ToolCallFull,
	reasoning []domain.ReasoningDetail,
	usage *domain.Usage,
	finishReason *domain.FinishReason,
	err error,
) {
	retryCfg := o.environment.RetryConfig
	maxAttempts := retryCfg.MaxRetryAttempts
	if maxAttempts <= 0 {
		maxAttempts = 1
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		content, toolCalls, reasoning, usage, finishReason, err = o.executeChatTurn(ctx, convCtx)
		if err == nil {
			return
		}
		if isNonRetryableChatError(err) {
			return
		}

		// Don't retry on context cancellation
		if ctx.Err() != nil {
			return "", nil, nil, nil, nil, ctx.Err()
		}

		if attempt < maxAttempts-1 {
			delay := time.Duration(float64(retryCfg.MinDelayMs)*math.Pow(retryCfg.BackoffFactor, float64(attempt))) * time.Millisecond

			if o.recorder != nil {
				o.recorder.RecordRetryAttempt(err.Error(), attempt+1, delay.String())
			}
			o.sendResponse(domain.ChatResponse{
				RetryAttempt: &domain.RetryAttemptResponse{
					Cause:    err.Error(),
					Duration: delay.String(),
					Attempt:  attempt + 1,
				},
			})

			select {
			case <-ctx.Done():
				return "", nil, nil, nil, nil, ctx.Err()
			case <-time.After(delay):
			}
		}
	}

	return
}

func isNonRetryableChatError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return domain.IsPromptTooLongError(err.Error()) ||
		strings.Contains(msg, "status 401") ||
		strings.Contains(msg, "status 403") ||
		strings.Contains(msg, "unauthorized") ||
		strings.Contains(msg, "authentication") ||
		strings.Contains(msg, "token expired")
}

// executeChatTurn sends the context to the LLM and collects the streaming response.
func (o *Orchestrator) executeChatTurn(ctx context.Context, convCtx *domain.Context) (
	content string,
	toolCalls []domain.ToolCallFull,
	reasoning []domain.ReasoningDetail,
	usage *domain.Usage,
	finishReason *domain.FinishReason,
	err error,
) {
	if o.requestObserver != nil {
		o.requestObserver(convCtx)
	}
	msgCh, errCh := o.provider.ChatStream(ctx, convCtx)

	var contentBuilder strings.Builder

	for msg := range msgCh {
		// Stream content to the UI
		if msg.Content != "" {
			contentBuilder.WriteString(msg.Content)
			o.sendResponse(domain.ChatResponse{
				TaskMessage: &domain.TaskMessageResponse{
					Content: msg.Content,
				},
			})
		}

		// Collect tool calls
		if len(msg.ToolCalls) > 0 {
			toolCalls = append(toolCalls, msg.ToolCalls...)
		}

		// Collect reasoning
		if len(msg.ReasoningDetails) > 0 {
			reasoning = append(reasoning, msg.ReasoningDetails...)
		}

		// Update usage
		if msg.Usage != nil {
			usage = msg.Usage
		}

		// Capture finish reason
		if msg.FinishReason != nil {
			finishReason = msg.FinishReason
		}
	}

	// Check for streaming errors
	select {
	case streamErr := <-errCh:
		if streamErr != nil {
			err = streamErr
			return
		}
	default:
	}

	content = contentBuilder.String()

	// Send finish message with usage info
	if content != "" || finishReason != nil {
		o.sendResponse(domain.ChatResponse{
			TaskMessage: &domain.TaskMessageResponse{
				FinishReason: finishReason,
				Usage:        usage,
			},
		})
	}

	// Empty completion (no content, no tools, no finish) is a retryable error
	if content == "" && len(toolCalls) == 0 && finishReason == nil {
		err = fmt.Errorf("empty completion from LLM")
		return
	}

	return
}

// executeToolCalls runs tool calls, using concurrent execution for read-only tools
// and serial execution when any write tool is present.
func (o *Orchestrator) executeToolCalls(ctx context.Context, toolCalls []domain.ToolCallFull) ([]domain.ToolCallRecord, error) {
	// Determine if all tools are read-only
	allReadOnly := true
	for _, tc := range toolCalls {
		if !tools.IsReadOnlyTool(tc.Name) {
			allReadOnly = false
			break
		}
	}

	if allReadOnly && len(toolCalls) > 1 {
		return o.executeToolCallsConcurrent(ctx, toolCalls)
	}
	return o.executeToolCallsSerial(ctx, toolCalls)
}

// executeToolCallsConcurrent runs read-only tool calls in parallel, bounded by MaxToolUseConcurrency.
func (o *Orchestrator) executeToolCallsConcurrent(ctx context.Context, toolCalls []domain.ToolCallFull) ([]domain.ToolCallRecord, error) {
	records := make([]domain.ToolCallRecord, len(toolCalls))

	// Notify UI of all tool starts first
	for i, tc := range toolCalls {
		records[i].Call = tc
		if o.recorder != nil {
			o.recorder.RecordToolCallStart(tc)
		}
		o.sendResponse(domain.ChatResponse{
			ToolCallStart: &domain.ToolCallStartResponse{
				ToolCall: tc,
			},
		})
	}

	var (
		wg  sync.WaitGroup
		sem = make(chan struct{}, tools.MaxToolUseConcurrency)
	)

	for i, tc := range toolCalls {
		wg.Add(1)
		go func(idx int, call domain.ToolCallFull) {
			defer wg.Done()
			sem <- struct{}{}        // acquire
			defer func() { <-sem }() // release

			toolStart := time.Now()
			if o.toolHandler != nil {
				records[idx].Result = o.toolHandler(ctx, call)
			} else {
				records[idx].Result = domain.NewToolResult(call.Name, call.CallID, domain.NewErrorToolOutput("no tool handler configured"))
			}
			toolDuration := time.Since(toolStart)

			if o.recorder != nil {
				o.recorder.RecordToolCallEnd(call, records[idx].Result, toolDuration)
			}
			o.runCheckpoint()
			o.sendResponse(domain.ChatResponse{
				ToolCallEnd: &domain.ToolCallEndResponse{
					Result: records[idx].Result,
				},
			})
		}(i, tc)
	}

	wg.Wait()
	return records, nil
}

// executeToolCallsSerial runs tool calls one at a time for predictable ordering.
func (o *Orchestrator) executeToolCallsSerial(ctx context.Context, toolCalls []domain.ToolCallFull) ([]domain.ToolCallRecord, error) {
	records := make([]domain.ToolCallRecord, len(toolCalls))

	for i, tc := range toolCalls {
		records[i].Call = tc

		// Record + notify UI of tool call start
		if o.recorder != nil {
			o.recorder.RecordToolCallStart(tc)
		}
		o.sendResponse(domain.ChatResponse{
			ToolCallStart: &domain.ToolCallStartResponse{
				ToolCall: tc,
			},
		})

		// Execute tool
		toolStart := time.Now()
		if o.toolHandler != nil {
			records[i].Result = o.toolHandler(ctx, tc)
		} else {
			records[i].Result = domain.NewToolResult(tc.Name, tc.CallID, domain.NewErrorToolOutput("no tool handler configured"))
		}
		toolDuration := time.Since(toolStart)

		// Record + notify UI of tool call end
		if o.recorder != nil {
			o.recorder.RecordToolCallEnd(tc, records[i].Result, toolDuration)
		}
		o.runCheckpoint()
		o.sendResponse(domain.ChatResponse{
			ToolCallEnd: &domain.ToolCallEndResponse{
				Result: records[i].Result,
			},
		})
	}

	return records, nil
}

func (o *Orchestrator) sendResponse(resp domain.ChatResponse) {
	if o.responseHandler != nil {
		o.responseHandler(resp)
	}
}

func (o *Orchestrator) runCheckpoint() {
	if o.checkpoint != nil {
		o.checkpoint()
	}
}

func (o *Orchestrator) buildContext() *domain.Context {
	if o.conversation.Context != nil {
		ctx := *o.conversation.Context
		// Ensure tools are set
		if len(ctx.Tools) == 0 {
			ctx.Tools = o.toolDefinitions
		}
		if ctx.ToolChoice == nil && o.initialToolChoice != nil {
			choice := *o.initialToolChoice
			ctx.ToolChoice = &choice
		}
		return &ctx
	}

	convCtx := &domain.Context{
		Tools:       o.toolDefinitions,
		ToolChoice:  o.initialToolChoice,
		Temperature: o.agent.Temperature,
		TopP:        o.agent.TopP,
		TopK:        o.agent.TopK,
		MaxTokens:   o.agent.MaxTokens,
	}

	// Add system prompt
	if o.agent.SystemPrompt != "" {
		convCtx.AppendSystemMessage(o.agent.SystemPrompt)
	}

	return convCtx
}
