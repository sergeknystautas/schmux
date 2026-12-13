package chat

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sergeknystautas/schmux/internal/detect"
)

func acpFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "antigravity", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// acpFixtureLines returns the lines of a fixture, 0-indexed (fixture line N is element N-1).
func acpFixtureLines(t *testing.T, name string) [][]byte {
	t.Helper()
	return bytes.Split(bytes.TrimSpace(acpFixture(t, name)), []byte("\n"))
}

func acpPaths(t *testing.T, input, output []byte) Paths {
	t.Helper()
	dir := t.TempDir()
	p := PathsFor(dir)
	if err := os.WriteFile(p.Input, input, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.Output, output, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func joinLines(lines ...[]byte) []byte {
	return append(bytes.Join(lines, []byte("\n")), '\n')
}

// acpReady returns a protocol that finished its handshake as session s-1, with
// no model.
func acpReady(t *testing.T) *antigravityProtocol {
	t.Helper()
	p := newAntigravityProtocol()
	p.Launch(LaunchOpts{Cwd: "/w"})
	p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`))
	p.Observe([]byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-1"}}`))
	if !p.Addressable() {
		t.Fatal("handshake did not leave the protocol addressable")
	}
	return p
}

func TestAntigravity_LaunchWritesOnlyInitialize(t *testing.T) {
	p := newAntigravityProtocol()
	argv, lines := p.Launch(LaunchOpts{Cwd: "/w", ModelValue: "gemini-4-hydrogen-low"})
	if argv != nil {
		t.Fatalf("argv = %v, want nil", argv)
	}
	if len(lines) != 1 {
		t.Fatalf("lines = %d, want 1", len(lines))
	}
	got := decode(t, lines[0])
	if got["id"].(float64) != 1 || got["method"] != "initialize" || got["jsonrpc"] != "2.0" {
		t.Fatalf("line = %s", lines[0])
	}
	params := got["params"].(map[string]any)
	if params["protocolVersion"].(float64) != 1 {
		t.Fatalf("protocolVersion: %s", lines[0])
	}
	wantCaps := map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}
	if !reflect.DeepEqual(params["clientCapabilities"], wantCaps) {
		t.Fatalf("clientCapabilities = %v", params["clientCapabilities"])
	}
	if params["clientInfo"].(map[string]any)["name"] != "schmux" {
		t.Fatalf("clientInfo = %v", params["clientInfo"])
	}
	wantMeta := map[string]any{"cwd": "/w", "model": "gemini-4-hydrogen-low", "resumeId": ""}
	if !reflect.DeepEqual(params["_meta"].(map[string]any)["schmux"], wantMeta) {
		t.Fatalf("_meta.schmux = %v", params["_meta"])
	}
}

func TestAntigravity_FencedLaunchAppendsAutoApprove(t *testing.T) {
	p := newAntigravityProtocol()
	argv, _ := p.Launch(LaunchOpts{Adapter: detect.GetAdapter("antigravity"), Fenced: true, ModelValue: "gemini-4-hydrogen-low", Cwd: "/w"})
	if !reflect.DeepEqual(argv, []string{"--dangerously-skip-permissions"}) {
		t.Fatalf("fenced argv = %v", argv)
	}
	argv, _ = p.Launch(LaunchOpts{Adapter: detect.GetAdapter("antigravity"), ModelValue: "gemini-4-hydrogen-low", Cwd: "/w"})
	if len(argv) != 0 {
		t.Fatalf("unfenced argv = %v, want none (agy acp has no --model flag)", argv)
	}
}

func TestAntigravity_HandshakeSequence(t *testing.T) {
	p := newAntigravityProtocol()
	p.Launch(LaunchOpts{Cwd: "/w", ModelValue: "gemini-4-hydrogen-low"})

	out := p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`))
	if len(out) != 1 {
		t.Fatalf("after id-1 result: %d lines", len(out))
	}
	got := decode(t, out[0])
	wantParams := map[string]any{"cwd": "/w", "mcpServers": []any{}}
	if got["id"].(float64) != 2 || got["method"] != "session/new" || !reflect.DeepEqual(got["params"], wantParams) {
		t.Fatalf("id-2 line = %s", out[0])
	}
	if again := p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`)); len(again) != 0 {
		t.Fatalf("a second id-1 result must write nothing: %s", again)
	}

	out = p.Observe([]byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-1"}}`))
	if len(out) != 1 {
		t.Fatalf("after id-2 result: %d lines", len(out))
	}
	got = decode(t, out[0])
	wantParams = map[string]any{"sessionId": "s-1", "modelId": "gemini-4-hydrogen-low"}
	if got["id"].(float64) != 3 || got["method"] != "session/set_model" || !reflect.DeepEqual(got["params"], wantParams) {
		t.Fatalf("id-3 line = %s", out[0])
	}
	if p.Addressable() {
		t.Fatal("addressable before the model answer")
	}
	p.Observe([]byte(`{"jsonrpc":"2.0","id":3,"result":{}}`))
	if !p.Addressable() {
		t.Fatal("not addressable after the model answer")
	}
}

