package approval_test

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nexmoe/BeePlayer/internal/harness"
	"github.com/nexmoe/BeePlayer/internal/harness/approval"
)

func assertOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func receive[T any](t *testing.T, channel <-chan T) T {
	t.Helper()
	select {
	case v := <-channel:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dispatcher")
		var zero T
		return zero
	}
}

type approvalOutcome struct {
	decision harness.ApprovalDecision
	err      error
}

func requestAsync(ctx context.Context, d *approval.Dispatcher, req harness.ApprovalRequest) <-chan approvalOutcome {
	ch := make(chan approvalOutcome, 1)
	go func() {
		decision, err := d.Request(ctx, req)
		ch <- approvalOutcome{decision, err}
	}()
	return ch
}

func TestConcurrentApprovalsAndRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "agent.db")
	store, err := harness.OpenStore(ctx, path)
	assertOK(t, err)
	t.Cleanup(func() { assertOK(t, store.Close()) })
	thread, err := store.CreateFreeChat(ctx, "video", "review")
	assertOK(t, err)
	other, err := store.CreateFreeChat(ctx, "video", "second")
	assertOK(t, err)

	d := approval.NewDispatcher(store)
	raised := make(chan harness.ApprovalRequest, 8)
	d.OnPending = func(req harness.ApprovalRequest) { raised <- req }
	request := func(id string) harness.ApprovalRequest {
		return harness.ApprovalRequest{
			ID: id, ThreadID: thread.ID, ToolName: "tool", GrantKey: "scoped/" + id,
			Input: map[string]any{"argument": id},
		}
	}

	once := requestAsync(ctx, d, request("once"))
	remember := requestAsync(ctx, d, request("remember"))
	deny := requestAsync(ctx, d, request("deny"))
	for range 3 {
		receive(t, raised)
	}
	pending := d.Pending(thread.ID)
	if len(pending) != 3 || len(d.Pending(other.ID)) != 0 {
		t.Fatalf("pending approvals: %v", pending)
	}
	pending[0].Input.(map[string]any)["argument"] = "edited"
	if d.Pending(thread.ID)[0].Input.(map[string]any)["argument"] == "edited" {
		t.Fatal("pending request exposed internal state")
	}

	assertOK(t, d.Decide("deny", harness.ApprovalDecision{Action: harness.ApprovalDeny, Remember: true, Reason: " declined "}))
	assertOK(t, d.Decide("remember", harness.ApprovalDecision{Action: harness.ApprovalAllow, Remember: true}))
	assertOK(t, d.Decide("once", harness.ApprovalDecision{Action: harness.ApprovalAllow}))
	for _, expected := range []struct {
		ch       <-chan approvalOutcome
		id       string
		action   harness.ApprovalAction
		remember bool
	}{
		{once, "once", harness.ApprovalAllow, false},
		{remember, "remember", harness.ApprovalAllow, true},
		{deny, "deny", harness.ApprovalDeny, false},
	} {
		result := receive(t, expected.ch)
		if result.err != nil || result.decision.Action != expected.action || result.decision.Remember != expected.remember ||
			result.decision.RequestID != expected.id {
			t.Fatalf("decision for %s: %+v", expected.id, result)
		}
	}
	if len(d.Pending("")) != 0 || !errors.Is(d.Decide("once", harness.ApprovalDecision{Action: harness.ApprovalAllow}), fs.ErrNotExist) {
		t.Fatal("resolved request remained pending")
	}

	assertOK(t, store.Close())
	store, err = harness.OpenStore(ctx, path)
	assertOK(t, err)
	reopened := approval.NewDispatcher(store)
	reopened.OnPending = d.OnPending
	grants, err := store.ListToolGrants(ctx, thread.ID)
	assertOK(t, err)
	if len(grants) != 1 || grants[0].GrantKey != "scoped/remember" {
		t.Fatalf("grants after reopening: %v", grants)
	}
	auto := receive(t, requestAsync(ctx, reopened, request("remember")))
	if auto.err != nil || auto.decision.Action != harness.ApprovalAllow || auto.decision.Remember {
		t.Fatalf("remembered approval: %+v", auto)
	}
	for _, id := range []string{"once", "deny"} {
		waiting := requestAsync(ctx, reopened, request(id))
		if next := receive(t, raised); next.ID != id {
			t.Fatalf("expected pending %q, got %q", id, next.ID)
		}
		reopened.CancelThread(thread.ID)
		if result := receive(t, waiting); !errors.Is(result.err, context.Canceled) {
			t.Fatalf("cancelled request %s: %+v", id, result)
		}
	}
	cross := request("remember")
	cross.ThreadID = other.ID
	waiting := requestAsync(ctx, reopened, cross)
	if next := receive(t, raised); next.ThreadID != other.ID {
		t.Fatalf("cross-thread approval: %v", next)
	}
	reopened.CancelThread(thread.ID)
	if len(reopened.Pending(other.ID)) != 1 {
		t.Fatal("cancelling one thread resolved another thread's request")
	}
	reopened.CancelThread(other.ID)
	if got := receive(t, waiting); !errors.Is(got.err, context.Canceled) {
		t.Fatalf("cross-thread cancellation: %+v", got)
	}
}

