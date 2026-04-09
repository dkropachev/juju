package domain

import "encoding/json"

// FinishReason indicates why the LLM stopped generating.
type FinishReason string

const (
	FinishReasonStop          FinishReason = "stop"
	FinishReasonLength        FinishReason = "length"
	FinishReasonContentFilter FinishReason = "content_filter"
	FinishReasonToolCalls     FinishReason = "tool_calls"
)

func (fr *FinishReason) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	switch s {
	case "stop", "end_turn":
		*fr = FinishReasonStop
	case "length":
		*fr = FinishReasonLength
	case "content_filter":
		*fr = FinishReasonContentFilter
	case "tool_calls":
		*fr = FinishReasonToolCalls
	default:
		*fr = FinishReason(s)
	}
	return nil
}

// MessagePhase indicates the phase of a message.
type MessagePhase string

const (
	MessagePhaseCommentary  MessagePhase = "commentary"
	MessagePhaseFinalAnswer MessagePhase = "final_answer"
)
