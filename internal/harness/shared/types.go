// Package shared holds the data contracts used by the harness and its subsystems.
package shared

import (
	"encoding/json"
	"time"
)

// ToolCallStatus describes an individual tool invocation within a turn.
type ToolCallStatus string

const (
	ToolRunning         ToolCallStatus = "running"
	ToolCompleted       ToolCallStatus = "completed"
	ToolError           ToolCallStatus = "error"
	ToolPendingApproval ToolCallStatus = "pending-approval"
	ToolDenied          ToolCallStatus = "denied"
)

// ThinkingLevel is the user-facing reasoning effort.
type ThinkingLevel string

const (
	ThinkingOff     ThinkingLevel = "off"
	ThinkingMinimal ThinkingLevel = "minimal"
	ThinkingLow     ThinkingLevel = "low"
	ThinkingMedium  ThinkingLevel = "medium"
	ThinkingHigh    ThinkingLevel = "high"
	ThinkingXHigh   ThinkingLevel = "xhigh"
	ThinkingMax     ThinkingLevel = "max"
)

// PartKind is the discriminator used by Alma UI message parts.
type PartKind string

const (
	PartReasoning  PartKind = "reasoning"
	PartText       PartKind = "text"
	PartToolCall   PartKind = "tool-call"
	PartToolResult PartKind = "tool-result"
	PartFile       PartKind = "file"
	PartStepStart  PartKind = "step-start"
	PartCompaction PartKind = "compaction"
)

// Part is a displayable or replayable segment of a message. Input and Output
// carry JSON-compatible tool payloads. State is the UI part's wire state.
type SelectedSkill struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Part struct {
	// A compacted tool result is used for model replay only. Output remains
	// the original value for tool details, export and read_history.
	ReplayOutput        string           `json:"replayOutput,omitempty"`
	FilePath            string           `json:"filePath,omitempty"`
	SlashSelectedSkills []SelectedSkill  `json:"slashSelectedSkills,omitempty"`
	SystemHash          string           `json:"systemHash,omitempty"`
	ProviderMetadata    json.RawMessage  `json:"providerMetadata,omitempty"`
	ProviderOptions     json.RawMessage  `json:"providerOptions,omitempty"`
	BackgroundTaskID    string           `json:"backgroundTaskId,omitempty"`
	ParentToolCallID    string           `json:"parentToolCallId,omitempty"`
	RequestID           string           `json:"requestId,omitempty"`
	Type                PartKind         `json:"type"`
	Text                string           `json:"text,omitempty"`
	ToolCallID          string           `json:"toolCallId,omitempty"`
	ToolName            string           `json:"toolName,omitempty"`
	MCPServer           string           `json:"mcpServer,omitempty"`
	MCPTool             string           `json:"mcpTool,omitempty"`
	SkillName           string           `json:"skillName,omitempty"`
	State               string           `json:"state,omitempty"`
	Input               any              `json:"input,omitempty"`
	Output              any              `json:"output,omitempty"`
	ErrorText           string           `json:"errorText,omitempty"`
	IsError             bool             `json:"isError,omitempty"`
	ArtifactIDs         []string         `json:"artifactIds,omitempty"`
	MediaType           string           `json:"mediaType,omitempty"`
	URL                 string           `json:"url,omitempty"`
	Approval            *ApprovalRequest `json:"approval,omitempty"`
	UISpec              *UISpec          `json:"uiSpec,omitempty"`
	Checkpoint          *Checkpoint      `json:"checkpoint,omitempty"`
	Timestamp           *time.Time       `json:"timestamp,omitempty"`
}

// Message is one tree node. Empty ParentID denotes a root.
type Message struct {
	ID         string      `json:"id"`
	ThreadID   string      `json:"threadId"`
	ParentID   string      `json:"parentId,omitempty"`
	RunID      string      `json:"runId,omitempty"`
	Role       string      `json:"role"`
	Text       string      `json:"text,omitempty"`
	Thinking   string      `json:"thinking,omitempty"`
	ThinkingMs int64       `json:"thinkingMs,omitempty"`
	Parts      []Part      `json:"parts,omitempty"`
	ImageIDs   []string    `json:"imageIds,omitempty"`
	UIResponse *UIResponse `json:"uiResponse,omitempty"`
	CreatedAt  time.Time   `json:"createdAt"`
}

