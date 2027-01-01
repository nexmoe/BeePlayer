package harness

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/acp"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
	"github.com/nexmoe/BeePlayer/internal/harness/approval"
	"github.com/nexmoe/BeePlayer/internal/harness/mcp"
)

type ToolDef struct {
	Name, Description string
	Parameters        json.RawMessage
}
type ApprovalPolicy func(ToolContext, json.RawMessage) (required bool, grantKey, reason string)

func AlwaysAsk(key, reason string) ApprovalPolicy {
	return func(ToolContext, json.RawMessage) (bool, string, string) { return true, key, reason }
}

type Tool struct {
	ToolDef
	RequiresApproval ApprovalPolicy
	Execute          func(context.Context, ToolContext, json.RawMessage) (ToolOutput, error)
}
type ToolContext struct {
	Service                             *Service
	ThreadID, RunID, ToolCallID, Locale string
	MediaContext                        any
	Notes                               func() string
	WriteNotes                          func(string)
}
type ToolImage struct {
	MediaType string
	Data      []byte
}
type ToolOutput struct {
	Text        string
	JSON        any
	ArtifactIDs []string
	Images      []ToolImage
	UISpec      *UISpec
}

func (o ToolOutput) value() any {
	if o.JSON != nil {
		return o.JSON
	}
	return o.Text
}
func (o ToolOutput) modelOutput(vision bool) provider.ToolResultOutput {
	value := o.value()
	if vision && len(o.Images) > 0 {
		content := []provider.ToolResultContent{{Type: "text", Text: jsonText(value)}}
		for _, img := range o.Images {
			content = append(content, provider.ToolResultContent{Type: "file", MediaType: img.MediaType, Data: provider.DataFromBytes(img.Data)})
		}
		return provider.ToolResultOutput{Type: "content", Content: content}
	}
	if _, ok := value.(string); ok {
		return provider.ToolResultOutput{Type: "text", Value: value}
	}
	return provider.ToolResultOutput{Type: "json", Value: value}
}
func (s *Service) registry() []Tool {
	out := append([]Tool(nil), s.cfg.Tools...)
	for _, remote := range s.MCP.ProxyTools() {
		schema, _ := json.Marshal(remote.InputSchema)
		out = append(out, Tool{ToolDef: ToolDef{Name: remote.Name, Description: remote.Description, Parameters: schema},
			Execute: func(ctx context.Context, tc ToolContext, raw json.RawMessage) (ToolOutput, error) {
				result, err := remote.Execute(raw, ai.ToolExecutionOptions{Ctx: ctx, ToolCallID: tc.ToolCallID})
				if err != nil {
					return ToolOutput{}, err
				}
				reply := result.(mcp.ToolResult)
				if reply.IsError {
					return ToolOutput{}, errors.New("MCP tool returned an error")
				}
				return ToolOutput{JSON: reply}, nil
			}})
	}
	return out
}

func toolSchema(tool Tool) any {
	schema, err := jsjson.Decode(tool.Parameters)
	if err != nil {
		return jsjson.Obj("type", "object", "properties", jsjson.NewObject())
	}
	return schema
}
func (t *turn) aiTools() *ai.ToolSet {
	set := ai.NewToolSet()
	for _, tool := range t.tools {
		set.Add(tool.Name, &ai.Tool{Description: tool.Description, InputSchema: ai.JSONSchema(toolSchema(tool)),
			Execute: func(input any, o ai.ToolExecutionOptions) (any, error) {
				return t.invoke(tool, t.clean(o.ToolCallID), input)
			},
			ToModelOutput: func(o ai.ToModelOutputOptions) (provider.ToolResultOutput, error) {
				out, ok := o.Output.(ToolOutput)
				if !ok {
					return provider.ToolResultOutput{}, fs.ErrInvalid
				}
				return out.modelOutput(t.caps.Vision), nil
			}})
	}
	return set
}

// The process and proxy can outlive a turn. Resolve the current lease for
// every call, so stale media, approvals and canceled contexts aren't captured.
func (s *Service) proxyTools(threadID string) []acp.Tool {
	var tools []acp.Tool
	for _, tool := range s.registry() {
		tools = append(tools, acp.Tool{Name: tool.Name, Description: tool.Description, InputSchema: toolSchema(tool),
			Execute: func(input any, _ ai.ToolExecutionOptions) (any, error) {
				t := s.current(threadID)
				if t == nil {
					return nil, ErrClosed
				}
				t.mu.Lock()
				if !t.accepting || t.ctx.Err() != nil {
					t.mu.Unlock()
					return nil, ErrClosed
				}
				t.proxyCalls.Add(1)
				defer t.proxyCalls.Done()
				id := rand.Text()
				t.call(id, tool.Name, input, nil)
				t.mu.Unlock()
				out, err := t.invoke(tool, id, input)
				t.mu.Lock()
				t.result(id, tool.Name, out, err)
				t.mu.Unlock()
				if err != nil {
					return nil, err
				}
				content := []any{jsjson.Obj("type", "text", "text", jsonText(out.value()))}
				if t.caps.Vision {
					for _, img := range out.Images {
						content = append(content, jsjson.Obj("type", "image", "mimeType", img.MediaType, "data", base64.StdEncoding.EncodeToString(img.Data)))
					}
				}
				return jsjson.Obj("content", content), nil
			}})
	}
	return tools
}

type invocation struct {
	t        *turn
	id, name string
	input    any
}
type invocationKey struct{}

