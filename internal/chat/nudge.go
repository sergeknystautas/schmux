package chat

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Nudge is the existing Session.Nudge payload, derived from the headless wire.
type Nudge struct {
	State   string `json:"state"`
	Summary string `json:"summary"`
	Source  string `json:"source"`
}

func (n Nudge) Equal(o Nudge) bool { return n == o }

type pendingRequest struct {
	id      string
	summary string
	count   int // questions in this request, or one approval/unsupported action
}

// NudgeTracker tracks only the waiting-for field. Runtime serializes access.
// Feed control records only after successful input writes, including on replay.
type NudgeTracker struct {
	protoName   string
	openTurn    bool
	queued      bool // Codex input awaiting turn/started; mid-turn sends steer
	interrupted bool // intent, not confirmation
	completed   bool
	errorMsg    string
	pending     []pendingRequest

	// background holds the descriptions of Claude's running background
	// tasks. Each system/background_tasks_changed event carries the full
	// list and replaces it. It survives turn boundaries and system/init;
	// only a session-ended record (full reset) clears it.
	background []string

	// Keep the active message separate so its echo cannot consume an identical
	// queued follow-up. Claude marks consumed messages with isReplay.
	claudeActive *string
	claudeQueue  []string
	// claudeDaemonHeld is true once schmux has started owning the
	// Claude queue (the first user_message_dispatch marker has landed).
	// From that point on, user messages wait in claudeHeld instead of
	// claudeQueue and harness output never consumes them: the runtime
	// dispatches exactly one held message per terminal result, paired
	// with a marker.
	claudeDaemonHeld bool
	// claudeHeld lists the ids of user messages accepted but not yet
	// dispatched in daemon-held mode. Each dispatch marker removes its id.
	claudeHeld   []string
	threadID     string
	activeTurnID string
	// acpHandshakeFailed is set when agy answered initialize, session/new, or
	// session/set_model with an error. Like a Codex thread that never started,
	// the error outlives queued messages and outranks Working.
	acpHandshakeFailed bool

	// onTurnError receives live turn errors and startup auth rejections. replaying
	// suppresses it: daemon restart must not re-derive state from history
	// (spec: nothing is rebuilt on load).
	onTurnError func(turnError)
	replaying   bool
}

type turnError struct {
	text           string
	apiErrorStatus int
}

func NewNudgeTracker(protoName string) *NudgeTracker {
	return &NudgeTracker{protoName: protoName}
}

func (t *NudgeTracker) Rec(r Record) {
	switch r.Type {
	case RecordUserMessage:
		// Queued input cannot recover a Codex thread that failed to start, or
		// an Antigravity handshake that failed.
		if (t.protoName != ProtocolCodex || t.threadID != "") && !t.acpHandshakeFailed {
			t.errorMsg = ""
		}
		if t.protoName == ProtocolClaude {
			if t.claudeDaemonHeld {
				t.claudeHeld = append(t.claudeHeld, r.ID)
			} else if !t.openTurn && len(t.claudeQueue) == 0 {
				t.startClaudeTurn(r.Text)
			} else {
				t.claudeQueue = append(t.claudeQueue, r.Text)
			}
		} else if !t.openTurn {
			t.queued = true
		}
	case RecordUserMessageDispatch:
		// The first dispatch marker flips Claude into daemon-held mode:
		// from this record forward, schmux owns the queue. Legacy
		// claudeQueue and claudeActive are cleared so the new turn
		// can build its own. The runtime appends one marker per
		// dispatched user_message, right before writing it to the
		// harness, so each marker consumes its held message and opens
		// the turn. A turn interrupted before any assistant output
		// still consumed its message. Antigravity sends no turn-started
		// line, so its marker is the only thing that opens a turn.
		if t.protoName == ProtocolAntigravity {
			t.openTurn, t.queued, t.interrupted, t.completed = true, false, false, false
			if !t.acpHandshakeFailed {
				t.errorMsg = ""
			}
			break
		}
		if t.protoName != ProtocolClaude {
			break
		}
		if !t.claudeDaemonHeld {
			t.claudeDaemonHeld = true
			t.claudeQueue = nil
			t.claudeActive = nil
		}
		for i, id := range t.claudeHeld {
			if id == r.ID {
				t.claudeHeld = append(t.claudeHeld[:i], t.claudeHeld[i+1:]...)
				break
			}
		}
		t.openTurn = true
		t.interrupted = false
		t.errorMsg = ""
	case RecordControl:
		t.observeControl(r.Line)
	case RecordHarness:
		switch t.protoName {
		case ProtocolClaude:
			t.observeClaude(r.Line)
		case ProtocolCodex:
			t.observeCodex(r.Line)
		case ProtocolAntigravity:
			t.observeAntigravity(r.Line)
		}
	case RecordSession:
		if r.Event == "ended" {
			*t = NudgeTracker{protoName: t.protoName}
		}
	}
}