func TestAntigravity_NoModelIsAddressableAfterSession(t *testing.T) {
	p := newAntigravityProtocol()
	p.Launch(LaunchOpts{Cwd: "/w"})
	p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	if out := p.Observe([]byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-1"}}`)); len(out) != 0 {
		t.Fatalf("no model must mean no id-3 line: %s", out)
	}
	if !p.Addressable() {
		t.Fatal("not addressable after the session answer")
	}
}

func TestAntigravity_ResumeIDSendsSessionResume(t *testing.T) {
	p := newAntigravityProtocol()
	p.Launch(LaunchOpts{Cwd: "/w", ResumeID: "s-9"})
	got := decode(t, p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))[0])
	wantParams := map[string]any{"sessionId": "s-9", "cwd": "/w", "mcpServers": []any{}}
	if got["id"].(float64) != 2 || got["method"] != "session/resume" || !reflect.DeepEqual(got["params"], wantParams) {
		t.Fatalf("id-2 line = %v", got)
	}

	p = newAntigravityProtocol()
	p.Launch(LaunchOpts{Cwd: "/w", Resume: true})
	if got := decode(t, p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))[0]); got["method"] != "session/new" {
		t.Fatalf("resume without an id must start a new session: %v", got)
	}
}

func TestAntigravity_ResumeID(t *testing.T) {
	p := newAntigravityProtocol()
	for i, line := range acpFixtureLines(t, "main.out.jsonl") {
		want := ""
		if i == 1 {
			want = "7d96f9a7-3834-4509-a421-af88ca68cf73"
		}
		if got := p.ResumeID(line); got != want {
			t.Errorf("line %d: ResumeID = %q, want %q", i+1, got, want)
		}
	}
}

func TestAntigravity_HandshakeErrorNeverAddressable(t *testing.T) {
	p := acpReady(t)
	p.Observe([]byte(`{"id":3,"error":{"code":-32602,"message":"Unknown model ID: x"}}`))
	if p.Addressable() {
		t.Fatal("addressable after a handshake error")
	}
	if _, err := p.UserMessage("m1", "hi", nil); !errors.Is(err, ErrNotAddressable) {
		t.Fatalf("UserMessage err = %v, want ErrNotAddressable", err)
	}
}

func TestAntigravity_LiveOnlyIsAlwaysFalse(t *testing.T) {
	p := newAntigravityProtocol()
	for i, line := range acpFixtureLines(t, "main.out.jsonl") {
		if p.LiveOnly(line) {
			t.Errorf("line %d is live-only", i+1)
		}
	}
}

