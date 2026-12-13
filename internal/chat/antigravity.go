package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/sergeknystautas/schmux/internal/version"
)

// Handshake request ids. Prompt ids continue from acpFirstPromptID.
const (
	acpInitID        = 1  // initialize
	acpSessionID     = 2  // session/new or session/resume
	acpModelID       = 3  // session/set_model
	acpFirstPromptID = 10 // first session/prompt id; the probe captures replay unmodified
)

// acpLine is one JSON-RPC message in either direction.
type acpLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func parseACPLine(line []byte) (acpLine, bool) {
	var v acpLine
	if err := json.Unmarshal(line, &v); err != nil {
		return acpLine{}, false
	}
	return v, true
}

// acpIDText is a JSON-RPC id as the page names it: the id's text with string
// quotes removed ("1" and 1 both give 1). "" for an absent or null id.
func acpIDText(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return ""
	}
	if strings.HasPrefix(text, `"`) {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return ""
		}
		return s
	}
	return text
}

// acpNumericID reads an id that is a JSON integer (the ids schmux allocates).
func acpNumericID(raw json.RawMessage) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	return n, err == nil
}

// clientID is the id of an answer to a request schmux sent (no method, numeric id).
func (l acpLine) clientID() (int, bool) {
	if l.Method != "" {
		return 0, false
	}
	return acpNumericID(l.ID)
}

// serverRequestID is acpIDText(l.ID) for a request agy sent (method and id
// both present), "" otherwise.
func (l acpLine) serverRequestID() string {
	if l.Method == "" {
		return ""
	}
	return acpIDText(l.ID)
}

func (l acpLine) isError() bool {
	return len(l.Error) > 0 && string(l.Error) != "null"
}

// errorMessage is error.message, or "" when the line carries no error.
func (l acpLine) errorMessage() string {
	if !l.isError() {
		return ""
	}
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(l.Error, &e) != nil {
		return ""
	}
	return e.Message
}

// acpRequest is an unanswered server request: the id as it arrived (so the
// answer echoes its JSON type) and, for a permission request, the optionIds
// that mean allow and deny.
type acpRequest struct {
	rawID       json.RawMessage
	allow, deny string
}

// antigravityProtocol is the Agent Client Protocol dialect of `agy acp`
// (JSON-RPC 2.0, one message per line). agy handles requests concurrently, so
// every handshake step after the first is a follow-up returned from Observe
// when the previous answer arrives. None of this state decides what the page
// renders; it is rebuilt from the bridge files on every start.
type antigravityProtocol struct {
	// Launch fields, carried on the initialize line (params._meta.schmux) so a
	// fresh instance can read them back in Rebuild.
	cwd, model, resumeID string

	written    map[int]bool // handshake ids written to the input file
	answered   map[int]bool // handshake ids answered with a result
	failed     bool         // a handshake id was answered with an error
	sessionID  string
	awaiting   map[int]struct{} // session/prompt ids with no prompt response yet
	prepared   int              // id of the last encoded prompt, until CommitUserMessage
	nextID     int
	requests   map[string]acpRequest // unanswered server requests by page request id
	rebuilding bool                  // Observe updates state only: no follow-ups, nothing marked written
}

func newAntigravityProtocol() *antigravityProtocol {
	return &antigravityProtocol{
		written:  map[int]bool{},
		answered: map[int]bool{},
		awaiting: map[int]struct{}{},
		requests: map[string]acpRequest{},
		nextID:   acpFirstPromptID,
	}
}

func (*antigravityProtocol) Name() string { return ProtocolAntigravity }

// Addressable: the handshake is answered and no prompt awaits its response.
// This is the one-message-per-turn gate.
func (p *antigravityProtocol) Addressable() bool {
	return p.answered[acpSessionID] && (p.model == "" || p.answered[acpModelID]) &&
		!p.failed && len(p.awaiting) == 0
}

// acpRequestLine is an outbound request or notification (id 0 means none).
func acpRequestLine(id int, method string, params any) []byte {
	m := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if id != 0 {
		m["id"] = id
	}
	return mustJSON(m)
}

// Launch writes only initialize; the session and model steps follow from
// Observe. Fenced sessions append the descriptor's auto-approve args.
func (p *antigravityProtocol) Launch(o LaunchOpts) ([]string, [][]byte) {
	p.cwd, p.model, p.resumeID = o.Cwd, o.ModelValue, o.ResumeID
	p.written[acpInitID] = true
	var argv []string
	if o.Fenced && o.Adapter != nil {
		argv = o.Adapter.AutoApproveArgs()
	}
	return argv, [][]byte{acpRequestLine(acpInitID, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
			"terminal": false,
		},
		"clientInfo": map[string]any{"name": "schmux", "version": version.Version},
		"_meta": map[string]any{"schmux": map[string]any{
			"cwd": o.Cwd, "model": o.ModelValue, "resumeId": o.ResumeID,
		}},
	})}
}

