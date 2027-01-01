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
	"github.com/nexmoe/BeePlayer/internal/harness/acpcli"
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
	RequiresMedia    bool
	ScopedMCP        string
	DeferLoading     bool
	RequiresMemory   bool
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
func (s *Service) registry(hasMedia bool) []Tool {
	out := make([]Tool, 0, len(s.cfg.Tools))
	scoped := make(map[string]bool)
	for _, tool := range s.cfg.Tools {
		if !tool.RequiresMedia || hasMedia {
			out = append(out, tool)
			if tool.ScopedMCP != "" {
				scoped[tool.ScopedMCP] = true
			}
		}
	}
	for _, remote := range s.MCP.ProxyTools() {
		server, name, _ := mcp.ParseToolName(remote.Name)
		if server == BeePlayerMCPServerID && scoped[name] {
			continue
		}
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
				// The desktop server mirrors its JSON in a text block for MCP
				// compatibility. Keep one copy for the model and chat history.
				if server == BeePlayerMCPServerID && len(reply.StructuredContent) > 0 && len(reply.Content) == 1 {
					return ToolOutput{JSON: map[string]json.RawMessage{"structuredContent": reply.StructuredContent}}, nil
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
				return out.modelOutput(t.caps.Vision && !t.noImages), nil
			}})
	}
	return set
}