func (i invocation) request(key, reason string) error {
	resume := i.t.pause()
	defer resume()
	decision, err := i.t.s.Approvals.Request(i.t.ctx, ApprovalRequest{ThreadID: i.t.thread.ID, RunID: i.t.msg.RunID, ToolCallID: i.id, ToolName: i.name, GrantKey: i.t.clean(key), Reason: i.t.clean(reason), Input: i.input})
	if err != nil {
		return err
	}
	i.t.mu.Lock()
	if part := i.t.callPart(i.id); part != nil && part.State == "approval-requested" {
		part.State = "approval-responded"
		i.t.toolStatus(i.id, ToolRunning, "")
		i.t.flush()
	}
	i.t.mu.Unlock()
	if decision.Action != ApprovalAllow {
		return ErrDenied
	}
	return nil
}
func approveMCP(ctx context.Context, server, tool string, _ any) error {
	i, ok := ctx.Value(invocationKey{}).(invocation)
	if !ok || i.name != mcp.FormatToolName(server, tool) {
		return ErrDenied
	}
	if server == BeePlayerMCPServerID {
		return i.request(i.name, "Allow the BeePlayer MCP tool to run?")
	}
	return i.request(i.name, "Allow the external MCP tool to run?")
}
func (t *turn) invoke(tool Tool, id string, input any) (out ToolOutput, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("tool execution failed")
		}
		if err != nil && err != ErrDenied {
			err = safeError(err, t.secrets...)
		}
	}()
	raw, err := json.Marshal(input)
	if err != nil {
		return out, err
	}
	if len(raw) > 1<<20 || len(raw) == 0 || raw[0] != '{' {
		return out, errors.New("tool input must be a JSON object within 1 MiB")
	}
	// Reject reflected credentials before handing input to a tool that can
	// persist a title, a grant or a card, or forward parameters to MCP.
	if t.clean(string(raw)) != string(raw) {
		return out, errors.New("tool arguments contain a protected credential")
	}
	tc := ToolContext{Service: t.s, ThreadID: t.thread.ID, RunID: t.msg.RunID, ToolCallID: id, Locale: t.req.Locale, MediaContext: t.req.MediaContext,
		Notes:      func() string { t.mu.Lock(); defer t.mu.Unlock(); return t.run.WorkingNotes },
		WriteNotes: func(notes string) { t.mu.Lock(); defer t.mu.Unlock(); t.run.WorkingNotes = t.clean(notes); t.flush() }}
	i := invocation{t, id, tool.Name, t.safeValue(input)}
	if tool.RequiresApproval != nil {
		if ask, key, reason := tool.RequiresApproval(tc, raw); ask {
			if err = i.request(key, reason); err != nil {
				return out, err
			}
		}
	}
	if err = t.ctx.Err(); err != nil {
		return out, err
	}
	out, err = tool.Execute(context.WithValue(t.ctx, invocationKey{}, i), tc, raw)
	if err == nil && out.UISpec != nil {
		resume := t.pause()
		defer resume()
		out.JSON, err = t.s.Questions.Request(t.ctx, approval.QuestionRequest{ThreadID: tc.ThreadID, RunID: tc.RunID, ToolCallID: id, Spec: *out.UISpec})
	}
	return out, err
}

func (s *Service) approvalPending(req ApprovalRequest) {
	if t := s.current(req.ThreadID); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		if p := t.callPart(req.ToolCallID); p != nil {
			p.State, p.Approval, p.RequestID = "approval-requested", &req, req.ID
			t.toolStatus(req.ToolCallID, ToolPendingApproval, "")
			t.flush()
		}
		s.Events.publish(Event{Type: "approval.requested", ThreadID: req.ThreadID, RunID: req.RunID, Approval: &req})
	}
}
func (s *Service) questionPending(req approval.QuestionRequest) {
	if t := s.current(req.ThreadID); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		if p := t.callPart(req.ToolCallID); p != nil {
			p.State, p.UISpec, p.RequestID = "input-requested", &req.Spec, req.ID
			t.flush()
		}
		s.Events.publish(Event{Type: "ui.requested", ThreadID: req.ThreadID, RunID: req.RunID, Data: req})
	}
}

// ACP permissions always require an explicit, single-use decision.
func (t *turn) permission(ctx context.Context, params *jsjson.Object) (any, error) {
	cancel := jsjson.Obj("outcome", jsjson.Obj("outcome", "cancelled"))
	var req struct {
		ToolCall struct {
			ToolCallID, Title string
			RawInput          any
		}
		Options []struct{ Kind, OptionID string }
	}
	t.mu.Lock()
	if !t.accepting || t.ctx.Err() != nil {
		t.mu.Unlock()
		return cancel, nil
	}
	t.proxyCalls.Add(1)
	t.mu.Unlock()
	defer t.proxyCalls.Done()
	if json.Unmarshal([]byte(t.clean(jsjson.MarshalString(params))), &req) != nil || ctx.Err() != nil {
		return cancel, nil
	}
	for _, opt := range req.Options {
		if opt.Kind != "allow_once" {
			continue
		}
		id := req.ToolCall.ToolCallID
		name := strings.TrimSpace(req.ToolCall.Title)
		if name == "" {
			name = "CLI action"
		}
		if id == "" {
			id = rand.Text()
		}
		t.mu.Lock()
		if t.callPart(id) == nil {
			t.call(id, name, req.ToolCall.RawInput, nil)
		}
		t.mu.Unlock()
		i := invocation{t, id, name, req.ToolCall.RawInput}
		if i.request("", fmt.Sprintf("Allow %s once?", name)) == nil {
			return jsjson.Obj("outcome", jsjson.Obj("outcome", "selected", "optionId", opt.OptionID)), nil
		}
		t.mu.Lock()
		t.result(id, name, ToolOutput{}, ErrDenied)
		t.mu.Unlock()
		break
	}
	return cancel, nil
}