// LiveOnly: ACP has no later line that repeats a message, so every line is recorded.
func (*antigravityProtocol) LiveOnly([]byte) bool { return false }

// ResumeID is the sessionId carried by the session/new or session/resume result.
func (*antigravityProtocol) ResumeID(line []byte) string {
	v, ok := parseACPLine(line)
	if !ok {
		return ""
	}
	if id, ok := v.clientID(); ok && id == acpSessionID {
		return acpSessionIDOf(v.Result)
	}
	return ""
}

func acpSessionIDOf(raw json.RawMessage) string {
	var r struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	return r.SessionID
}

// Observe updates addressing state from one output line and returns the next
// handshake step when the previous one has just been answered. While
// rebuilding it updates state only.
func (p *antigravityProtocol) Observe(line []byte) [][]byte {
	v, ok := parseACPLine(line)
	if !ok {
		return nil
	}
	if id, isAnswer := v.clientID(); isAnswer {
		switch id {
		case acpInitID, acpSessionID, acpModelID:
			if v.isError() {
				p.failed = true
				return nil
			}
			return p.handshakeAnswered(id, v)
		default:
			// A prompt response closes the turn; agy leaves requests it never
			// got an answer to (cancel) unanswered, so none outlive it.
			delete(p.awaiting, id)
			clear(p.requests)
		}
		return nil
	}
	if reqID := v.serverRequestID(); reqID != "" {
		req := acpRequest{rawID: append(json.RawMessage(nil), v.ID...)}
		if v.Method == "session/request_permission" {
			req.allow, req.deny = acpOptionIDs(v.Params)
		}
		p.requests[reqID] = req
	}
	return nil
}

func (p *antigravityProtocol) handshakeAnswered(id int, v acpLine) [][]byte {
	var next []byte
	switch id {
	case acpInitID:
		if !p.written[acpSessionID] {
			p.written[acpSessionID] = !p.rebuilding
			next = p.sessionRequest()
		}
	case acpSessionID:
		if s := acpSessionIDOf(v.Result); s != "" {
			p.sessionID = s
		}
		p.answered[acpSessionID] = true
		if p.model != "" && !p.written[acpModelID] {
			p.written[acpModelID] = !p.rebuilding
			next = acpRequestLine(acpModelID, "session/set_model", map[string]any{
				"sessionId": p.sessionID, "modelId": p.model,
			})
		}
	case acpModelID:
		p.answered[acpModelID] = true
	}
	if next == nil || p.rebuilding {
		return nil
	}
	return [][]byte{next}
}

// sessionRequest is the id-2 line: session/resume of the given id, else session/new.
func (p *antigravityProtocol) sessionRequest() []byte {
	if p.resumeID != "" {
		return acpRequestLine(acpSessionID, "session/resume", map[string]any{
			"sessionId": p.resumeID, "cwd": p.cwd, "mcpServers": []any{},
		})
	}
	return acpRequestLine(acpSessionID, "session/new", map[string]any{
		"cwd": p.cwd, "mcpServers": []any{},
	})
}

