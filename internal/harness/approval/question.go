// Adapted from Alma server-go/internal/userquestion.
// Copyright (c) 2025-2026 yetone. MIT license, see ../modelcaps/LICENSE.alma.

package approval

import (
	"context"
	"crypto/rand"
	"fmt"
	"io/fs"
	"slices"
	"time"

	harness "github.com/nexmoe/BeePlayer/internal/harness/shared"
)

// QuestionRequest identifies a pending AskUserQuestion or show_ui card.
type QuestionRequest struct {
	ID         string         `json:"requestId"`
	ThreadID   string         `json:"threadId"`
	RunID      string         `json:"runId,omitempty"`
	ToolCallID string         `json:"toolCallId,omitempty"`
	Spec       harness.UISpec `json:"uiSpec"`
	CreatedAt  time.Time      `json:"createdAt"`
}

// QuestionDispatcher tracks interactive cards independently of tool approvals.
// Set OnPending before use. The callback should return promptly and may respond.
type QuestionDispatcher struct {
	pending   pendingRequests[QuestionRequest, harness.UIResponse]
	OnPending func(QuestionRequest)
}

// NewQuestionDispatcher constructs an in-process card dispatcher.
func NewQuestionDispatcher() *QuestionDispatcher { return &QuestionDispatcher{} }

// Request waits for an answer or cancellation.
func (d *QuestionDispatcher) Request(ctx context.Context, req QuestionRequest) (harness.UIResponse, error) {
	if req.ThreadID == "" {
		return harness.UIResponse{}, fs.ErrInvalid
	}
	if req.ID == "" {
		req.ID = rand.Text()
	}
	req.CreatedAt = time.Now().UTC()
	req, err := snapshot(req)
	if err != nil {
		return harness.UIResponse{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	entry, err := d.pending.add(ctx, req.ID, req.ThreadID, req)
	if err != nil {
		return harness.UIResponse{}, err
	}
	if d.OnPending != nil {
		d.OnPending(copySnapshot(req))
	}
	return d.pending.wait(entry)
}

// Respond resolves a card with an accept, decline, or cancel action. Invalid
// answers leave the request pending so the user can correct them.
func (d *QuestionDispatcher) Respond(reqID string, response harness.UIResponse) error {
	entry := d.pending.find(reqID)
	if entry == nil {
		return fs.ErrNotExist
	}
	switch response.Action {
	case "accept":
		if err := validateAnswers(entry.request.Spec.Questions, response.Answers); err != nil {
			return err
		}
	case "decline", "cancel":
		response.Answers, response.Values = nil, nil
	default:
		return fs.ErrInvalid
	}
	response.RequestID = reqID
	result, err := snapshot(response)
	if err != nil {
		return err
	}
	if !d.pending.claim(entry) {
		return fs.ErrNotExist
	}
	if err := entry.ctx.Err(); err != nil {
		entry.done <- outcome[harness.UIResponse]{err: err}
		return err
	}
	entry.done <- outcome[harness.UIResponse]{value: result}
	return nil
}

func validateAnswers(questions []harness.UIQuestion, answers []harness.UIAnswer) error {
	if len(answers) != len(questions) {
		return fmt.Errorf("question: expected %d answers, received %d: %w", len(questions), len(answers), fs.ErrInvalid)
	}
	for i, answer := range answers {
		question := questions[i]
		if (!question.AllowCustom && answer.Custom != "") || (!question.MultiSelect && len(answer.Selected) > 1) {
			return fmt.Errorf("question: invalid answer for %q: %w", question.ID, fs.ErrInvalid)
		}
		seen := make(map[string]bool, len(answer.Selected))
		for _, selection := range answer.Selected {
			if seen[selection] || !slices.ContainsFunc(question.Options, func(option harness.UIOption) bool { return option.Value == selection }) {
				return fmt.Errorf("question: invalid option for %q: %w", question.ID, fs.ErrInvalid)
			}
			seen[selection] = true
		}
	}
	return nil
}

// Pending lists cards in arrival order. Empty threadID lists every card.
func (d *QuestionDispatcher) Pending(threadID string) []QuestionRequest {
	return d.pending.list(threadID)
}

// CancelThread unblocks waiting cards in the thread.
func (d *QuestionDispatcher) CancelThread(threadID string) {
	d.pending.cancelThread(threadID)
}