func TestAntigravity_UserMessage(t *testing.T) {
	p := acpReady(t)
	got := decode(t, mustLine(t)(p.UserMessage("m1", "hi", nil)))
	wantParams := map[string]any{
		"sessionId": "s-1",
		"prompt":    []any{map[string]any{"type": "text", "text": "hi"}},
		"_meta":     map[string]any{"schmux": map[string]any{"userMessageId": "m1"}},
	}
	if got["id"].(float64) != 10 || got["method"] != "session/prompt" || !reflect.DeepEqual(got["params"], wantParams) {
		t.Fatalf("prompt = %v", got)
	}
	if !p.Addressable() {
		t.Fatal("an encode without CommitUserMessage must leave the protocol addressable")
	}

	img := Image{MediaType: "image/png", Data: "AAAA", Path: "/cache/a.png"}
	got = decode(t, mustLine(t)(p.UserMessage("m1", "look", []Image{img})))
	prompt := got["params"].(map[string]any)["prompt"].([]any)
	if len(prompt) != 2 ||
		prompt[0].(map[string]any)["text"] != AppendImagePaths("look", []Image{img}) ||
		!reflect.DeepEqual(prompt[1], map[string]any{"type": "image", "mimeType": "image/png", "data": "AAAA"}) {
		t.Fatalf("image prompt = %v", prompt)
	}

	p.CommitUserMessage("m1")
	if p.Addressable() {
		t.Fatal("addressable with a prompt awaiting its response")
	}
	if _, err := p.UserMessage("m2", "again", nil); !errors.Is(err, ErrNotAddressable) {
		t.Fatalf("second UserMessage err = %v, want ErrNotAddressable", err)
	}
	p.Observe([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":11}`))
	if !p.Addressable() {
		t.Fatal("not addressable after the prompt response")
	}
	if got := decode(t, mustLine(t)(p.UserMessage("m2", "again", nil))); got["id"].(float64) != 12 {
		t.Fatalf("next prompt id = %v, want 12 (the rejected encode allocates none)", got["id"])
	}
}

// mustLine adapts an encoder's (line, err) result for decode.
func mustLine(t *testing.T) func([]byte, error) []byte {
	t.Helper()
	return func(line []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return line
	}
}

func TestAntigravity_Command(t *testing.T) {
	p := acpReady(t)
	got := decode(t, mustLine(t)(p.Command("m2", "/compact")))
	prompt := got["params"].(map[string]any)["prompt"].([]any)
	if got["method"] != "session/prompt" || len(prompt) != 1 || prompt[0].(map[string]any)["text"] != "/compact" {
		t.Fatalf("command = %v", got)
	}
	if _, err := p.Command("m3", "/clear"); err == nil {
		t.Fatal("an unsupported command must return an error")
	}
}

func TestAntigravity_Interrupt(t *testing.T) {
	p := acpReady(t)
	if _, err := p.Interrupt(); err == nil {
		t.Fatal("Interrupt with no prompt awaiting must return an error")
	}
	mustLine(t)(p.UserMessage("m1", "hi", nil))
	p.CommitUserMessage("m1")
	got := decode(t, mustLine(t)(p.Interrupt()))
	if _, has := got["id"]; has {
		t.Fatalf("session/cancel is a notification, got id: %v", got)
	}
	want := map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": "s-1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("interrupt = %v", got)
	}
}

func TestAntigravity_Permission(t *testing.T) {
	p := acpReady(t)
	p.Observe(acpFixtureLines(t, "main.out.jsonl")[15])
	for allow, optionID := range map[bool]string{true: "allow", false: "deny"} {
		got := decode(t, mustLine(t)(p.Permission("1", allow, nil, "")))
		want := map[string]any{"jsonrpc": "2.0", "id": "1", "result": map[string]any{
			"outcome": map[string]any{"outcome": "selected", "optionId": optionID},
		}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("allow=%v: %v", allow, got)
		}
	}
}

func TestAntigravity_PermissionOptionFallback(t *testing.T) {
	p := acpReady(t)
	p.Observe([]byte(`{"jsonrpc":"2.0","id":"5","method":"session/request_permission","params":{"options":[{"optionId":"a","kind":"allow_always"},{"optionId":"r","kind":"reject_always"}]}}`))
	for allow, optionID := range map[bool]string{true: "a", false: "r"} {
		got := decode(t, mustLine(t)(p.Permission("5", allow, nil, "")))
		if id := got["result"].(map[string]any)["outcome"].(map[string]any)["optionId"]; id != optionID {
			t.Errorf("allow=%v: optionId = %v, want %s", allow, id, optionID)
		}
	}

	p.Observe([]byte(`{"jsonrpc":"2.0","id":"6","method":"session/request_permission","params":{"options":[{"optionId":"r","kind":"reject_once"}]}}`))
	if line, err := p.Permission("6", true, nil, ""); err == nil {
		t.Fatalf("Allow with no allow option must return an error, got %s", line)
	}
}

func TestAntigravity_NumericServerRequestID(t *testing.T) {
	p := acpReady(t)
	p.Observe([]byte(`{"jsonrpc":"2.0","id":7,"method":"session/request_permission","params":{"options":[{"optionId":"allow","kind":"allow_once"}]}}`))
	line := mustLine(t)(p.Permission("7", true, nil, ""))
	if got := decode(t, line)["id"]; got != float64(7) {
		t.Fatalf("id = %#v (%s), want the number 7", got, line)
	}
}

func TestAntigravity_StaleRequest(t *testing.T) {
	p := acpReady(t)
	out := acpFixtureLines(t, "main.out.jsonl")
	p.Observe(out[34])
	p.Observe(out[37])
	if line, err := p.Permission("3", true, nil, ""); err == nil {
		t.Fatalf("Permission after the turn closed must return an error, got %s", line)
	}
	if line, err := p.Abort("3"); err == nil {
		t.Fatalf("Abort after the turn closed must return an error, got %s", line)
	}
	if _, err := p.Permission("nope", true, nil, ""); err == nil {
		t.Fatal("Permission for an unknown id must return an error")
	}
}

func TestAntigravity_Abort(t *testing.T) {
	p := acpReady(t)
	p.Observe([]byte(`{"jsonrpc":"2.0","id":"4","method":"fs/read_text_file","params":{}}`))
	got := decode(t, mustLine(t)(p.Abort("4")))
	want := map[string]any{"jsonrpc": "2.0", "id": "4", "error": map[string]any{
		"code": float64(-32601), "message": "schmux: unsupported server request",
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("abort = %v", got)
	}
}

func TestAntigravity_AnswerIsAnError(t *testing.T) {
	if _, err := acpReady(t).Answer("1", map[string][]string{"q": {"a"}}, nil); err == nil {
		t.Fatal("Answer must return an error")
	}
}

func acpUserRecords(ids ...string) []Record {
	var recs []Record
	for _, id := range ids {
		recs = append(recs, Record{Type: RecordUserMessage, ID: id})
	}
	return recs
}

func TestAntigravity_RebuildFromBridgeCapture(t *testing.T) {
	p := newAntigravityProtocol()
	paths := Paths{Input: filepath.Join("testdata", "antigravity", "main.in.jsonl"), Output: filepath.Join("testdata", "antigravity", "main.out.jsonl")}
	unsent, err := p.Rebuild(paths, acpUserRecords("probe-10", "probe-11", "probe-12", "probe-13", "probe-14", "probe-15"))
	if err != nil {
		t.Fatal(err)
	}
	if len(unsent) != 0 {
		t.Fatalf("unsent = %v", unsent)
	}
	if !p.Addressable() {
		t.Fatal("not addressable after the last prompt response")
	}
	if got := decode(t, mustLine(t)(p.UserMessage("m", "hi", nil))); got["id"].(float64) != 16 {
		t.Fatalf("next prompt id = %v, want 16", got["id"])
	}
}

func TestAntigravity_RebuildMidTurn(t *testing.T) {
	out := acpFixtureLines(t, "main.out.jsonl")[:11] // before the first prompt response
	paths := acpPaths(t, acpFixture(t, "main.in.jsonl"), joinLines(out...))
	recs := acpUserRecords("probe-10", "probe-11", "probe-12", "probe-13", "probe-14", "probe-15")

	p := newAntigravityProtocol()
	if _, err := p.Rebuild(paths, recs); err != nil {
		t.Fatal(err)
	}
	if p.Addressable() {
		t.Fatal("addressable with prompts awaiting their responses")
	}

	p = newAntigravityProtocol()
	unsent, err := p.Rebuild(paths, append(recs, acpUserRecords("probe-99")...))
	if err != nil {
		t.Fatal(err)
	}
	if len(unsent) != 1 || unsent[0].ID != "probe-99" {
		t.Fatalf("unsent = %v, want only probe-99", unsent)
	}
}

func TestAntigravity_RebuildReadsLaunchOpts(t *testing.T) {
	_, launch := newAntigravityProtocol().Launch(LaunchOpts{Cwd: "/w", ModelValue: "gemini-4-hydrogen-low"})
	id1Result := []byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`)
	paths := acpPaths(t, joinLines(launch...), joinLines(id1Result))

	p := newAntigravityProtocol()
	if _, err := p.Rebuild(paths, nil); err != nil {
		t.Fatal(err)
	}
	if in, _ := os.ReadFile(paths.Input); !bytes.Equal(in, joinLines(launch...)) {
		t.Fatalf("Rebuild wrote to the input file: %s", in)
	}
	out := p.Observe(id1Result)
	if len(out) != 1 || decode(t, out[0])["method"] != "session/new" {
		t.Fatalf("live id-1 result after Rebuild = %s, want session/new", out)
	}
	out = p.Observe([]byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-1"}}`))
	if len(out) != 1 {
		t.Fatalf("id-2 result = %s", out)
	}
	if got := decode(t, out[0])["params"].(map[string]any)["modelId"]; got != "gemini-4-hydrogen-low" {
		t.Fatalf("modelId = %v", got)
	}
}

func TestAntigravity_RebuildDoesNotReissueWrittenSteps(t *testing.T) {
	_, launch := newAntigravityProtocol().Launch(LaunchOpts{Cwd: "/w"})
	session := []byte(`{"jsonrpc":"2.0","id":2,"method":"session/new","params":{"cwd":"/w","mcpServers":[]}}`)
	paths := acpPaths(t, joinLines(launch[0], session), nil)

	p := newAntigravityProtocol()
	if _, err := p.Rebuild(paths, nil); err != nil {
		t.Fatal(err)
	}
	if out := p.Observe([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)); len(out) != 0 {
		t.Fatalf("a written step was reissued: %s", out)
	}
}

func TestProtocolFor_Antigravity(t *testing.T) {
	p, err := ProtocolFor("antigravity-acp")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name() != "antigravity-acp" {
		t.Fatalf("Name = %q", p.Name())
	}
}

func TestACPIDText(t *testing.T) {
	for in, want := range map[string]string{`"1"`: "1", `1`: "1", `null`: "", ``: "", `"a b"`: "a b"} {
		if got := acpIDText(json.RawMessage(in)); got != want {
			t.Errorf("acpIDText(%s) = %q, want %q", in, got, want)
		}
	}
}