func (t *NudgeTracker) startClaudeTurn(text string) {
	t.openTurn = true
	t.interrupted = false
	t.errorMsg = ""
	t.claudeActive = &text
}

// WroteControl resolves exactly one successfully answered server request.
func (t *NudgeTracker) WroteControl(id string) {
	for i, p := range t.pending {
		if p.id == id {
			t.pending = append(t.pending[:i], t.pending[i+1:]...)
			return
		}
	}
}

// WroteInterrupt records intent. Only a terminal harness result confirms it.
func (t *NudgeTracker) WroteInterrupt() {
	if t.openTurn {
		t.interrupted = true
	}
}

func (t *NudgeTracker) Result() Nudge {
	n := Nudge{State: "Idle", Source: "headless"}
	switch {
	case len(t.pending) > 0:
		n.State, n.Summary = "Needs Input", t.pending[0].summary
		count := 0
		for _, p := range t.pending {
			count += p.count
		}
		if count > 1 {
			n.Summary += " (+" + strconv.Itoa(count-1) + " more)"
		}
	case ((t.protoName == ProtocolCodex && t.threadID == "") || t.acpHandshakeFailed) && t.errorMsg != "":
		n.State, n.Summary = "Error", t.errorMsg
	case t.openTurn || t.queued || len(t.claudeQueue) > 0 || len(t.claudeHeld) > 0:
		n.State = "Working"
	case t.errorMsg != "":
		n.State, n.Summary = "Error", t.errorMsg
	case len(t.background) > 0:
		n.State, n.Summary = "Background", t.background[0]
		if len(t.background) > 1 {
			n.Summary += " (+" + strconv.Itoa(len(t.background)-1) + " more)"
		}
	case t.completed:
		n.State, n.Summary = "Completed", "Done"
	}
	return n
}

func (t *NudgeTracker) addPending(p pendingRequest) {
	if p.id == "" {
		return
	}
	for _, existing := range t.pending {
		if existing.id == p.id {
			return
		}
	}
	if p.count == 0 {
		p.count = 1
	}
	t.pending = append(t.pending, p)
}