func TestApprovalContextCancellationAndDuplicate(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := approval.NewDispatcher(nil)
	raised := make(chan harness.ApprovalRequest, 1)
	d.OnPending = func(req harness.ApprovalRequest) { raised <- req }
	req := harness.ApprovalRequest{ID: "same", ThreadID: "thread", ToolName: "write"}
	waiting := requestAsync(ctx, d, req)
	receive(t, raised)
	if _, err := d.Request(t.Context(), req); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("duplicate request: %v", err)
	}
	if err := d.Decide(req.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow, Remember: true}); !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("remember without scope or store: %v", err)
	}
	cancel()
	if result := receive(t, waiting); !errors.Is(result.err, context.Canceled) || len(d.Pending("")) != 0 {
		t.Fatalf("context cancellation: %+v", result)
	}
}

type failingGrantStore struct {
	err error
}

func (s failingGrantStore) GetToolGrant(context.Context, string, string) (harness.ToolGrant, error) {
	return harness.ToolGrant{}, fs.ErrNotExist
}

func (s failingGrantStore) PutToolGrant(context.Context, harness.ToolGrant) error { return s.err }

func TestApprovalGrantWriteFailure(t *testing.T) {
	writeErr := errors.New("disk unavailable")
	d := approval.NewDispatcher(failingGrantStore{err: writeErr})
	raised := make(chan harness.ApprovalRequest, 1)
	d.OnPending = func(req harness.ApprovalRequest) { raised <- req }
	waiting := requestAsync(t.Context(), d, harness.ApprovalRequest{ThreadID: "thread", GrantKey: "key"})
	req := receive(t, raised)
	if req.ID == "" || !errors.Is(d.Decide(req.ID, harness.ApprovalDecision{Action: harness.ApprovalAllow, Remember: true}), writeErr) {
		t.Fatalf("write failure was not returned for %v", req)
	}
	if result := receive(t, waiting); !errors.Is(result.err, writeErr) || result.decision.Action != "" {
		t.Fatalf("write failure authorized a tool: %+v", result)
	}
}