// acpOptionIDs picks the optionIds of a permission request's allow and deny
// options: the kind allow_once / reject_once, else the first whose kind has
// the prefix allow / reject.
func acpOptionIDs(params json.RawMessage) (allow, deny string) {
	var p struct {
		Options []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(params, &p) != nil {
		return "", ""
	}
	pick := func(once, prefix string) string {
		first := ""
		for _, o := range p.Options {
			if o.Kind == once {
				return o.OptionID
			}
			if first == "" && strings.HasPrefix(o.Kind, prefix) {
				first = o.OptionID
			}
		}
		return first
	}
	return pick("allow_once", "allow"), pick("reject_once", "reject")
}

// Rebuild restores the launch fields, written handshake ids, prompts awaiting
// a response, and the next client id from the input file, then replays the
// output file through Observe in rebuilding mode. Runtime.Start calls it on the
// whole output file and then observes the unrecorded tail live, so a follow-up
// consumed here could never be written. It returns the current lifetime's
// user messages whose prompt never reached the input file.
func (p *antigravityProtocol) Rebuild(paths Paths, records []Record) ([]Record, error) {
	start := 0
	for i, r := range records {
		if r.Type == RecordSession {
			start = i + 1
		}
	}
	current := map[string]bool{}
	for _, r := range records[start:] {
		if r.Type == RecordUserMessage {
			current[r.ID] = true
		}
	}

	p.awaiting = map[int]struct{}{}
	sent := map[string]bool{}
	maxID := 0
	if err := eachLine(paths.Input, func(line []byte) {
		v, ok := parseACPLine(line)
		if !ok || v.Method == "" {
			return
		}
		id, ok := acpNumericID(v.ID)
		if !ok {
			return
		}
		p.written[id] = true
		maxID = max(maxID, id)
		var params struct {
			Meta struct {
				Schmux struct {
					CWD           string `json:"cwd"`
					Model         string `json:"model"`
					ResumeID      string `json:"resumeId"`
					UserMessageID string `json:"userMessageId"`
				} `json:"schmux"`
			} `json:"_meta"`
		}
		if json.Unmarshal(v.Params, &params) != nil {
			return
		}
		meta := params.Meta.Schmux
		switch v.Method {
		case "initialize":
			p.cwd, p.model, p.resumeID = meta.CWD, meta.Model, meta.ResumeID
		case "session/prompt":
			if meta.UserMessageID != "" {
				sent[meta.UserMessageID] = true
				if current[meta.UserMessageID] {
					p.awaiting[id] = struct{}{}
				}
			}
		}
	}); err != nil {
		return nil, err
	}
	p.nextID = max(maxID+1, acpFirstPromptID)

	p.rebuilding = true
	defer func() { p.rebuilding = false }()
	if err := eachLine(paths.Output, func(line []byte) { p.Observe(line) }); err != nil {
		return nil, err
	}
	var unsent []Record
	for _, r := range records[start:] {
		if r.Type == RecordUserMessage && !sent[r.ID] {
			unsent = append(unsent, r)
		}
	}
	return unsent, nil
}

// CommitUserMessage closes the dispatch gate only after the encoded line has
// been appended: a failed write leaves the protocol addressable for a retry.
func (p *antigravityProtocol) CommitUserMessage(string) {
	if p.prepared == 0 {
		return
	}
	p.awaiting[p.prepared] = struct{}{}
	p.prepared = 0
}

// UserMessage encodes session/prompt. userMessageId is the record id, which is
// how Rebuild tells a sent message from a held one.
func (p *antigravityProtocol) UserMessage(id, text string, images []Image) ([]byte, error) {
	if !p.Addressable() {
		return nil, ErrNotAddressable
	}
	requestID := p.nextID
	p.nextID++
	p.prepared = requestID
	prompt := []map[string]any{{"type": "text", "text": AppendImagePaths(text, images)}}
	for _, img := range images {
		prompt = append(prompt, map[string]any{"type": "image", "mimeType": img.MediaType, "data": img.Data})
	}
	return acpRequestLine(requestID, "session/prompt", map[string]any{
		"sessionId": p.sessionID,
		"prompt":    prompt,
		"_meta":     map[string]any{"schmux": map[string]any{"userMessageId": id}},
	}), nil
}

// Command sends /compact as an ordinary prompt; whether agy compacts is not established.
func (p *antigravityProtocol) Command(id, name string) ([]byte, error) {
	if name != "/compact" {
		return nil, fmt.Errorf("chat: unsupported Antigravity command %q", name)
	}
	return p.UserMessage(id, name, nil)
}

// Interrupt is a session/cancel notification; with no prompt awaiting there is
// nothing to stop.
func (p *antigravityProtocol) Interrupt() ([]byte, error) {
	if len(p.awaiting) == 0 {
		return nil, errors.New("chat: no turn to interrupt")
	}
	return acpRequestLine(0, "session/cancel", map[string]any{"sessionId": p.sessionID}), nil
}

// acpReply is a response line; the id is echoed in the JSON type it arrived in.
type acpReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   any             `json:"error,omitempty"`
}

func (p *antigravityProtocol) request(requestID string) (acpRequest, error) {
	req, ok := p.requests[requestID]
	if !ok {
		return acpRequest{}, fmt.Errorf("chat: no pending antigravity request %q", requestID)
	}
	return req, nil
}

// Permission answers session/request_permission with the allow or deny option.
// updatedInput and message are Claude concepts and are ignored.
func (p *antigravityProtocol) Permission(requestID string, allow bool, _ json.RawMessage, _ string) ([]byte, error) {
	req, err := p.request(requestID)
	if err != nil {
		return nil, err
	}
	optionID := req.deny
	if allow {
		optionID = req.allow
	}
	if optionID == "" {
		return nil, fmt.Errorf("chat: antigravity request %q has no matching permission option", requestID)
	}
	return mustJSON(acpReply{JSONRPC: "2.0", ID: req.rawID, Result: map[string]any{
		"outcome": map[string]any{"outcome": "selected", "optionId": optionID},
	}}), nil
}

// Answer: there are no question cards.
func (*antigravityProtocol) Answer(string, map[string][]string, json.RawMessage) ([]byte, error) {
	return nil, errors.New("chat: antigravity has no question requests")
}

// Abort answers any server request with a JSON-RPC error.
func (p *antigravityProtocol) Abort(requestID string) ([]byte, error) {
	req, err := p.request(requestID)
	if err != nil {
		return nil, err
	}
	return mustJSON(acpReply{JSONRPC: "2.0", ID: req.rawID, Error: map[string]any{
		"code": -32601, "message": "schmux: unsupported server request",
	}}), nil
}