// TimeRange identifies a covered span of the video in seconds.
type TimeRange struct {
	StartSec float64 `json:"startSec"`
	EndSec   float64 `json:"endSec"`
	Label    string  `json:"label,omitempty"`
}

// Checkpoint summarizes a prefix of a selected conversation branch.
type Checkpoint struct {
	ThroughMessageID  string            `json:"throughMessageId"`
	Goal              string            `json:"goal"`
	Summary           string            `json:"summary,omitempty"`
	CoveredTimeRanges []TimeRange       `json:"coveredTimeRanges,omitempty"`
	Terminology       map[string]string `json:"terminology,omitempty"`
	WorkingNotes      string            `json:"workingNotes,omitempty"`
	RemainingWork     []string          `json:"remainingWork,omitempty"`
}

// ModelCapabilities describes the input, output and reasoning a model supports.
type ModelCapabilities struct {
	ContextWindow   int             `json:"contextWindow,omitempty"`
	MaxOutputTokens int             `json:"maxOutputTokens,omitempty"`
	Vision          bool            `json:"vision"`
	Tools           bool            `json:"tools"`
	Reasoning       bool            `json:"reasoning"`
	ThinkingLevels  []ThinkingLevel `json:"thinkingLevels,omitempty"`
}

// CapabilityOverrides distinguishes absent values from explicit zero or false.
type CapabilityOverrides struct {
	ContextWindow   *int             `json:"contextWindow,omitempty"`
	MaxOutputTokens *int             `json:"maxOutputTokens,omitempty"`
	Vision          *bool            `json:"vision,omitempty"`
	Tools           *bool            `json:"tools,omitempty"`
	Reasoning       *bool            `json:"reasoning,omitempty"`
	ThinkingLevels  *[]ThinkingLevel `json:"thinkingLevels,omitempty"`
}

// ApprovalAction is the user's choice about executing a tool.
type ApprovalAction string

const (
	ApprovalAllow ApprovalAction = "allow"
	ApprovalDeny  ApprovalAction = "deny"
)

// ToolGrant records a thread-scoped decision keyed by the tool's policy identity.
type ToolGrant struct {
	ThreadID  string         `json:"threadId"`
	GrantKey  string         `json:"grantKey"`
	Action    ApprovalAction `json:"action"`
	CreatedAt time.Time      `json:"createdAt"`
}

// ApprovalRequest carries the information shown while a tool waits for consent.
// GrantKey is an optional caller-defined policy identity. An empty key always
// requires an individual decision.
type ApprovalRequest struct {
	AutoReview bool      `json:"autoReview,omitempty"`
	ID         string    `json:"requestId"`
	ThreadID   string    `json:"threadId"`
	RunID      string    `json:"runId,omitempty"`
	ToolCallID string    `json:"toolCallId,omitempty"`
	ToolName   string    `json:"toolName"`
	GrantKey   string    `json:"grantKey,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	Input      any       `json:"input,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ApprovalDecision is the user's action and optional request to persist Allow.
type ApprovalDecision struct {
	RequestID string         `json:"requestId,omitempty"`
	Action    ApprovalAction `json:"action"`
	Remember  bool           `json:"remember,omitempty"`
	Reason    string         `json:"reason,omitempty"`
}

// UISpec describes an interactive card emitted by AskUserQuestion or show_ui.
type UISpec struct {
	Type        string         `json:"type"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	Questions   []UIQuestion   `json:"questions,omitempty"`
	Schema      map[string]any `json:"schema,omitempty"`
}

// UIQuestion describes one question and its available answers.
type UIQuestion struct {
	Secret      bool       `json:"secret,omitempty"`
	ID          string     `json:"id"`
	Question    string     `json:"question"`
	Options     []UIOption `json:"options,omitempty"`
	MultiSelect bool       `json:"multiSelect,omitempty"`
	AllowCustom bool       `json:"allowCustom,omitempty"`
}

// UIOption gives a stable value and a display label.
type UIOption struct {
	Value       string `json:"value"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// UIAnswer carries selected option values or a custom answer.
type UIAnswer struct {
	Selected []string `json:"selected,omitempty"`
	Custom   string   `json:"custom,omitempty"`
}

// UIResponse is the interaction result replayed as part of a user turn.
type UIResponse struct {
	RequestID string         `json:"requestId,omitempty"`
	Action    string         `json:"action"`
	Answers   []UIAnswer     `json:"answers,omitempty"`
	Values    map[string]any `json:"values,omitempty"`
}
