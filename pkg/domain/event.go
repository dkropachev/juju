package domain

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// EventValue represents the value of an event - either text or a command.
type EventValue struct {
	Text    *string      `json:"Text,omitempty"`
	Command *UserCommand `json:"Command,omitempty"`
}

// UserCommand represents a command issued by the user.
type UserCommand struct {
	Name       string   `json:"name"`
	Parameters []string `json:"parameters"`
}

// Event represents a user interaction event.
type Event struct {
	ID                string       `json:"id"`
	Value             *EventValue  `json:"value,omitempty"`
	Timestamp         string       `json:"timestamp"`
	Attachments       []Attachment `json:"attachments"`
	AdditionalContext *string      `json:"additional_context,omitempty"`
}

// NewTextEvent creates a new event with text content.
func NewTextEvent(text string) Event {
	return Event{
		ID:          uuid.New().String(),
		Value:       &EventValue{Text: &text},
		Timestamp:   time.Now().Format(time.RFC3339),
		Attachments: []Attachment{},
	}
}

// Attachment represents a file or image attached to an event.
type Attachment struct {
	Content AttachmentContent `json:"content"`
	Path    string            `json:"path"`
}

// AttachmentContent represents the content of an attachment.
type AttachmentContent struct {
	Image            *Image             `json:"Image,omitempty"`
	FileContent      *FileContentAttach `json:"FileContent,omitempty"`
	DirectoryListing *DirListing        `json:"DirectoryListing,omitempty"`
}

// FileContentAttach represents file content in an attachment.
type FileContentAttach struct {
	Content string    `json:"content"`
	Info    *FileInfo `json:"info,omitempty"`
}

// FileInfo holds metadata about a file.
type FileInfo struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// DirListing represents a directory listing attachment.
type DirListing struct {
	Entries []DirectoryEntry `json:"entries"`
}

// DirectoryEntry represents a single entry in a directory listing.
type DirectoryEntry struct {
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
}

// MarshalJSON implements custom JSON marshaling.
func (ev EventValue) MarshalJSON() ([]byte, error) {
	if ev.Text != nil {
		return json.Marshal(map[string]interface{}{"Text": *ev.Text})
	}
	if ev.Command != nil {
		return json.Marshal(map[string]interface{}{"Command": ev.Command})
	}
	return json.Marshal(nil)
}

// UnmarshalJSON implements custom JSON unmarshaling.
func (ev *EventValue) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if textData, ok := raw["Text"]; ok {
		var text string
		if err := json.Unmarshal(textData, &text); err != nil {
			return err
		}
		ev.Text = &text
	}
	if cmdData, ok := raw["Command"]; ok {
		var cmd UserCommand
		if err := json.Unmarshal(cmdData, &cmd); err != nil {
			return err
		}
		ev.Command = &cmd
	}
	return nil
}