// The process and proxy can outlive a turn. Resolve the current lease for
// every call, so stale media, approvals and canceled contexts aren't captured.
func (s *Service) proxyTools(threadID string) []acp.Tool {
	var tools []acp.Tool
	current := s.current(threadID)
	if current == nil {
		return nil
	}
	for _, def := range current.tools {
		if current.activeTools != nil && !current.activeTools[def.Name] {
			continue
		}
		name := def.Name
		tools = append(tools, acp.Tool{Name: name, Description: def.Description, InputSchema: toolSchema(def),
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
				tool, args, ok := t.resolveProxyTool(name, input)
				if !ok {
					t.mu.Unlock()
					return nil, fs.ErrInvalid
				}
				input = args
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
				if t.caps.Vision && !t.noImages {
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
	t          *turn
	id, name   string
	input      any
	autoReview bool
}
type invocationKey struct{}

func (i invocation) request(mode, key, reason string) error {
	if mode == PermissionModeBypass {
		return i.t.ctx.Err()
	}
	// Only Auto may read or create remembered grants for this thread.
	if mode != PermissionModeAuto {
		key = ""
	}
	resume := i.t.pause()
	defer resume()
	decision, err := i.t.s.Approvals.Request(i.t.ctx, ApprovalRequest{AutoReview: i.autoReview, ThreadID: i.t.thread.ID, RunID: i.t.msg.RunID, ToolCallID: i.id, ToolName: i.name, GrantKey: i.t.clean(key), Reason: i.t.clean(reason), Input: i.input})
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
	i.autoReview = autoReviewMCP(server, tool)
	mode := i.t.permissionMode()
	if mode == PermissionModeAuto && autoReviewMCP(server, tool) {
		return ctx.Err()
	}
	if server == BeePlayerMCPServerID {
		return i.request(mode, i.name, "Allow the BeePlayer MCP tool to run?")
	}
	return i.request(mode, i.name, "Allow the external MCP tool to run?")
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
	i := invocation{t: t, id: id, name: tool.Name, input: t.safeValue(input)}
	mode := t.permissionMode()
	if tool.RequiresMemory {
		enabled, err := t.s.MemoryEnabled(t.ctx)
		if err != nil {
			return out, err
		}
		if !enabled {
			return out, ErrDenied
		}
		// Only reading or saving local preferences can be auto-approved.
		// Deleting a fact and searching unrelated chats always ask in Auto.
		i.autoReview = tool.Name == "remember" || tool.Name == "recall"
	}
	if tool.RequiresApproval != nil && !(mode == PermissionModeAuto && i.autoReview) {
		if ask, key, reason := tool.RequiresApproval(tc, raw); ask {
			if err = i.request(mode, key, reason); err != nil {
				return out, err
			}
		}
	}
	if err = t.ctx.Err(); err != nil {
		return out, err
	}
	ctx := context.WithValue(t.ctx, invocationKey{}, i)
	if mode == PermissionModeAsk {
		ctx = mcp.WithRequiredApproval(ctx)
	}
	out, err = tool.Execute(ctx, tc, raw)
	if err == nil && out.UISpec != nil {
		resume := t.pause()
		defer resume()
		out.JSON, err = t.s.Questions.Request(t.ctx, approval.QuestionRequest{ThreadID: tc.ThreadID, RunID: tc.RunID, ToolCallID: id, Spec: *out.UISpec})
	}
	return out, err
}

func (s *Service) approvalPending(req ApprovalRequest) {
	if t := s.current(req.ThreadID); t != nil {
		// A mode change may have occurred between the initial policy check and enqueue.
		if mode := t.permissionMode(); mode == PermissionModeBypass || mode == PermissionModeAuto && req.AutoReview {
			_ = s.Approvals.Decide(req.ID, ApprovalDecision{Action: ApprovalAllow})
			return
		}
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

// ACP decisions are always single-use, including automatically reviewed queries.
func (t *turn) permission(ctx context.Context, params *jsjson.Object) (any, error) {
	cancel := jsjson.Obj("outcome", jsjson.Obj("outcome", "cancelled"))
	var req struct {
		ToolCall struct {
			ToolCallID, Title, Kind string
			RawInput                any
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
	meta, _ := params.Get("_meta")
	if q := acpcli.ParsePermissionMeta(meta); q != nil {
		for _, opt := range req.Options {
			if opt.Kind != "allow_once" || opt.OptionID == "" {
				continue
			}
			action, answers := t.askACP(ctx, q, req.ToolCall.ToolCallID)
			if action != "accept" {
				return cancel, nil
			}
			return jsjson.Obj("outcome", jsjson.Obj("outcome", "selected", "optionId", opt.OptionID, "_meta", acpcli.PermissionOutcomeMeta(q, answers))), nil
		}
		return cancel, nil
	}
	for _, opt := range req.Options {
		if opt.Kind != "allow_once" || opt.OptionID == "" {
			continue
		}
		allow := jsjson.Obj("outcome", jsjson.Obj("outcome", "selected", "optionId", opt.OptionID))
		// Select only a single-use option. An adapter's allow_always can write
		// global CLI policy that would outlive this thread and its mode.
		mode := t.permissionMode()
		if mode == PermissionModeBypass || mode == PermissionModeAuto && t.autoReviewProxyRequest(req.ToolCall.Kind, req.ToolCall.RawInput) {
			return allow, nil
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
		i := invocation{t: t, id: id, name: name, input: req.ToolCall.RawInput, autoReview: t.autoReviewProxyRequest(req.ToolCall.Kind, req.ToolCall.RawInput)}
		if i.request(mode, "", fmt.Sprintf("Allow %s once?", name)) == nil {
			return allow, nil
		}
		t.mu.Lock()
		t.result(id, name, ToolOutput{}, ErrDenied)
		t.mu.Unlock()
		break
	}
	return cancel, nil
}

// Called with the turn lock. A long-lived proxy must never close over an old
// turn's tool catalog, permissions, or activated schemas.
func (t *turn) resolveProxyTool(name string, input any) (Tool, any, bool) {
	viaDiscovery := name == "CallMCPTool"
	if viaDiscovery {
		var call struct {
			Name      string
			Arguments map[string]any
		}
		if json.Unmarshal([]byte(jsonText(input)), &call) != nil || call.Arguments == nil {
			return Tool{}, nil, false
		}
		if !t.activeTools[call.Name] {
			return Tool{}, nil, false
		}
		name, input = call.Name, call.Arguments
	}
	for _, tool := range t.tools {
		if tool.Name != name {
			continue
		}
		if viaDiscovery {
			_, _, remote := mcp.ParseToolName(name)
			if !remote && !tool.DeferLoading {
				break
			}
		}
		if tool.DeferLoading && t.activeTools != nil && !t.activeTools[name] {
			break
		}
		return tool, input, true
	}
	return Tool{}, nil, false
}

// ACP elicitation and the older permission envelope share the same pending
// card. The wire response is returned to the CLI, never saved as tool output.
func (t *turn) elicit(ctx context.Context, _ string, params any) (any, error) {
	t.mu.Lock()
	if !t.accepting || t.ctx.Err() != nil {
		t.mu.Unlock()
		return jsjson.Obj("action", "cancel"), nil
	}
	t.proxyCalls.Add(1)
	t.mu.Unlock()
	defer t.proxyCalls.Done()
	q := acpcli.ParseElicitation(params)
	if q == nil {
		return jsjson.Obj("action", "decline"), nil
	}
	id := ""
	if obj, ok := params.(*jsjson.Object); ok {
		if sid := obj.GetString("sessionId"); sid != "" && sid != t.run.ACPSessionID {
			return jsjson.Obj("action", "cancel"), nil
		}
		id = obj.GetString("toolCallId")
	}
	action, answers := t.askACP(ctx, q, id)
	if action != "accept" {
		return jsjson.Obj("action", action), nil
	}
	return jsjson.Obj("action", "accept", "content", acpcli.ElicitationResponseContent(q, answers)), nil
}

func (t *turn) askACP(ctx context.Context, q *acpcli.ParsedQuestion, id string) (string, []acpcli.QuestionAnswer) {
	if id == "" {
		id = rand.Text()
	}
	spec := UISpec{Type: "AskUserQuestion"}
	for i, item := range q.Questions {
		row := UIQuestion{ID: fmt.Sprint(i + 1), Question: t.clean(item.Question), AllowCustom: item.AllowCustomAnswer, MultiSelect: item.MultiSelect, Secret: item.IsSecret != nil && *item.IsSecret}
		if spec.Title == "" {
			spec.Title = t.clean(item.Header)
		}
		for _, o := range item.Options {
			row.Options = append(row.Options, UIOption{Value: t.clean(o.Label), Label: t.clean(o.Label), Description: t.clean(o.Description)})
		}
		spec.Questions = append(spec.Questions, row)
	}
	wait, cancel := context.WithCancel(t.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	resume := t.pause()
	defer resume()
	t.mu.Lock()
	if t.callPart(id) == nil {
		t.call(id, "AskUserQuestion", nil, nil)
	}
	t.mu.Unlock()
	res, err := t.s.Questions.Request(wait, approval.QuestionRequest{ThreadID: t.thread.ID, RunID: t.run.ID, ToolCallID: id, Spec: spec})
	if err != nil {
		res.Action = "cancel"
	}
	t.mu.Lock()
	if p := t.callPart(id); p != nil && (p.State == "input-requested" || p.State == "input-available") {
		t.result(id, "AskUserQuestion", ToolOutput{Text: res.Action}, err)
	}
	t.mu.Unlock()
	var answers []acpcli.QuestionAnswer
	for _, ans := range res.Answers {
		answers = append(answers, acpcli.QuestionAnswer{Selected: ans.Selected, Custom: ans.Custom})
	}
	return res.Action, answers
}
