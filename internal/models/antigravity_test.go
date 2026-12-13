package models

import (
	"context"
	"testing"

	"github.com/sergeknystautas/schmux/internal/config"
	"github.com/sergeknystautas/schmux/internal/detect"
)

// realAgyModelsOutput is `agy models` output: one `<id>\t<display name>` line per model.
const realAgyModelsOutput = "gemini-3-5-flash-medium\tGemini 3.5 Flash (Medium)\n" +
	"gemini-3-5-flash-high\tGemini 3.5 Flash (High)\n" +
	"gemini-3-5-flash-low\tGemini 3.5 Flash (Low)\n" +
	"gemini-3-1-pro-low\tGemini 3.1 Pro (Low)\n" +
	"gemini-3-1-pro-high\tGemini 3.1 Pro (High)\n" +
	"claude-sonnet-4-6-thinking\tClaude Sonnet 4.6 (Thinking)\n" +
	"claude-opus-4-6-thinking\tClaude Opus 4.6 (Thinking)\n" +
	"gpt-oss-120b-medium\tGPT-OSS 120B (Medium)\n"

// capturedAgyModels is lines 2-5 of the live probe's models.txt (agy 1.5.25).
const capturedAgyModels = "gemini-4-hydrogen-high\tGemini 4 Hydrogen (High)\n" +
	"gemini-4-hydrogen-xhigh\tGemini 4 Hydrogen (XHigh)\n" +
	"gemini-4-hydrogen-medium\tGemini 4 Hydrogen (Medium)\n" +
	"gemini-4-hydrogen-low\tGemini 4 Hydrogen (Low)\n"

func TestParseAntigravityModels(t *testing.T) {
	models := parseAntigravityModels([]byte(realAgyModelsOutput))
	if len(models) != 8 {
		t.Fatalf("expected 8 models, got %d: %+v", len(models), models)
	}

	// Spot-check each: ID (prefix + id column), DisplayName (display column),
	// Provider (id prefix), and a single antigravity runner whose ModelValue is
	// the id column with no secrets/endpoint.
	cases := []struct {
		value    string
		display  string
		id       string
		provider string
	}{
		{"gemini-3-5-flash-medium", "Gemini 3.5 Flash (Medium)", "antigravity-gemini-3-5-flash-medium", "google"},
		{"gemini-3-5-flash-low", "Gemini 3.5 Flash (Low)", "antigravity-gemini-3-5-flash-low", "google"},
		{"gemini-3-1-pro-high", "Gemini 3.1 Pro (High)", "antigravity-gemini-3-1-pro-high", "google"},
		{"claude-sonnet-4-6-thinking", "Claude Sonnet 4.6 (Thinking)", "antigravity-claude-sonnet-4-6-thinking", "anthropic"},
		{"claude-opus-4-6-thinking", "Claude Opus 4.6 (Thinking)", "antigravity-claude-opus-4-6-thinking", "anthropic"},
		{"gpt-oss-120b-medium", "GPT-OSS 120B (Medium)", "antigravity-gpt-oss-120b-medium", "openai"},
	}
	byID := map[string]detect.Model{}
	for _, m := range models {
		byID[m.ID] = m
	}
	for _, c := range cases {
		m, ok := byID[c.id]
		if !ok {
			t.Errorf("missing model %q (for %q)", c.id, c.display)
			continue
		}
		if m.DisplayName != c.display {
			t.Errorf("%q DisplayName = %q, want %q", c.id, m.DisplayName, c.display)
		}
		if m.Provider != c.provider {
			t.Errorf("%q Provider = %q, want %q", c.id, m.Provider, c.provider)
		}
		spec, ok := m.RunnerFor("antigravity")
		if !ok {
			t.Errorf("%q: missing antigravity runner", c.id)
			continue
		}
		if spec.ModelValue != c.value {
			t.Errorf("%q runner ModelValue = %q, want id column %q", c.id, spec.ModelValue, c.value)
		}
		if spec.Endpoint != "" {
			t.Errorf("%q runner Endpoint = %q, want empty", c.id, spec.Endpoint)
		}
		if len(spec.RequiredSecrets) != 0 {
			t.Errorf("%q runner RequiredSecrets = %v, want empty", c.id, spec.RequiredSecrets)
		}
		if len(m.Runners) != 1 {
			t.Errorf("%q: expected exactly 1 runner, got %d (%v)", c.id, len(m.Runners), m.Runners)
		}
	}

	// IDs must all carry the antigravity- prefix (no collision with registry/user/default IDs).
	for _, m := range models {
		if len(m.ID) < len("antigravity-") || m.ID[:len("antigravity-")] != "antigravity-" {
			t.Errorf("model ID %q missing antigravity- prefix", m.ID)
		}
	}
}

func TestParseAntigravityModels_Columns(t *testing.T) {
	cases := []struct {
		name         string
		in           string
		wantID       string
		wantDisplay  string
		wantValue    string
		wantProvider string
	}{
		{name: "tab separated", in: "gemini-4-hydrogen-low\tGemini 4 Hydrogen (Low)\n",
			wantID: "antigravity-gemini-4-hydrogen-low", wantDisplay: "Gemini 4 Hydrogen (Low)",
			wantValue: "gemini-4-hydrogen-low", wantProvider: "google"},
		{name: "space padded", in: "gemini-4-hydrogen-high    Gemini 4 Hydrogen (High)\n",
			wantID: "antigravity-gemini-4-hydrogen-high", wantDisplay: "Gemini 4 Hydrogen (High)",
			wantValue: "gemini-4-hydrogen-high", wantProvider: "google"},
		{name: "no display column", in: "gemini-4-hydrogen-low\n",
			wantID: "antigravity-gemini-4-hydrogen-low", wantDisplay: "gemini-4-hydrogen-low",
			wantValue: "gemini-4-hydrogen-low", wantProvider: "google"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parseAntigravityModels([]byte(c.in))
			if len(got) != 1 {
				t.Fatalf("got %d models, want 1: %+v", len(got), got)
			}
			m := got[0]
			if m.ID != c.wantID || m.DisplayName != c.wantDisplay || m.Provider != c.wantProvider {
				t.Errorf("got ID=%q DisplayName=%q Provider=%q, want %q %q %q",
					m.ID, m.DisplayName, m.Provider, c.wantID, c.wantDisplay, c.wantProvider)
			}
			if v := m.Runners["antigravity"].ModelValue; v != c.wantValue {
				t.Errorf("ModelValue = %q, want %q", v, c.wantValue)
			}
		})
	}
}

