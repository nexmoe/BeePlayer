// Package harness defines the in-process agent's shared types and persistence.
package harness

import (
	"slices"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness/byok"
	"github.com/nexmoe/BeePlayer/internal/harness/shared"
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

type ToolCallStatus = shared.ToolCallStatus
type ThinkingLevel = shared.ThinkingLevel
type PartKind = shared.PartKind
type Part = shared.Part

const (
	ToolRunning                        = shared.ToolRunning
	ToolCompleted                      = shared.ToolCompleted
	ToolBackground      ToolCallStatus = "background"
	ToolError                          = shared.ToolError
	ToolPendingApproval                = shared.ToolPendingApproval
	ToolDenied                         = shared.ToolDenied
	ThinkingOff                        = shared.ThinkingOff
	ThinkingMinimal                    = shared.ThinkingMinimal
	ThinkingLow                        = shared.ThinkingLow
	ThinkingMedium                     = shared.ThinkingMedium
	ThinkingHigh                       = shared.ThinkingHigh
	ThinkingXHigh                      = shared.ThinkingXHigh
	ThinkingMax                        = shared.ThinkingMax
	PartReasoning                      = shared.PartReasoning
	PartText                           = shared.PartText
	PartToolCall                       = shared.PartToolCall
	PartToolResult                     = shared.PartToolResult
	PartFile                           = shared.PartFile
	PartStepStart                      = shared.PartStepStart
	PartCompaction                     = shared.PartCompaction
)

// Thread contains a complete conversation tree. LeafID selects the active path.
type Thread struct {
	ID             string        `json:"id"`
	MediaKey       string        `json:"mediaKey"`
	Origin         ThreadOrigin  `json:"-"`
	PromptID       string        `json:"promptId"`
	LeafID         string        `json:"leafId,omitempty"`
	Title          string        `json:"title"`
	ThinkingLevel  ThinkingLevel `json:"thinkingLevel,omitempty"`
	ModelRef       string        `json:"modelRef,omitempty"`
	PermissionMode string        `json:"permissionMode,omitempty"`
	FreeChat       bool          `json:"freeChat"`
	Seq            int64         `json:"seq"`
	CreatedAt      time.Time     `json:"createdAt"`
	UpdatedAt      time.Time     `json:"updatedAt"`
	Messages       []Message     `json:"messages"`
}

// ThreadOrigin identifies the location where a conversation started.
type ThreadOrigin struct {
	Page   string `json:"page,omitempty"`
	Title  string `json:"title,omitempty"`
	Target string `json:"target,omitempty"`
}

// ThreadSummary is the metadata returned in history listings.
type ThreadSummary struct {
	ID             string        `json:"id"`
	MediaKey       string        `json:"mediaKey"`
	PromptID       string        `json:"promptId"`
	LeafID         string        `json:"leafId,omitempty"`
	Title          string        `json:"title"`
	ThinkingLevel  ThinkingLevel `json:"thinkingLevel,omitempty"`
	ModelRef       string        `json:"modelRef,omitempty"`
	PermissionMode string        `json:"permissionMode,omitempty"`
	FreeChat       bool          `json:"freeChat"`
	Seq            int64         `json:"seq"`
	CreatedAt      time.Time     `json:"createdAt"`
	UpdatedAt      time.Time     `json:"updatedAt"`
	Origin         ThreadOrigin  `json:"origin,omitzero"`
}

type Message = shared.Message

// Usage records the tokens and observed timing of a run.
type Usage struct {
	InputTokens       int     `json:"inputTokens,omitempty"`
	OutputTokens      int     `json:"outputTokens,omitempty"`
	CachedInputTokens int     `json:"cachedInputTokens,omitempty"`
	ReasoningTokens   int     `json:"reasoningTokens,omitempty"`
	TTFTMs            int64   `json:"ttftMs,omitempty"`
	TokensPerSecond   float64 `json:"tokensPerSecond,omitempty"`
}

type TimeRange = shared.TimeRange
type Checkpoint = shared.Checkpoint

// ContextStatus describes the run's current context budget.
type ContextStatus struct {
	ACPReported     bool   `json:"acpReported,omitempty"`
	ACPCommand      string `json:"acpCommand,omitempty"`
	EstimatedTokens int    `json:"estimatedTokens"`
	ContextWindow   int    `json:"contextWindow"`
	Compacted       bool   `json:"compacted,omitempty"`
}

// ToolCall records the individual invocation state of a run.
type ToolCall struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Status    ToolCallStatus `json:"status"`
	ErrorText string         `json:"errorText,omitempty"`
}

// RetryStatus is transient and belongs to the running thread.
type RetryStatus struct {
	Attempt, MaxAttempts, StatusCode int
	Message                          string
	RetryAt                          time.Time
}

// Run records execution, provider, and context state for a turn.
type Run struct {
	Retry         *RetryStatus   `json:"-"`
	Compacting    bool           `json:"-"`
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

// FileAttachment references a user-selected local file, never its contents.
type FileAttachment struct{ Name, Path string }

// ImageAttachment is a composer image with a stable ID and a local file path.
type ImageAttachment struct {
	SliceIDs  []string `json:"sliceIds,omitempty"`
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	FilePath  string   `json:"filePath"`
	MediaType string   `json:"mediaType"`
	Width     int      `json:"width,omitempty"`
	Height    int      `json:"height,omitempty"`
}

type ModelCapabilities = shared.ModelCapabilities
type CapabilityOverrides = shared.CapabilityOverrides

// Keep the original flat capability keys in caps_json readable across upgrades.
type providerDetails struct {
	CapabilityOverrides
	Models []byok.Model `json:"availableModels,omitempty"`
}

// ProviderConfig stores provider settings and a reference to its credential.
type ProviderConfig struct {
	catalog    []byok.Model
	options    *byok.Options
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

type ApprovalAction = shared.ApprovalAction
type ToolGrant = shared.ToolGrant
type ApprovalRequest = shared.ApprovalRequest
type ApprovalDecision = shared.ApprovalDecision
type UISpec = shared.UISpec
type UIQuestion = shared.UIQuestion
type UIOption = shared.UIOption
type UIAnswer = shared.UIAnswer
type UIResponse = shared.UIResponse

const (
	ApprovalAllow = shared.ApprovalAllow
	ApprovalDeny  = shared.ApprovalDeny
)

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
	Background        bool      `json:"background,omitempty"`
	ThreadID          string    `json:"threadId"`
	Seq               int64     `json:"seq"`
	LeafID            *string   `json:"leafId,omitempty"`
	Messages          []Message `json:"messages,omitempty"`
	RemovedMessageIDs []string  `json:"removedMessageIds,omitempty"`
	RetryMessageID    string    `json:"retryMessageId,omitempty"`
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