func (t *NudgeTracker) observeControl(line []byte) {
	if id := extractControlRequestID(line, t.protoName); id != "" {
		t.WroteControl(id)
		return
	}
	var v struct {
		Type    string `json:"type"`
		Method  string `json:"method"`
		Request struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	if (t.protoName == ProtocolClaude && v.Type == "control_request" && v.Request.Subtype == "interrupt") ||
		(t.protoName == ProtocolCodex && v.Method == "turn/interrupt") ||
		(t.protoName == ProtocolAntigravity && v.Method == "session/cancel") {
		t.WroteInterrupt()
	}
}

func (t *NudgeTracker) observeClaude(line []byte) {
	var v struct {
		Type           string          `json:"type"`
		Subtype        string          `json:"subtype"`
		Parent         string          `json:"parent_tool_use_id"`
		RequestID      string          `json:"request_id"`
		Request        json.RawMessage `json:"request"`
		IsError        bool            `json:"is_error"`
		IsReplay       bool            `json:"isReplay"`
		APIErrorStatus int             `json:"api_error_status"`
		Tasks          []struct {
			Description string `json:"description"`
		} `json:"tasks"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	// A child's permission request still needs the user's attention.
	if v.Parent != "" && v.Type != "control_request" && v.Type != "control_cancel_request" {
		return
	}
	switch v.Type {
	case "system":
		if v.Subtype == "background_tasks_changed" {
			t.background = nil
			for _, task := range v.Tasks {
				desc := strings.TrimSpace(task.Description)
				if desc == "" {
					desc = "Background task"
				}
				t.background = append(t.background, desc)
			}
		}
	case "user":
		// In daemon-held mode, isReplay echoes from Claude are display
		// history only: they never consume the schmux queue. The
		// runtime dispatches one held message per terminal result,
		// and its dispatch marker opens the new turn.
		if v.IsReplay && !t.claudeDaemonHeld {
			text := claudeMessageText(v.Message.Content)
			if t.claudeActive != nil && *t.claudeActive == text {
				t.claudeActive = nil
				return
			}
			if remaining, consumed := consumeClaudeQueueReplay(t.claudeQueue, text); consumed {
				t.claudeQueue = remaining
				if !t.openTurn {
					t.startClaudeTurn(text)
				}
				t.claudeActive = nil
				return
			}
		}
	case "assistant":
		if !t.openTurn {
			text := ""
			if len(t.claudeQueue) > 0 {
				text = t.claudeQueue[0]
				t.claudeQueue = t.claudeQueue[1:]
			}
			t.startClaudeTurn(text)
		}
	case "control_request":
		t.handleClaudeControlRequest(v.RequestID, v.Request)
	case "control_cancel_request":
		t.WroteControl(v.RequestID)
	case "result":
		t.openTurn = false
		t.pending = nil
		t.claudeActive = nil
		t.completed = false
		t.errorMsg = ""
		// Nonempty Claude queue work keeps the state Working even
		// when the just-finished turn was an error: schmux still has
		// messages to dispatch at the next boundary.
		if !t.interrupted {
			if v.IsError || strings.HasPrefix(v.Subtype, "error") {
				t.errorMsg = claudeErrorMessage(line)
				if !t.replaying && t.onTurnError != nil {
					t.onTurnError(turnError{text: t.errorMsg, apiErrorStatus: v.APIErrorStatus})
				}
			} else if v.Subtype == "success" {
				t.completed = true
			}
		}
		t.interrupted = false
	}
}

// Claude may consume several adjacent stream-json inputs as one turn and echo
// them back in a single newline-joined isReplay message. Reconcile only an
// ordered queue prefix: later inputs cannot be consumed before earlier ones.
func consumeClaudeQueueReplay(queue []string, replay string) ([]string, bool) {
	var joined strings.Builder
	for i, queued := range queue {
		if i > 0 {
			joined.WriteByte('\n')
		}
		joined.WriteString(queued)
		if joined.String() == replay {
			return queue[i+1:], true
		}
	}
	return queue, false
}

func claudeMessageText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	for _, b := range blocks {
		if b.Type == "text" {
			text += b.Text
		}
	}
	return text
}

func (t *NudgeTracker) handleClaudeControlRequest(id string, raw json.RawMessage) {
	var req struct {
		Subtype string `json:"subtype"`
		Tool    string `json:"tool_name"`
		Reason  string `json:"reason"`
		Input   struct {
			Command   string          `json:"command"`
			FilePath  string          `json:"file_path"`
			Path      string          `json:"path"`
			Questions []nudgeQuestion `json:"questions"`
		} `json:"input"`
	}
	if json.Unmarshal(raw, &req) != nil || req.Subtype != "can_use_tool" {
		return
	}
	t.openTurn = true
	p := pendingRequest{id: id}
	if len(req.Input.Questions) > 0 {
		p.summary, p.count = questionSummary(req.Input.Questions)
	} else {
		path := req.Input.FilePath
		if path == "" {
			path = req.Input.Path
		}
		p.summary = approvalSummary(req.Tool, req.Input.Command, path, req.Reason)
	}
	t.addPending(p)
}

type nudgeQuestion struct {
	Question string `json:"question"`
}

func questionSummary(questions []nudgeQuestion) (string, int) {
	if len(questions) == 0 || strings.TrimSpace(questions[0].Question) == "" {
		return "Needs input", max(1, len(questions))
	}
	return questions[0].Question, len(questions)
}

func approvalSummary(tool, command, path, reason string) string {
	if command != "" {
		return "Approve " + tool + ": " + command
	}
	if path != "" {
		return "Approve " + tool + ": " + path
	}
	if reason != "" {
		return "Approve: " + reason
	}
	if tool != "" {
		return "Approve " + tool
	}
	return "Approve file changes"
}

func claudeErrorMessage(line []byte) string {
	var v struct {
		Subtype string   `json:"subtype"`
		Errors  []string `json:"errors"`
		Result  string   `json:"result"`
		Message string   `json:"message"`
	}
	if json.Unmarshal(line, &v) != nil {
		return "claude error"
	}
	for _, msg := range v.Errors {
		if msg != "" {
			return msg
		}
	}
	if v.Message != "" {
		return v.Message
	}
	if v.Result != "" {
		return v.Result
	}
	if v.Subtype != "" {
		return "claude " + v.Subtype
	}
	return "claude error"
}

func (t *NudgeTracker) fail(message string) {
	t.openTurn = false
	t.activeTurnID = ""
	t.pending = nil
	t.completed = false
	t.errorMsg = message
}

// observeAntigravity reads one agy output line. A handshake error sticks for
// the session; any prompt response closes the turn and clears every pending
// request (agy leaves a cancelled turn's request unanswered). An error text
// that arrives as prose is not an error here: nothing classifies prose.
func (t *NudgeTracker) observeAntigravity(line []byte) {
	v, ok := parseACPLine(line)
	if !ok {
		return
	}
	if id, isAnswer := v.clientID(); isAnswer {
		failed := func(fallback string) {
			if msg := v.errorMessage(); msg != "" {
				fallback = msg
			}
			t.fail(fallback)
		}
		if id == acpInitID || id == acpSessionID || id == acpModelID {
			if v.isError() {
				failed("antigravity request failed")
				t.acpHandshakeFailed = true
			}
			return
		}
		if v.isError() {
			failed("antigravity request failed")
			return
		}
		var r struct {
			StopReason string `json:"stopReason"`
		}
		_ = json.Unmarshal(v.Result, &r)
		switch r.StopReason {
		case "end_turn", "cancelled":
			t.openTurn, t.interrupted, t.pending = false, false, nil
			t.completed = r.StopReason == "end_turn"
		case "":
			t.fail("antigravity request failed")
		default:
			t.fail(r.StopReason)
		}
		return
	}
	reqID := v.serverRequestID()
	if reqID == "" {
		return
	}
	summary := "Respond to " + v.Method
	if v.Method == "session/request_permission" {
		var p struct {
			ToolCall struct {
				Name  string `json:"name"`
				Title string `json:"title"`
			} `json:"toolCall"`
		}
		_ = json.Unmarshal(v.Params, &p)
		summary = approvalSummary(p.ToolCall.Name, p.ToolCall.Title, "", "")
	}
	t.addPending(pendingRequest{id: reqID, summary: summary})
}

func (t *NudgeTracker) observeCodex(line []byte) {
	v, ok := parseCodexLine(line)
	if !ok {
		return
	}
	if v.Method == "" {
		// Client replies and server requests have separate ID namespaces.
		if v.ID != nil && *v.ID == codexThreadID {
			if id := threadIDOf(v.Result); id != "" {
				t.threadID = id
			}
		}
		if len(v.Error) > 0 && string(v.Error) != "null" {
			var err struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(v.Error, &err) == nil && err.Message != "" {
				t.fail(err.Message)
			} else {
				t.fail("codex request failed")
			}
		} else if codexAccountStatus(v) == accountLoggedOut {
			t.fail("Codex is not logged in")
			// Startup auth failures use the same server-owned recovery path
			// as live turn failures. Historical records never trigger recovery.
			if !t.replaying && t.onTurnError != nil {
				t.onTurnError(turnError{text: t.errorMsg})
			}
		}
		return
	}
	var p struct {
		ThreadID  string `json:"threadId"`
		TurnID    string `json:"turnId"`
		RequestID *int   `json:"requestId"`
		Turn      struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		WillRetry bool            `json:"willRetry"`
		Questions []nudgeQuestion `json:"questions"`
		Kind      string          `json:"kind"`
		Command   string          `json:"command"`
		Path      string          `json:"path"`
		Reason    string          `json:"reason"`
	}
	if json.Unmarshal(v.Params, &p) != nil {
		return
	}
	if t.threadID != "" && p.ThreadID != "" && p.ThreadID != t.threadID {
		return
	}
	if p.TurnID != "" && p.TurnID != t.activeTurnID {
		return
	}
	switch v.Method {
	case "turn/started":
		if t.openTurn && t.activeTurnID != "" && t.activeTurnID != p.Turn.ID {
			return
		}
		if t.threadID == "" {
			t.threadID = p.ThreadID
		}
		t.activeTurnID = p.Turn.ID
		t.openTurn = true
		t.queued = false
		t.interrupted = false
		t.errorMsg = ""
	case "turn/completed":
		if p.Turn.ID != "" && p.Turn.ID != t.activeTurnID {
			return
		}
		if p.Turn.Status != "completed" && p.Turn.Status != "interrupted" && p.Turn.Status != "failed" {
			return
		}
		t.openTurn = false
		t.activeTurnID = ""
		t.pending = nil
		t.interrupted = false
		t.completed = p.Turn.Status == "completed"
		if p.Turn.Status == "failed" {
			msg := "codex turn failed"
			if p.Turn.Error != nil && p.Turn.Error.Message != "" {
				msg = p.Turn.Error.Message
			}
			t.fail(msg)
			if !t.replaying && t.onTurnError != nil {
				t.onTurnError(turnError{text: msg})
			}
		}
	case "error":
		if !p.WillRetry {
			msg := p.Error.Message
			if msg == "" {
				msg = "codex error"
			}
			t.fail(msg)
			if !t.replaying && t.onTurnError != nil {
				t.onTurnError(turnError{text: msg})
			}
		}
	case "serverRequest/resolved":
		if p.RequestID != nil {
			t.WroteControl(strconv.Itoa(*p.RequestID))
		}
	default:
		if v.ID == nil {
			return
		}
		req := pendingRequest{id: strconv.Itoa(*v.ID)}
		switch v.Method {
		case "item/tool/requestUserInput":
			req.summary, req.count = questionSummary(p.Questions)
		case "item/commandExecution/requestApproval":
			tool := p.Kind
			if tool == "" {
				tool = "command"
			}
			req.summary = approvalSummary(tool, p.Command, p.Path, p.Reason)
		case "item/fileChange/requestApproval":
			req.summary = approvalSummary("", "", "", p.Reason)
			if p.Path != "" {
				req.summary = approvalSummary("Edit", "", p.Path, p.Reason)
			}
		default:
			req.summary = "Respond to " + v.Method
		}
		t.addPending(req)
	}
}
