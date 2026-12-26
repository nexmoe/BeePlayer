// Package harness defines the in-process agent's shared types and persistence.
package harness

import (
	"slices"
	"time"
)

// ProviderKind identifies how a model is reached.
type ProviderKind string

const (
	ProviderBYOK   ProviderKind = "byok"
	ProviderACPCLI ProviderKind = "acp-cli"
)

// RunStatus describes the lifecycle of one turn.
type RunStatus string

const (
	RunRunning     RunStatus = "running"
	RunCompleted   RunStatus = "completed"
	RunAborted     RunStatus = "aborted"
	RunError       RunStatus = "error"
	RunInterrupted RunStatus = "interrupted"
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
type Part struct {
	Type        PartKind         `json:"type"`
	Text        string           `json:"text,omitempty"`
	ToolCallID  string           `json:"toolCallId,omitempty"`
	ToolName    string           `json:"toolName,omitempty"`
	MCPServer   string           `json:"mcpServer,omitempty"`
	MCPTool     string           `json:"mcpTool,omitempty"`
	SkillName   string           `json:"skillName,omitempty"`
	State       string           `json:"state,omitempty"`
	Input       any              `json:"input,omitempty"`
	Output      any              `json:"output,omitempty"`
	ErrorText   string           `json:"errorText,omitempty"`
	IsError     bool             `json:"isError,omitempty"`
	ArtifactIDs []string         `json:"artifactIds,omitempty"`
	MediaType   string           `json:"mediaType,omitempty"`
	URL         string           `json:"url,omitempty"`
	Approval    *ApprovalRequest `json:"approval,omitempty"`
	UISpec      *UISpec          `json:"uiSpec,omitempty"`
	Checkpoint  *Checkpoint      `json:"checkpoint,omitempty"`
	Timestamp   *time.Time       `json:"timestamp,omitempty"`
}

// Thread contains a complete conversation tree. LeafID selects the active path.
type Thread struct {
	ID            string        `json:"id"`
	MediaKey      string        `json:"mediaKey"`
	PromptID      string        `json:"promptId"`
	LeafID        string        `json:"leafId,omitempty"`
	Title         string        `json:"title"`
	ThinkingLevel ThinkingLevel `json:"thinkingLevel,omitempty"`
	ModelRef      string        `json:"modelRef,omitempty"`
	FreeChat      bool          `json:"freeChat"`
	Seq           int64         `json:"seq"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`
	Messages      []Message     `json:"messages"`
}

// ThreadSummary is the metadata returned in history listings.
type ThreadSummary struct {
	ID            string        `json:"id"`
	MediaKey      string        `json:"mediaKey"`
	PromptID      string        `json:"promptId"`
	LeafID        string        `json:"leafId,omitempty"`
	Title         string        `json:"title"`
	ThinkingLevel ThinkingLevel `json:"thinkingLevel,omitempty"`
	ModelRef      string        `json:"modelRef,omitempty"`
	FreeChat      bool          `json:"freeChat"`
	Seq           int64         `json:"seq"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`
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

// Usage records the tokens and observed timing of a run.
type Usage struct {
	InputTokens       int     `json:"inputTokens,omitempty"`
	OutputTokens      int     `json:"outputTokens,omitempty"`
	CachedInputTokens int     `json:"cachedInputTokens,omitempty"`
	ReasoningTokens   int     `json:"reasoningTokens,omitempty"`
	TTFTMs            int64   `json:"ttftMs,omitempty"`
	TokensPerSecond   float64 `json:"tokensPerSecond,omitempty"`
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

// ContextStatus describes the run's current context budget.
type ContextStatus struct {
	EstimatedTokens int  `json:"estimatedTokens"`
	ContextWindow   int  `json:"contextWindow"`
	Compacted       bool `json:"compacted,omitempty"`
}

// ToolCall records the individual invocation state of a run.
type ToolCall struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Status    ToolCallStatus `json:"status"`
	ErrorText string         `json:"errorText,omitempty"`
}

// Run records execution, provider, and context state for a turn.
type Run struct {
	ID            string         `json:"id"`
	ThreadID      string         `json:"threadId"`
	MessageID     string         `json:"messageId,omitempty"`
	Status        RunStatus      `json:"status"`
	Error         string         `json:"error,omitempty"`
	ErrorCode     string         `json:"errorCode,omitempty"`
	ModelRef      string         `json:"modelRef,omitempty"`
	ProviderKind  ProviderKind   `json:"providerKind,omitempty"`
	Usage         Usage          `json:"usage"`
	Checkpoint    *Checkpoint    `json:"checkpoint,omitempty"`
	WorkingNotes  string         `json:"workingNotes,omitempty"`
	ACPSessionID  string         `json:"acpSessionId,omitempty"`
	ContextStatus *ContextStatus `json:"contextStatus,omitempty"`
	Tools         []ToolCall     `json:"tools,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
}

// Artifact describes a local file produced or attached during a turn.
type Artifact struct {
	ID         string    `json:"id"`
	ThreadID   string    `json:"threadId"`
	RunID      string    `json:"runId,omitempty"`
	Kind       string    `json:"kind"`
	Name       string    `json:"name"`
	FilePath   string    `json:"filePath"`
	PosterPath string    `json:"posterPath,omitempty"`
	MediaType  string    `json:"mediaType,omitempty"`
	StartSec   float64   `json:"startSec,omitempty"`
	EndSec     float64   `json:"endSec,omitempty"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ImageAttachment is a composer image with a stable ID and a local file path.
type ImageAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	FilePath  string `json:"filePath"`
	MediaType string `json:"mediaType"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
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

// ProviderConfig stores provider settings and a reference to its credential.
type ProviderConfig struct {
	ID         string              `json:"id"`
	Kind       ProviderKind        `json:"kind"`
	PresetID   string              `json:"presetId"`
	Name       string              `json:"name"`
	BaseURL    string              `json:"baseUrl,omitempty"`
	ModelID    string              `json:"modelId"`
	CLICommand string              `json:"cliCommand,omitempty"`
	Caps       CapabilityOverrides `json:"caps"`
	SecretRef  string              `json:"secretRef,omitempty"`
	Enabled    bool                `json:"enabled"`
	SortOrder  int                 `json:"sortOrder"`
	UpdatedAt  time.Time           `json:"updatedAt"`
}

// MCPServerConfig stores non-secret transport options. Credentials use SecretRef.
type MCPServerConfig struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Transport    string         `json:"transport"`
	Config       map[string]any `json:"config,omitempty"`
	ApprovalMode string         `json:"approvalMode"`
	Enabled      bool           `json:"enabled"`
	SecretRef    string         `json:"secretRef,omitempty"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

// SkillPref controls discovery and sidebar visibility for one skill.
type SkillPref struct {
	SkillName     string    `json:"skillName"`
	Enabled       bool      `json:"enabled"`
	ShowInSidebar bool      `json:"showInSidebar"`
	SortOrder     int       `json:"sortOrder"`
	UpdatedAt     time.Time `json:"updatedAt"`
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

// Event is an in-process notification from the harness.
type Event struct {
	Type     string           `json:"type"`
	ThreadID string           `json:"threadId,omitempty"`
	RunID    string           `json:"runId,omitempty"`
	Patch    *ThreadPatch     `json:"patch,omitempty"`
	Approval *ApprovalRequest `json:"approval,omitempty"`
	Catalog  *CatalogNotice   `json:"catalog,omitempty"`
	Data     any              `json:"data,omitempty"`
}

// ThreadPatch is an incremental thread snapshot at Seq. A nil LeafID leaves
// the selection unchanged, while a pointer to an empty string clears it.
type ThreadPatch struct {
	ThreadID          string    `json:"threadId"`
	Seq               int64     `json:"seq"`
	LeafID            *string   `json:"leafId,omitempty"`
	Messages          []Message `json:"messages,omitempty"`
	RemovedMessageIDs []string  `json:"removedMessageIds,omitempty"`
	Run               *Run      `json:"run,omitempty"`
}

// CatalogNotice signals a change to the available provider model catalog.
type CatalogNotice struct {
	ProviderID string   `json:"providerId"`
	ModelIDs   []string `json:"modelIds,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// SelectedBranchMessages follows LeafID to the root and returns the observed
// path in root-to-leaf order. Missing links and cycles end the walk.
func SelectedBranchMessages(thread *Thread) []Message {
	if thread == nil || thread.LeafID == "" {
		return nil
	}
	byID := make(map[string]Message, len(thread.Messages))
	for _, message := range thread.Messages {
		byID[message.ID] = message
	}
	var branch []Message
	for id := thread.LeafID; id != ""; {
		message, ok := byID[id]
		if !ok {
			break
		}
		branch = append(branch, message)
		delete(byID, id)
		id = message.ParentID
	}
	slices.Reverse(branch)
	return branch
}

// SiblingVersions returns messages with the same parent in thread order and
// the zero-based index of messageID. A missing message returns nil and -1.
func SiblingVersions(thread *Thread, messageID string) ([]Message, int) {
	if thread == nil || messageID == "" {
		return nil, -1
	}
	target := slices.IndexFunc(thread.Messages, func(message Message) bool { return message.ID == messageID })
	if target < 0 {
		return nil, -1
	}
	var siblings []Message
	index := -1
	for i, message := range thread.Messages {
		if message.ParentID == thread.Messages[target].ParentID {
			if i == target {
				index = len(siblings)
			}
			siblings = append(siblings, message)
		}
	}
	return siblings, index
}
