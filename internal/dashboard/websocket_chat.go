package dashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/sergeknystautas/schmux/internal/chat"
	"github.com/sergeknystautas/schmux/internal/schmuxdir"
)

// chatWSReadLimit allows a message with up to five inline PNGs.
const chatWSReadLimit = 32 * 1024 * 1024

// chatClientFrame is a client → server frame on /ws/chat/{id}.
type chatClientFrame struct {
	Type         string              `json:"type"` // send | interrupt | permission | answer | abort
	Text         string              `json:"text,omitempty"`
	Images       []chat.Image        `json:"images,omitempty"`
	RequestID    string              `json:"request_id,omitempty"`
	Allow        bool                `json:"allow,omitempty"`
	UpdatedInput json.RawMessage     `json:"updated_input,omitempty"`
	Message      string              `json:"message,omitempty"`
	Answers      map[string][]string `json:"answers,omitempty"`
	Input        json.RawMessage     `json:"input,omitempty"`
}

// handleChatWebSocket streams the conversation record of a chat session:
// history on connect (only records after ?since=N when the client resumes),
// then every appended record. It never touches tmux.
func (s *Server) handleChatWebSocket(w http.ResponseWriter, r *http.Request) {
	requestStarted := time.Now()
	sessionID := chi.URLParam(r, "id")
	if s.requiresAuth() {
		if s.authEnabled() || !s.isTrustedRequest(r) {
			if _, err := s.authenticateRequest(r); err != nil {
				writeJSONError(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
		}
	}
	sess, err := s.session.GetSession(sessionID)
	if err != nil {
		writeJSONError(w, "session not found", http.StatusNotFound)
		return
	}
	if !sess.IsChat() {
		writeJSONError(w, "not a chat session", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(s.config.GetXtermQueryTimeoutMs())*time.Millisecond)
	running := s.session.IsRunning(ctx, sessionID)
	cancel()
	var rt *chat.Runtime
	if running {
		rt, err = s.session.GetChatRuntime(sessionID)
		if err != nil {
			writeJSONError(w, fmt.Sprintf("chat runtime: %v", err), http.StatusInternalServerError)
			return
		}
	}

	rawConn, err := s.upgradeWebSocket(w, r, wsReadBufferSize, wsWriteBufferSize)
	if err != nil {
		return
	}
	rawConn.SetReadLimit(chatWSReadLimit)
	conn := &wsConn{conn: rawConn}
	defer conn.Close()

	protocol := sess.EffectiveChatProtocol()
	chatLoadProfiling := s.config.GetChatLoadProfilingEnabled()
	loadID := uuid.NewString()
	// since resumes after the client's last durable sequence. A value that
	// does not parse cannot be resumed from, so it resets like a future one.
	var after uint64
	var since *uint64
	invalidSince := false
	if rawSince := r.URL.Query().Get("since"); rawSince != "" {
		if value, parseErr := strconv.ParseUint(rawSince, 10, 64); parseErr != nil {
			invalidSince = true
		} else {
			after = value
			since = &value
		}
	}
	var history []chat.Record
	var live <-chan chat.Record
	var lastSeq uint64
	var reset bool
	readStarted := time.Now()
	if running {
		var sub chat.Subscription
		sub, err = rt.Subscribe(after)
		history, live, lastSeq, reset = sub.History, sub.Live, sub.LastSeq, sub.Reset
		if err != nil {
			_ = conn.WriteJSON(map[string]any{"type": "error", "message": err.Error()})
			return
		}
		defer rt.Unsubscribe(live)
		protocol = rt.Protocol()
	} else {
		conversationPath := chat.PathsFor(schmuxdir.ChatSessionDir(sess.WorkspaceID, sess.ID)).Conversation
		log, openErr := chat.OpenLog(conversationPath)
		if openErr != nil {
			_ = conn.WriteJSON(map[string]any{"type": "error", "message": openErr.Error()})
			return
		}
		history, err = log.ReadAll()
		if err != nil {
			_ = conn.WriteJSON(map[string]any{"type": "error", "message": err.Error()})
			return
		}
		history, lastSeq, reset = chat.RecordsAfter(history, after)
	}
	reset = reset || invalidSince
	if history == nil {
		history = []chat.Record{}
	}
	readFinished := time.Now()
	// Compaction rewrites the slice in place. Detailed diagnostics retain only
	// record headers so the source payload can be profiled after the frame write.
	var sourceHistory []chat.Record
	if chatLoadProfiling {
		sourceHistory = append([]chat.Record(nil), history...)
	}
	var filterTime, previewTime time.Duration
	workspace, hasWorkspace := s.state.GetWorkspace(sess.WorkspaceID)
	prepare := func(records []chat.Record) []chat.Record {
		started := time.Now()
		switch protocol {
		case chat.ProtocolClaude:
			records = compactClaudeHistory(records)
		case chat.ProtocolCodex:
			records = compactCodexHistory(records)
		}
		filterTime += time.Since(started)
		started = time.Now()
		if hasWorkspace && workspace.Path != "" {
			for i := range records {
				records[i] = chatRecordForBrowser(records[i], sessionID)
			}
		}
		previewTime += time.Since(started)
		return records
	}
	var older []chat.Record
	if since == nil && !invalidSince && r.URL.Query().Get("history") == "stream" {
		for i := len(history) - 1; i > 0; i-- {
			if history[i].Type == chat.RecordUserMessage {
				older, history = history[:i:i], history[i:]
				break
			}
		}
	}
	history = prepare(history)

	historyFrame := map[string]any{"type": "history", "protocol": protocol, "records": history, "load_id": loadID, "last_seq": lastSeq, "reset": reset}
	if since != nil {
		historyFrame["since"] = *since
	}
	clientDone := make(chan struct{})
	historyReady := make(chan struct{}, 1)
	go func() {
		defer close(clientDone)
		for {
			_, data, err := rawConn.ReadMessage()
			if err != nil {
				return
			}
			var f chatClientFrame
			if err := json.Unmarshal(data, &f); err != nil {
				_ = conn.WriteJSON(map[string]any{"type": "error", "message": "invalid frame"})
				continue
			}
			if f.Type == "history_ready" {
				select {
				case historyReady <- struct{}{}:
				default:
				}
				continue
			}
			if !running {
				continue
			}
			var actErr error
			switch f.Type {
			case "send":
				_, actErr = rt.Send(f.Text, f.Images)
			case "interrupt":
				actErr = rt.Interrupt()
			case "permission":
				actErr = rt.AnswerPermission(f.RequestID, f.Allow, f.UpdatedInput, f.Message)
			case "answer":
				actErr = rt.AnswerQuestion(f.RequestID, f.Answers, f.Input)
			case "abort":
				actErr = rt.Abort(f.RequestID)
			default:
				actErr = fmt.Errorf("unknown frame type %q", f.Type)
			}
			if actErr != nil {
				_ = conn.WriteJSON(map[string]any{"type": "error", "message": actErr.Error()})
			}
		}
	}()

	writeLive := func(rec chat.Record) error {
		if protocol == chat.ProtocolCodex && (isCodexUserMessageEcho(rec) || isCodexUnusedDiffUpdate(rec)) {
			return nil
		}
		if workspace, ok := s.state.GetWorkspace(sess.WorkspaceID); ok && workspace.Path != "" {
			rec = chatRecordForBrowser(rec, sessionID)
		}
		return conn.WriteJSON(map[string]any{"type": "record", "record": rec})
	}

	bytesSent, marshalTime, writeTime, err := writeChatHistory(conn, historyFrame, len(older) > 0,
		func() []chat.Record {
			older = prepare(older)
			return older
		}, historyReady, clientDone, live, writeLive)
	if err != nil {
		return
	}
	writeFinished := time.Now()
	durableRecords := 0
	for _, records := range [][]chat.Record{older, history} {
		for _, rec := range records {
			if rec.Seq > 0 {
				durableRecords++
			}
		}
	}
	fields := []any{
		"session", sessionID,
		"load_id", loadID,
		"records", len(older) + len(history),
		"since", since,
		"last_seq", lastSeq,
		"reset", reset,
		"durable_records", durableRecords,
		"bytes", bytesSent,
		"setup_ms", readStarted.Sub(requestStarted).Milliseconds(),
		"read_ms", readFinished.Sub(readStarted).Milliseconds(),
		"filter_ms", filterTime.Milliseconds(),
		"preview_ms", previewTime.Milliseconds(),
		"marshal_ms", marshalTime.Milliseconds(),
		"write_ms", writeTime.Milliseconds(),
		"total_ms", writeFinished.Sub(requestStarted).Milliseconds(),
	}
	if chatLoadProfiling {
		breakdownStarted := time.Now()
		sourceBreakdown := chatHistoryBreakdown(sourceHistory)
		sentBreakdown := chatHistoryBreakdown(append(older, history...))
		fields = append(fields,
			"source_records", len(sourceHistory),
			"source_breakdown", sourceBreakdown,
			"sent_breakdown", sentBreakdown,
			"breakdown_ms", time.Since(breakdownStarted).Milliseconds())
	}
	s.recordChatPerformance("history", fields)
	if !running {
		return
	}

	for {
		select {
		case rec, ok := <-live:
			if !ok {
				return // runtime stopped or dropped us; client reconnects
			}
			if err := writeLive(rec); err != nil {
				return
			}
		case <-clientDone:
			return
		}
	}
}

const chatHistoryChunkBytes = 256 * 1024

func writeChatHistory(conn *wsConn, frame map[string]any, stream bool, prepareOlder func() []chat.Record, ready, clientDone <-chan struct{}, live <-chan chat.Record, writeLive func(chat.Record) error) (int, time.Duration, time.Duration, error) {
	var bytesSent int
	var marshalTime, writeTime time.Duration
	write := func(value map[string]any) error {
		started := time.Now()
		data, err := json.Marshal(value)
		marshalTime += time.Since(started)
		if err != nil {
			return err
		}
		started = time.Now()
		err = conn.WriteMessageTimeout(websocket.TextMessage, data, 10*time.Second)
		writeTime += time.Since(started)
		bytesSent += len(data)
		return err
	}
	if stream {
		frame["backfill"] = true
		if err := write(frame); err != nil {
			return bytesSent, marshalTime, writeTime, err
		}
		var older []chat.Record
		for start := 0; ; {
			timeout := time.NewTimer(30 * time.Second)
			var waitErr error
		wait:
			for {
				select {
				case <-ready:
					break wait
				case <-clientDone:
					waitErr = fmt.Errorf("chat history client disconnected")
				case <-timeout.C:
					waitErr = fmt.Errorf("chat history client stopped acknowledging chunks")
				case rec, ok := <-live:
					if !ok {
						waitErr = fmt.Errorf("chat history runtime disconnected")
					} else {
						waitErr = writeLive(rec)
					}
				}
				if waitErr != nil {
					break
				}
			}
			timeout.Stop()
			if waitErr != nil {
				return bytesSent, marshalTime, writeTime, waitErr
			}
			if start == 0 {
				older = prepareOlder()
			}
			end, size := start, 0
			for end < len(older) && size < chatHistoryChunkBytes {
				size += chatHistoryRecordBytes(older[end])
				end++
			}
			err := write(map[string]any{"type": "history_chunk", "records": older[start:end], "done": end == len(older)})
			if err != nil {
				return bytesSent, marshalTime, writeTime, err
			}
			if end == len(older) {
				return bytesSent, marshalTime, writeTime, nil
			}
			start = end
		}
	}
	err := write(frame)
	return bytesSent, marshalTime, writeTime, err
}

func chatHistoryRecordBytes(rec chat.Record) int {
	size := 100 + len(rec.Line) + len(rec.Text)
	for _, image := range rec.Images {
		size += len(image.Data)
	}
	return size
}

func chatRecordForBrowser(rec chat.Record, sessionID string) chat.Record {
	if rec.Type != chat.RecordUserMessage || len(rec.Images) == 0 {
		return rec
	}
	rec.Images = append([]chat.Image(nil), rec.Images...)
	for i := range rec.Images {
		width, height, err := chat.PreviewDimensions(rec.Images[i])
		if err != nil {
			continue // preserve inline data when an image cannot be decoded
		}
		rec.Images[i].Data = ""
		rec.Images[i].Path = ""
		rec.Images[i].PreviewURL = fmt.Sprintf("/api/chat/%s/images/%s/%d", url.PathEscape(sessionID), url.PathEscape(rec.ID), i)
		rec.Images[i].PreviewWidth = width
		rec.Images[i].PreviewHeight = height
	}
	return rec
}

func isCodexUserMessageEcho(rec chat.Record) bool {
	if rec.Type != chat.RecordHarness || !bytes.Contains(rec.Line, []byte(`"userMessage"`)) {
		return false
	}
	var line struct {
		Method string `json:"method"`
		Params struct {
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
		} `json:"params"`
	}
	if err := json.Unmarshal(rec.Line, &line); err != nil {
		return false
	}
	return (line.Method == "item/started" || line.Method == "item/completed") &&
		line.Params.Item.Type == "userMessage"
}

// Consecutive thinking estimates all set the same browser activity phase.
// Keep the last estimate in each run and preserve its durable sequence.
func compactClaudeHistory(history []chat.Record) []chat.Record {
	compacted := history[:0]
	previousThinking := false
	for _, rec := range history {
		thinking := isClaudeThinkingEstimate(rec)
		if thinking && previousThinking {
			compacted[len(compacted)-1] = rec
		} else {
			compacted = append(compacted, trimClaudeToolResult(rec))
		}
		previousThinking = thinking
	}
	clear(history[len(compacted):])
	return compacted
}

// The browser renders tool output from message.content and reads the
// structured envelope only for task and agent activity.
func trimClaudeToolResult(rec chat.Record) chat.Record {
	if rec.Type != chat.RecordHarness || !bytes.Contains(rec.Line, []byte(`"tool_use_result"`)) {
		return rec
	}
	var line map[string]json.RawMessage
	if json.Unmarshal(rec.Line, &line) != nil || string(line["type"]) != `"user"` || line["tool_use_result"] == nil {
		return rec
	}
	envelope := bytes.TrimSpace(line["tool_use_result"])
	if len(envelope) > 0 && envelope[0] == '{' {
		var result map[string]json.RawMessage
		if json.Unmarshal(envelope, &result) != nil ||
			result["task"] != nil || result["taskId"] != nil || result["agentId"] != nil {
			return rec
		}
	}
	delete(line, "tool_use_result")
	if trimmed, err := json.Marshal(line); err == nil {
		rec.Line = trimmed
	}
	return rec
}

func isClaudeThinkingEstimate(rec chat.Record) bool {
	if rec.Type != chat.RecordHarness || !bytes.Contains(rec.Line, []byte(`"thinking_tokens"`)) {
		return false
	}
	var line struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
	}
	return json.Unmarshal(rec.Line, &line) == nil && line.Type == "system" && line.Subtype == "thinking_tokens"
}

// compactCodexHistory removes Codex events that the dashboard does not use.
// A completed fileChange contains the same patch as its start; keep the full
// completed item and the start's identity/path fields for the reducer.
func compactCodexHistory(history []chat.Record) []chat.Record {
	history = slices.DeleteFunc(history, func(rec chat.Record) bool {
		return isCodexUserMessageEcho(rec) || isCodexUnusedDiffUpdate(rec)
	})
	completed := make(map[string]bool)
	for _, rec := range history {
		if id := codexFileChangeID(rec, "item/completed"); id != "" {
			completed[id] = true
		}
	}
	for i, rec := range history {
		if id := codexFileChangeID(rec, "item/started"); id != "" && completed[id] {
			history[i] = stripCodexStartedFileChangeDiff(rec)
		}
	}
	return history
}

type chatHistoryPart struct {
	Category        string `json:"category"`
	Records         int    `json:"records"`
	PayloadBytes    int    `json:"payload_bytes"`
	MaxPayloadBytes int    `json:"max_payload_bytes"`
}

type chatHistoryOutlier struct {
	Index        int    `json:"index"`
	Category     string `json:"category"`
	PayloadBytes int    `json:"payload_bytes"`
}

type chatHistoryProfile struct {
	Categories       []chatHistoryPart    `json:"categories"`
	Largest          []chatHistoryOutlier `json:"largest"`
	Images           int                  `json:"images"`
	InlineImageBytes int                  `json:"inline_image_bytes"`
}

// chatHistoryBreakdown accounts for the large fields without serializing every
// record again. The exact serialized frame size is recorded separately.
func chatHistoryBreakdown(history []chat.Record) chatHistoryProfile {
	parts := make(map[string]*chatHistoryPart)
	profile := chatHistoryProfile{}
	for index, rec := range history {
		category := string(rec.Type)
		if rec.Type == chat.RecordHarness || rec.Type == chat.RecordControl {
			method := chatLineStringField(rec.Line, "method")
			if method == "" {
				method = chatLineStringField(rec.Line, "type")
			}
			if method != "" {
				category += "/" + method
			}
			if itemType := chatLineStringField(rec.Line, "type"); itemType != "" && itemType != method {
				category += "/" + itemType
			}
		}
		part := parts[category]
		if part == nil {
			part = &chatHistoryPart{Category: category}
			parts[category] = part
		}
		part.Records++
		payloadBytes := len(rec.Line) + len(rec.Text)
		for _, img := range rec.Images {
			profile.Images++
			profile.InlineImageBytes += len(img.Data)
			payloadBytes += len(img.Data)
		}
		part.PayloadBytes += payloadBytes
		part.MaxPayloadBytes = max(part.MaxPayloadBytes, payloadBytes)
		profile.Largest = append(profile.Largest, chatHistoryOutlier{Index: index, Category: category, PayloadBytes: payloadBytes})
	}
	profile.Categories = make([]chatHistoryPart, 0, len(parts))
	for _, part := range parts {
		profile.Categories = append(profile.Categories, *part)
	}
	sort.Slice(profile.Categories, func(i, j int) bool {
		if profile.Categories[i].PayloadBytes == profile.Categories[j].PayloadBytes {
			return profile.Categories[i].Category < profile.Categories[j].Category
		}
		return profile.Categories[i].PayloadBytes > profile.Categories[j].PayloadBytes
	})
	sort.Slice(profile.Largest, func(i, j int) bool {
		if profile.Largest[i].PayloadBytes == profile.Largest[j].PayloadBytes {
			return profile.Largest[i].Index < profile.Largest[j].Index
		}
		return profile.Largest[i].PayloadBytes > profile.Largest[j].PayloadBytes
	})
	if len(profile.Largest) > 8 {
		profile.Largest = profile.Largest[:8]
	}
	return profile
}

// The method and item type are short JSON strings. Read only those labels;
// decoding a multi-megabyte patch just to label its telemetry would add load
// time. Escaped keys inside a JSON string do not match the unescaped marker.
func chatLineStringField(line []byte, name string) string {
	marker := []byte(`"` + name + `"`)
	pos := bytes.Index(line, marker)
	if pos < 0 {
		return ""
	}
	rest := bytes.TrimLeft(line[pos+len(marker):], " \t\r\n")
	if len(rest) == 0 || rest[0] != ':' {
		return ""
	}
	rest = bytes.TrimLeft(rest[1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	rest = rest[1:]
	end := bytes.IndexByte(rest, '"')
	if end < 0 || end > 80 {
		return ""
	}
	return string(rest[:end])
}

func isCodexUnusedDiffUpdate(rec chat.Record) bool {
	if rec.Type != chat.RecordHarness || !bytes.Contains(rec.Line, []byte(`"turn/diff/updated"`)) {
		return false
	}
	var line struct {
		Method string `json:"method"`
	}
	return json.Unmarshal(rec.Line, &line) == nil && line.Method == "turn/diff/updated"
}

func codexFileChangeID(rec chat.Record, method string) string {
	if rec.Type != chat.RecordHarness || !bytes.Contains(rec.Line, []byte(`"fileChange"`)) ||
		!bytes.Contains(rec.Line, []byte(`"`+method+`"`)) {
		return ""
	}
	var line struct {
		Method string `json:"method"`
		Params struct {
			Item struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"item"`
		} `json:"params"`
	}
	if json.Unmarshal(rec.Line, &line) != nil || line.Method != method || line.Params.Item.Type != "fileChange" {
		return ""
	}
	return line.Params.Item.ID
}

func stripCodexStartedFileChangeDiff(rec chat.Record) chat.Record {
	var line map[string]json.RawMessage
	if json.Unmarshal(rec.Line, &line) != nil {
		return rec
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(line["params"], &params) != nil {
		return rec
	}
	var item map[string]json.RawMessage
	if json.Unmarshal(params["item"], &item) != nil {
		return rec
	}
	var changes []map[string]json.RawMessage
	if json.Unmarshal(item["changes"], &changes) != nil {
		return rec
	}
	for _, change := range changes {
		delete(change, "diff")
	}
	var err error
	item["changes"], err = json.Marshal(changes)
	if err != nil {
		return rec
	}
	params["item"], err = json.Marshal(item)
	if err != nil {
		return rec
	}
	line["params"], err = json.Marshal(params)
	if err != nil {
		return rec
	}
	encoded, err := json.Marshal(line)
	if err != nil {
		return rec
	}
	rec.Line = encoded
	return rec
}
