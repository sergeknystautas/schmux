package chat

import "testing"

const (
	acpHandshakeError = `{"jsonrpc":"2.0","id":3,"error":{"code":-32602,"message":"Unknown model ID: x"}}`
	acpCancelLine     = `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s-1"}}`
)

// feedACP feeds fixture lines from..to (1-based, inclusive) as harness records.
func feedACP(tr *NudgeTracker, lines [][]byte, from, to int) {
	for i := from; i <= to; i++ {
		tr.Rec(recHarness(lines[i-1]))
	}
}

// acpTurn starts a turn the way the runtime does: the user message, then its dispatch marker.
func acpTurn(tr *NudgeTracker) {
	tr.Rec(recUser("hi"))
	tr.Rec(NewUserMessageDispatch("msg-1"))
}

func TestNudgeAntigravity_HeldBeforeHandshake(t *testing.T) {
	tr := NewNudgeTracker(ProtocolAntigravity)
	tr.Rec(recUser("hi"))
	assertNudge(t, tr, "Working", "")
}

func TestNudgeAntigravity_TurnCompletes(t *testing.T) {
	lines := acpFixtureLines(t, "main.out.jsonl")
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	for i := 7; i <= 11; i++ {
		feedACP(tr, lines, i, i)
		assertNudge(t, tr, "Working", "")
	}
	feedACP(tr, lines, 12, 12)
	assertNudge(t, tr, "Completed", "Done")
}

func TestNudgeAntigravity_PermissionNeedsInput(t *testing.T) {
	lines := acpFixtureLines(t, "main.out.jsonl")
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	feedACP(tr, lines, 13, 16)
	assertNudge(t, tr, "Needs Input", "Approve run_command: echo ok > spike.txt")
	tr.Rec(recControl([]byte(`{"jsonrpc":"2.0","id":"1","result":{"outcome":{"outcome":"selected","optionId":"allow"}}}`)))
	assertNudge(t, tr, "Working", "")
}

func TestNudgeAntigravity_CancelIsIdle(t *testing.T) {
	lines := acpFixtureLines(t, "main.out.jsonl")
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	feedACP(tr, lines, 22, 30)
	tr.Rec(recControl([]byte(acpCancelLine)))
	if !tr.interrupted {
		t.Fatal("session/cancel must record interrupt intent")
	}
	feedACP(tr, lines, 31, 31)
	assertNudge(t, tr, "Idle", "")
}

func TestNudgeAntigravity_CancelClearsUnansweredRequest(t *testing.T) {
	lines := acpFixtureLines(t, "main.out.jsonl")
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	feedACP(tr, lines, 32, 35)
	assertNudge(t, tr, "Needs Input", "Approve run_command: echo two > spike2.txt")
	tr.Rec(recControl([]byte(acpCancelLine)))
	feedACP(tr, lines, 36, 38)
	assertNudge(t, tr, "Idle", "")
	if len(tr.pending) != 0 {
		t.Fatalf("pending = %v, want none", tr.pending)
	}
}

func TestNudgeAntigravity_PromptErrorIsError(t *testing.T) {
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	tr.Rec(recHarness([]byte(`{"jsonrpc":"2.0","id":10,"error":{"code":-32603,"message":"boom"}}`)))
	assertNudge(t, tr, "Error", "boom")
	acpTurn(tr)
	assertNudge(t, tr, "Working", "")
}

func TestNudgeAntigravity_UnknownStopReasonIsError(t *testing.T) {
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	tr.Rec(recHarness([]byte(`{"id":10,"result":{"stopReason":"max_tokens"}}`)))
	assertNudge(t, tr, "Error", "max_tokens")
}

func TestNudgeAntigravity_HandshakeErrorSurvivesQueuedMessages(t *testing.T) {
	for _, messageFirst := range []bool{false, true} {
		name := "error before message"
		if messageFirst {
			name = "message before error"
		}
		t.Run(name, func(t *testing.T) {
			tr := NewNudgeTracker(ProtocolAntigravity)
			if messageFirst {
				tr.Rec(recUser("hi"))
			}
			tr.Rec(recHarness([]byte(acpHandshakeError)))
			assertNudge(t, tr, "Error", "Unknown model ID: x")
			tr.Rec(recUser("are you there?"))
			assertNudge(t, tr, "Error", "Unknown model ID: x")
		})
	}
}

func TestNudgeAntigravity_OtherServerRequest(t *testing.T) {
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	tr.Rec(recHarness([]byte(`{"jsonrpc":"2.0","id":"9","method":"fs/read_text_file","params":{}}`)))
	assertNudge(t, tr, "Needs Input", "Respond to fs/read_text_file")
}

// E5: a failed turn arrives as prose followed by end_turn. Nothing classifies prose.
func TestNudgeAntigravity_ProseFailureReadsCompleted(t *testing.T) {
	tr := NewNudgeTracker(ProtocolAntigravity)
	acpTurn(tr)
	tr.Rec(recHarness([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"⚠ failed to construct executor: plan model not specified; you must specify a valid model"}}}}`)))
	tr.Rec(recHarness([]byte(`{"jsonrpc":"2.0","id":10,"result":{"stopReason":"end_turn"}}`)))
	assertNudge(t, tr, "Completed", "Done")
}

func TestNudgeAntigravity_SessionEndedResets(t *testing.T) {
	tr := NewNudgeTracker(ProtocolAntigravity)
	tr.Rec(recHarness([]byte(acpHandshakeError)))
	assertNudge(t, tr, "Error", "Unknown model ID: x")
	tr.Rec(recSessionEnded())
	assertNudge(t, tr, "Idle", "")
}