func TestApprovalReminders(t *testing.T) {
	t.Run("a decision made immediately never sends a reminder", func(t *testing.T) {
		// Given a consumer that answers synchronously.
		d := approval.NewDispatcher(nil)
		d.OnPending = func(req harness.ApprovalRequest) {
			assertOK(t, d.Decide(req.ID, harness.ApprovalDecision{Action: harness.ApprovalDeny}))
		}
		d.OnWaiting = func(string) func() {
			t.Fatal("reminded about an answered request")
			return nil
		}
		// When the request is posted, then the decision is final.
		got, err := d.Request(t.Context(), harness.ApprovalRequest{ThreadID: "chat"})
		assertOK(t, err)
		if got.Action != harness.ApprovalDeny || d.PendingCount() != 0 {
			t.Fatalf("unexpected decision: %+v", got)
		}
	})
	t.Run("cancelling a pending request stops its reminder", func(t *testing.T) {
		// Given a request with a running reminder.
		d := approval.NewDispatcher(nil)
		started := make(chan string, 1)
		stopped := make(chan struct{})
		d.OnWaiting = func(id string) func() {
			started <- id
			return func() { close(stopped) }
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := requestAsync(ctx, d, harness.ApprovalRequest{ID: "one", ThreadID: "chat"})
		if receive(t, started) != "one" || d.PendingCount() != 1 {
			t.Fatal("missing pending approval")
		}
		// When the turn stops, then cleanup runs before Request returns.
		cancel()
		if !errors.Is(receive(t, result).err, context.Canceled) || d.PendingCount() != 0 {
			t.Fatal("cancelled request is still waiting")
		}
		select {
		case <-stopped:
		default:
			t.Fatal("reminder outlived its request")
		}
	})
}

func TestQuestionDispatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := approval.NewQuestionDispatcher()
	raised := make(chan approval.QuestionRequest, 3)
	d.OnPending = func(req approval.QuestionRequest) { raised <- req }
	start := func(req approval.QuestionRequest) <-chan outcome[harness.UIResponse] {
		ch := make(chan outcome[harness.UIResponse], 1)
		go func() {
			value, err := d.Request(ctx, req)
			ch <- outcome[harness.UIResponse]{value: value, err: err}
		}()
		return ch
	}
	question := start(approval.QuestionRequest{
		ID: "q", ThreadID: "thread", Spec: harness.UISpec{Type: "AskUserQuestion", Questions: []harness.UIQuestion{
			{ID: "lang", Question: "Which language?", Options: []harness.UIOption{{Value: "en", Label: "English"}}},
		}},
	})
	form := start(approval.QuestionRequest{ID: "form", ThreadID: "thread", Spec: harness.UISpec{Type: "show_ui"}})
	other := start(approval.QuestionRequest{ID: "other", ThreadID: "other-thread"})
	for range 3 {
		receive(t, raised)
	}
	if len(d.Pending("thread")) != 2 || len(d.Pending("")) != 3 {
		t.Fatal("concurrent cards were not registered")
	}
	err := d.Respond("q", harness.UIResponse{Action: "accept", Answers: []harness.UIAnswer{{Selected: []string{"unknown"}}}})
	if !errors.Is(err, fs.ErrInvalid) || len(d.Pending("thread")) != 2 {
		t.Fatalf("invalid answer did not keep the card pending: %v", err)
	}
	assertOK(t, d.Respond("q", harness.UIResponse{Action: "accept", Answers: []harness.UIAnswer{{Selected: []string{"en"}}}}))
	assertOK(t, d.Respond("form", harness.UIResponse{Action: "accept", Values: map[string]any{"confirmed": true}}))
	if result := receive(t, question); result.err != nil || result.value.Answers[0].Selected[0] != "en" {
		t.Fatalf("question answer: %+v", result)
	}
	if result := receive(t, form); result.err != nil || result.value.Values["confirmed"] != true {
		t.Fatalf("form result: %+v", result)
	}
	d.CancelThread("other-thread")
	if result := receive(t, other); !errors.Is(result.err, context.Canceled) || len(d.Pending("")) != 0 {
		t.Fatalf("card cancellation: %+v", result)
	}
}

type outcome[T any] struct {
	value T
	err   error
}

func TestInteractionTimeouts(t *testing.T) {
	t.Run("user leaves approvals and questions open", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			// Given a question and an approval with no client response.
			approvals := approval.NewDispatcher(nil)
			questions := approval.NewQuestionDispatcher()
			ctx := t.Context()
			start := time.Now()
			a := requestAsync(ctx, approvals, harness.ApprovalRequest{ThreadID: "test"})
			// When the question expires independently of the approval.
			_, err := questions.Request(ctx, approval.QuestionRequest{ThreadID: "test"})
			if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != 10*time.Minute || approvals.PendingCount() != 1 {
				t.Fatal(err, time.Since(start))
			}
			// Then the approval expires a day after it was posted.
			result := <-a
			if !errors.Is(result.err, context.DeadlineExceeded) || time.Since(start) != 24*time.Hour || approvals.PendingCount() != 0 {
				t.Fatal(result.err, time.Since(start))
			}
		})
	})
}
