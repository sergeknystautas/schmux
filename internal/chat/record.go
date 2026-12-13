// Package chat owns chat-kind sessions: the append-only conversation record,
// the tmux file bridge, and the per-session runtime that ties them together.
package chat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// RecordType identifies who wrote a conversation record.
type RecordType string

const (
	RecordUserMessage         RecordType = "user_message"          // the user's words, written before the harness sees them
	RecordUserMessageDispatch RecordType = "user_message_dispatch" // durable dispatch intent for a Claude or Antigravity user_message (id references it)
	RecordUserMessageQueue    RecordType = "user_message_queue"    // live-only schmux queue membership for a user_message
	RecordClaudeTakeover      RecordType = "claude_takeover"       // durable Claude native-queue takeover boundary
	RecordControl             RecordType = "control"               // a line schmux sent the harness (interrupt, answers)
	RecordHarness             RecordType = "harness"               // a line the harness emitted, verbatim
	RecordSession             RecordType = "session"               // schmux ended the session (dispose or restart)
)

// Image is an inline image attachment.
type Image struct {
	MediaType string `json:"media_type"`
	Data      string `json:"data"` // base64
	// Path is the daemon-assigned path of the persisted original in the
	// workspace cache. Set at send time; server→client only.
	Path string `json:"path,omitempty"`
	// Preview fields are populated only in outbound dashboard frames.
	PreviewURL    string `json:"preview_url,omitempty"`
	PreviewWidth  int    `json:"preview_width,omitempty"`
	PreviewHeight int    `json:"preview_height,omitempty"`
}

// AppendImagePaths appends the persisted-image path suffix to a user message,
// the same format terminal spawns use (appendImagePathsToPrompt). Images
// without a path are skipped; text is returned unchanged when none have one.
func AppendImagePaths(text string, images []Image) string {
	var paths []string
	for _, img := range images {
		if img.Path != "" {
			paths = append(paths, img.Path)
		}
	}
	if len(paths) == 0 {
		return text
	}
	var sb strings.Builder
	sb.WriteString(text)
	sb.WriteString("\n\nImage attachments:")
	for i, p := range paths {
		sb.WriteString(fmt.Sprintf("\nImage #%d: %s", i+1, p))
	}
	return sb.String()
}

// Record is one conversation entry or live queue-state overlay.
type Record struct {
	Ts     string          `json:"ts"`
	Type   RecordType      `json:"type"`
	ID     string          `json:"id,omitempty"`     // user_message and records that reference one by id
	Text   string          `json:"text,omitempty"`   // user_message only
	Images []Image         `json:"images,omitempty"` // user_message only
	Line   json.RawMessage `json:"line,omitempty"`   // control and harness: the raw JSON object
	Event  string          `json:"event,omitempty"`  // session only: "ended"
	Queued *bool           `json:"queued,omitempty"` // user_message_queue only
	// Seq is the durable record's 1-based position in the log. Wire-only:
	// assigned on read and after append, never written to the log.
	Seq uint64 `json:"seq,omitempty"`
}

// SequenceRecords assigns delivery sequences 1..N in log order and returns N.
func SequenceRecords(records []Record) uint64 {
	for i := range records {
		records[i].Seq = uint64(i + 1)
	}
	return uint64(len(records))
}

// RecordsAfter sequences records and returns those with a sequence greater
// than after. An after beyond the log cannot be resumed from: every record is
// returned with reset set.
func RecordsAfter(records []Record, after uint64) (suffix []Record, lastSeq uint64, reset bool) {
	lastSeq = SequenceRecords(records)
	if after > lastSeq {
		return records, lastSeq, true
	}
	return records[after:], lastSeq, false
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// NewUserMessage builds a user_message record with a fresh id.
func NewUserMessage(text string, images []Image) Record {
	return Record{Ts: now(), Type: RecordUserMessage, ID: uuid.New().String(), Text: text, Images: images}
}

// NewUserMessageDispatch records the durable intent to append a user_message
// to the harness input. Claude-only: the marker is appended before the
// harness input write, and rebuild confirms dispatch by finding the
// matching encoded input line. The marker alone is not a claim the write
// succeeded.
func NewUserMessageDispatch(id string) Record {
	return Record{Ts: now(), Type: RecordUserMessageDispatch, ID: id}
}

// NewUserMessageQueue reports whether id is currently held in schmux's queue.
// Queue records are live state: Runtime fans them out and adds current held
// messages to subscription snapshots, but never persists them in the log.
func NewUserMessageQueue(id string, queued bool) Record {
	return Record{Ts: now(), Type: RecordUserMessageQueue, ID: id, Queued: &queued}
}

func NewClaudeTakeover() Record {
	return Record{Ts: now(), Type: RecordClaudeTakeover}
}

// NewControl wraps a line schmux is about to send to the harness.
func NewControl(line []byte) Record {
	return Record{Ts: now(), Type: RecordControl, Line: json.RawMessage(append([]byte{}, line...))}
}

// NewHarness wraps a line the harness emitted.
func NewHarness(line []byte) Record {
	return Record{Ts: now(), Type: RecordHarness, Line: json.RawMessage(append([]byte{}, line...))}
}

// NewSessionEnded marks the point where schmux disposed the session. The
// harness is killed in the same call: a reader that sees this record knows no
// result is coming.
func NewSessionEnded() Record {
	return Record{Ts: now(), Type: RecordSession, Event: "ended"}
}

// ConversationPath returns the conversation record inside a session directory.
func ConversationPath(sessionDir string) string {
	return filepath.Join(sessionDir, "conversation.jsonl")
}

// Log is the append-only conversation record for one session.
type Log struct {
	path string
	mu   sync.Mutex
}

// OpenLog creates the parent directory and the file if missing.
func OpenLog(path string) (*Log, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("chat: create record dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("chat: open record: %w", err)
	}
	f.Close()
	return &Log{path: path}, nil
}

// Path returns the record's file path.
func (l *Log) Path() string { return l.path }

// Append writes one record as a JSON line.
func (l *Log) Append(rec Record) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

// ReadAll parses every record. Malformed lines are skipped.
func (l *Log) ReadAll() ([]Record, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.Open(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024) // image records are large
	for sc.Scan() {
		var r Record
		if err := json.Unmarshal(sc.Bytes(), &r); err == nil {
			out = append(out, r)
		}
	}
	return out, sc.Err()
}

// FindImage looks up one persisted user attachment for a missing preview.
// The UUID prefilter avoids decoding unrelated large image records.
func FindImage(path, messageID string, index int) (Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return Image{}, err
	}
	defer f.Close()
	needle := []byte(`"id":"` + messageID + `"`)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		if !bytes.Contains(sc.Bytes(), needle) {
			continue
		}
		var rec Record
		if json.Unmarshal(sc.Bytes(), &rec) == nil && rec.Type == RecordUserMessage && rec.ID == messageID && index >= 0 && index < len(rec.Images) {
			return rec.Images[index], nil
		}
	}
	if err := sc.Err(); err != nil {
		return Image{}, err
	}
	return Image{}, os.ErrNotExist
}

// CopyLog copies src to dst byte for byte (restart seeding).
func CopyLog(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
