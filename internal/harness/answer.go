package harness

// answerMessage is the subset of Alma's native wire envelope needed for the
// trailing-answer decision. Never rewrite the original reasoning for replay.
type answerMessage struct {
	ID       string  `json:"id"`
	Message  Message `json:"message"`
	Metadata struct {
		Stopped       bool   `json:"stopped"`
		TurnEndReason string `json:"turnEndReason"`
	} `json:"metadata"`
}

// AnswerIndex locates an otherwise missing final answer. The marker on
// completed parts survives history reloads when the run is no longer mounted.
func AnswerIndex(msg Message, streaming bool, status RunStatus) int {
	if streaming || status != "" && status != RunCompleted {
		return -1
	}
	idx := n1PromoteIndex(&answerMessage{ID: msg.ID, Message: msg}, false)
	if idx < 0 {
		return -1
	}
	pt := msg.Parts[idx]
	// Only the runner sees the provider's raw end reason. A turn with
	// useful tools can finish without its trailing reasoning being an answer.
	if pt.ParentToolCallID != "" || (msg.RunID != "" && pt.State != "answer") {
		return -1
	}
	return idx
}

func (t *turn) finalReasoningIndex(reason string) int {
	env := answerMessage{ID: t.msg.ID, Message: t.msg}
	env.Metadata.TurnEndReason = reason
	i := n1PromoteIndex(&env, false)
	if i < 0 || t.msg.Parts[i].ParentToolCallID != "" {
		return -1
	}
	return i
}
