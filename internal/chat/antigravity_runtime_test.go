package chat

import (
	"bytes"
	"os"
	"reflect"
	"testing"
)

func TestExtractControlRequestID_Antigravity(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{`{"jsonrpc":"2.0","id":"1","result":{"outcome":{"outcome":"selected","optionId":"allow"}}}`, "1"},
		{`{"jsonrpc":"2.0","id":7,"error":{"code":-32601,"message":"x"}}`, "7"},
		{`{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"s"}}`, ""},
		{`{"jsonrpc":"2.0","id":10,"method":"session/prompt","params":{}}`, ""},
	} {
		if got := extractControlRequestID([]byte(tc.line), ProtocolAntigravity); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestExtractControlRequestID_CodexUnchanged(t *testing.T) {
	if got := extractControlRequestID([]byte(`{"id":3,"result":{}}`), ProtocolCodex); got != "3" {
		t.Fatalf("got %q, want 3", got)
	}
}

func appendOutput(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		if _, err := f.WriteString(l + "\n"); err != nil {
			t.Fatal(err)
		}
	}
}

// pendingTypes returns the types of the records already delivered to a
// subscription, without waiting for more.
func pendingTypes(live <-chan Record) []RecordType {
	var types []RecordType
	for {
		select {
		case rec := <-live:
			types = append(types, rec.Type)
		default:
			return types
		}
	}
}

// promptsIn returns the text and user message id of every session/prompt line
// in an input file.
func promptsIn(t *testing.T, path string) (texts []string, ids []string) {
	t.Helper()
	for _, line := range acpFileLines(t, path) {
		v := decode(t, line)
		if v["method"] != "session/prompt" {
			continue
		}
		params := v["params"].(map[string]any)
		texts = append(texts, params["prompt"].([]any)[0].(map[string]any)["text"].(string))
		ids = append(ids, params["_meta"].(map[string]any)["schmux"].(map[string]any)["userMessageId"].(string))
	}
	return texts, ids
}

func acpFileLines(t *testing.T, path string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		return nil
	}
	return bytes.Split(bytes.TrimSpace(b), []byte("\n"))
}

func TestRuntime_AntigravityHoldsOneMessagePerTurn(t *testing.T) {
	dir := t.TempDir()
	paths := PathsFor(dir)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	// As Runtime.Start would find it: the launch fields are in the input file.
	_, launch := newAntigravityProtocol().Launch(LaunchOpts{Cwd: dir})
	if err := os.WriteFile(paths.Input, joinLines(launch...), 0o644); err != nil {
		t.Fatal(err)
	}
	proto, err := ProtocolFor(ProtocolAntigravity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := proto.Rebuild(paths, nil); err != nil {
		t.Fatal(err)
	}
	rt, err := NewRuntime("s1", proto, paths, "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.Stop)
	sub, err := rt.Subscribe(0)
	if err != nil {
		t.Fatal(err)
	}
	live := sub.Live

	first, err := rt.Send("first", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rt.Send("second", nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []RecordType{RecordUserMessage, RecordUserMessageQueue, RecordUserMessage, RecordUserMessageQueue}
	if got := pendingTypes(live); !reflect.DeepEqual(got, wantTypes) {
		t.Fatalf("after Send: %v, want %v", got, wantTypes)
	}
	if texts, _ := promptsIn(t, paths.Input); len(texts) != 0 {
		t.Fatalf("held messages must not be written yet: %v", texts)
	}

	appendOutput(t, paths.Output, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`)
	rt.drain()
	lines := acpFileLines(t, paths.Input)
	if got := decode(t, lines[len(lines)-1])["method"]; got != "session/new" {
		t.Fatalf("after the id-1 result the last input line is %v, want session/new", got)
	}
	if got := pendingTypes(live); !reflect.DeepEqual(got, []RecordType{RecordHarness}) {
		t.Fatalf("after id-1 result: %v", got)
	}

	appendOutput(t, paths.Output, `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s-1"}}`)
	rt.drain()
	texts, ids := promptsIn(t, paths.Input)
	if !reflect.DeepEqual(texts, []string{"first"}) || !reflect.DeepEqual(ids, []string{first.ID}) {
		t.Fatalf("after the session answer prompts = %v %v, want only first", texts, ids)
	}
	wantTypes = []RecordType{RecordHarness, RecordUserMessageDispatch, RecordUserMessageQueue}
	got := pendingTypes(live)
	if !reflect.DeepEqual(got, wantTypes) {
		t.Fatalf("after id-2 result: %v, want %v", got, wantTypes)
	}

	appendOutput(t, paths.Output, `{"jsonrpc":"2.0","id":10,"result":{"stopReason":"end_turn"}}`)
	rt.drain()
	texts, ids = promptsIn(t, paths.Input)
	if !reflect.DeepEqual(texts, []string{"first", "second"}) || ids[1] != second.ID {
		t.Fatalf("after the prompt response prompts = %v %v, want second released", texts, ids)
	}
	if got := pendingTypes(live); !reflect.DeepEqual(got, wantTypes) {
		t.Fatalf("after prompt response: %v, want %v", got, wantTypes)
	}

	recs, err := (&Log{path: paths.Conversation}).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var dispatched []string
	for _, rec := range recs {
		if rec.Type == RecordUserMessageDispatch {
			dispatched = append(dispatched, rec.ID)
		}
	}
	if !reflect.DeepEqual(dispatched, []string{first.ID, second.ID}) {
		t.Fatalf("dispatch markers = %v, want [first second]", dispatched)
	}
}