func TestParseAntigravityModels_CapturedList(t *testing.T) {
	got := parseAntigravityModels([]byte(capturedAgyModels))
	want := []string{
		"gemini-4-hydrogen-high", "gemini-4-hydrogen-xhigh",
		"gemini-4-hydrogen-medium", "gemini-4-hydrogen-low",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d models, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if v := got[i].Runners["antigravity"].ModelValue; v != w {
			t.Errorf("model %d ModelValue = %q, want %q", i, v, w)
		}
	}
}

func TestParseAntigravityModels_EmptyAndMalformed(t *testing.T) {
	cases := map[string]string{
		"empty":          "",
		"whitespace":     "   \n\n  \t\n",
		"sign-in prompt": "Error: not signed in. Run `agy auth login`.\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if got := parseAntigravityModels([]byte(in)); len(got) != 0 {
				t.Errorf("parseAntigravityModels(%q) = %d models, want 0", in, len(got))
			}
		})
	}
}

func TestParseAntigravityModels_BlankLinesSkipped(t *testing.T) {
	in := []byte("\nclaude-opus-4-6-thinking\tClaude Opus 4.6 (Thinking)\n\n  \ngemini-3-5-flash-low\tGemini 3.5 Flash (Low)\n")
	got := parseAntigravityModels(in)
	if len(got) != 2 {
		t.Fatalf("expected 2 models (blank lines skipped), got %d: %+v", len(got), got)
	}
}

func TestAntigravityModelsCatalog_PresentWhenDetected(t *testing.T) {
	mm := New(&config.Config{}, []detect.Tool{{Name: "antigravity", Command: "agy"}}, "", testLogger)
	mm.SetAntigravityModels(parseAntigravityModels([]byte(realAgyModelsOutput)))

	catalog, err := mm.GetCatalog()
	if err != nil {
		t.Fatalf("GetCatalog: %v", err)
	}
	ids := map[string]bool{}
	for _, m := range catalog.Models {
		ids[m.ID] = true
	}
	if !ids["antigravity-claude-opus-4-6-thinking"] {
		t.Errorf("antigravity model missing from catalog when agy is detected; have %v", ids)
	}
}

func TestSetAntigravityModels_ChangeDetection(t *testing.T) {
	mm := New(&config.Config{}, []detect.Tool{{Name: "antigravity", Command: "agy"}}, "", testLogger)
	models := parseAntigravityModels([]byte(realAgyModelsOutput))

	if !mm.SetAntigravityModels(models) {
		t.Error("first set (nil -> models) should report changed")
	}
	if mm.SetAntigravityModels(models) {
		t.Error("identical re-set should report unchanged (suppresses redundant broadcast)")
	}
	if !mm.SetAntigravityModels(models[:len(models)-1]) {
		t.Error("removing a model should report changed")
	}
	if !mm.SetAntigravityModels(nil) {
		t.Error("clearing a non-empty layer should report changed (so the clear is broadcast)")
	}
}

func TestFetchAntigravityModels_KeepsStaleOnError(t *testing.T) {
	mm := New(&config.Config{}, []detect.Tool{{Name: "antigravity", Command: "agy"}}, "", testLogger)
	mm.SetAntigravityModels(parseAntigravityModels([]byte(realAgyModelsOutput)))

	// A failing `agy models` (here `false models`, which exits non-zero) must not
	// wipe the previously discovered layer — only a successful empty result clears.
	mm.fetchAntigravityModels(context.Background(), "false")

	catalog, err := mm.GetCatalog()
	if err != nil {
		t.Fatalf("GetCatalog: %v", err)
	}
	found := false
	for _, m := range catalog.Models {
		if m.ID == "antigravity-claude-opus-4-6-thinking" {
			found = true
		}
	}
	if !found {
		t.Error("antigravity models were wiped on a failed discovery; want them retained")
	}
}

func TestAntigravityModelsCatalog_AbsentWhenNotDetected(t *testing.T) {
	// agy NOT detected (only claude). Discovered models have only an antigravity
	// runner, so GetCatalog must exclude them (no available runner).
	mm := New(&config.Config{}, []detect.Tool{{Name: "claude", Command: "claude"}}, "", testLogger)
	mm.SetAntigravityModels(parseAntigravityModels([]byte(realAgyModelsOutput)))

	catalog, err := mm.GetCatalog()
	if err != nil {
		t.Fatalf("GetCatalog: %v", err)
	}
	for _, m := range catalog.Models {
		if len(m.ID) >= len("antigravity-") && m.ID[:len("antigravity-")] == "antigravity-" {
			if m.ID == "antigravity" {
				continue // the bare default entry is also excluded (no detected runner), but be safe
			}
			t.Errorf("antigravity model %q should be absent when agy not detected", m.ID)
		}
	}
}
