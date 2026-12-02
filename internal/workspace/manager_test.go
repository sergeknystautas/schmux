package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/sergeknystautas/schmux/internal/api/contracts"
	"github.com/sergeknystautas/schmux/internal/config"
	"github.com/sergeknystautas/schmux/internal/repo"
	"github.com/sergeknystautas/schmux/internal/state"
	"github.com/sergeknystautas/schmux/internal/tmux"
)

// testLogger returns a discard logger suitable for use in tests.
func testLogger() *log.Logger {
	return log.NewWithOptions(io.Discard, log.Options{})
}

func TestExtractRepoHost(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		repoURL string
		want    string
	}{
		{"https URL", "https://github.com/user/repo.git", "github.com"},
		{"https URL no .git", "https://github.com/user/repo", "github.com"},
		{"http URL", "http://gitlab.com/user/repo.git", "gitlab.com"},
		{"git@ SSH URL", "git@github.com:user/repo.git", "github.com"},
		{"git@ with port", "git@gitlab.example.com:user/repo.git", "gitlab.example.com"},
		{"ssh:// URL", "ssh://git@bitbucket.org/user/repo", "git@bitbucket.org"},
		{"local repo", "local:myproject", "local"},
		{"unknown format", "just-a-string", "unknown"},
		{"empty string", "", "unknown"},
		{"https host only", "https://example.com", "example.com"},
		{"ssh host only", "ssh://myhost.net", "myhost.net"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractRepoHost(tt.repoURL)
			if got != tt.want {
				t.Errorf("extractRepoHost(%q) = %q, want %q", tt.repoURL, got, tt.want)
			}
		})
	}
}

func TestExtractWorkspaceNumber(t *testing.T) {
	t.Parallel()
	tests := []struct {
		id      string
		want    int
		wantErr bool
	}{
		{"test-001", 1, false},
		{"test-002", 2, false},
		{"test-123", 123, false},
		{"myproject-999", 999, false},
		{"invalid", 0, true},
		{"test-abc", 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			got, err := extractWorkspaceNumber(tt.id)
			if (err != nil) != tt.wantErr {
				t.Errorf("extractWorkspaceNumber() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("extractWorkspaceNumber() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFindNextWorkspaceNumber(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		workspaces []state.Workspace
		want       int
	}{
		{
			name:       "no workspaces",
			workspaces: []state.Workspace{},
			want:       1,
		},
		{
			name: "single workspace - returns next",
			workspaces: []state.Workspace{
				{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
			},
			want: 2,
		},
		{
			name: "sequential workspaces - returns next",
			workspaces: []state.Workspace{
				{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
				{ID: "test-002", Repo: "test", Branch: "main", Path: "/tmp/test-002"},
				{ID: "test-003", Repo: "test", Branch: "main", Path: "/tmp/test-003"},
			},
			want: 4,
		},
		{
			name: "gap at start - fills first gap",
			workspaces: []state.Workspace{
				{ID: "test-003", Repo: "test", Branch: "main", Path: "/tmp/test-003"},
			},
			want: 1,
		},
		{
			name: "gap in middle - fills first gap",
			workspaces: []state.Workspace{
				{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
				{ID: "test-003", Repo: "test", Branch: "main", Path: "/tmp/test-003"},
			},
			want: 2,
		},
		{
			name: "multiple gaps - fills first gap",
			workspaces: []state.Workspace{
				{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
				{ID: "test-003", Repo: "test", Branch: "main", Path: "/tmp/test-003"},
				{ID: "test-006", Repo: "test", Branch: "main", Path: "/tmp/test-006"},
			},
			want: 2,
		},
		{
			name: "large gap - fills first gap",
			workspaces: []state.Workspace{
				{ID: "test-100", Repo: "test", Branch: "main", Path: "/tmp/test-100"},
			},
			want: 1,
		},
		{
			name: "non-sequential with existing middle numbers",
			workspaces: []state.Workspace{
				{ID: "test-002", Repo: "test", Branch: "main", Path: "/tmp/test-002"},
				{ID: "test-004", Repo: "test", Branch: "main", Path: "/tmp/test-004"},
			},
			want: 1,
		},
		{
			name: "fills all gaps sequentially",
			workspaces: []state.Workspace{
				{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
				{ID: "test-002", Repo: "test", Branch: "main", Path: "/tmp/test-002"},
			},
			want: 3,
		},
		{
			name: "handles large numbers",
			workspaces: []state.Workspace{
				{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
				{ID: "test-002", Repo: "test", Branch: "main", Path: "/tmp/test-002"},
				{ID: "test-999", Repo: "test", Branch: "main", Path: "/tmp/test-999"},
			},
			want: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := findNextWorkspaceNumber(tt.workspaces)
			if got != tt.want {
				t.Errorf("findNextWorkspaceNumber() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNew(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.WorkspacePath = "/tmp/workspaces"
	statePath := t.TempDir() + "/state.json"
	st := state.New(statePath, nil)

	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	if m == nil {
		t.Fatal("New() returned nil")
	}
	if m.config != cfg {
		t.Error("config not set correctly")
	}
	if m.state != st {
		t.Error("state not set correctly")
	}
}

func TestGetWorkspacesForRepo(t *testing.T) {
	t.Parallel()
	statePath := t.TempDir() + "/state.json"
	st := state.New(statePath, nil)

	// Add some workspaces
	st.Workspaces = []state.Workspace{
		{ID: "test-001", Repo: "test", Branch: "main", Path: "/tmp/test-001"},
		{ID: "test-002", Repo: "test", Branch: "develop", Path: "/tmp/test-002"},
		{ID: "other-001", Repo: "other", Branch: "main", Path: "/tmp/other-001"},
	}

	cfg := &config.Config{}
	cfg.WorkspacePath = "/tmp/workspaces"
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	workspaces := m.getWorkspacesForRepo("test")
	if len(workspaces) != 2 {
		t.Errorf("expected 2 workspaces, got %d", len(workspaces))
	}

	workspaces = m.getWorkspacesForRepo("other")
	if len(workspaces) != 1 {
		t.Errorf("expected 1 workspace, got %d", len(workspaces))
	}

	workspaces = m.getWorkspacesForRepo("nonexistent")
	if len(workspaces) != 0 {
		t.Errorf("expected 0 workspaces, got %d", len(workspaces))
	}
}

func TestDispose(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Create test workspace directory and state entry
	workspaceID := "test-001"
	workspacePath := filepath.Join(tmpDir, workspaceID)
	if err := os.MkdirAll(workspacePath, 0755); err != nil {
		t.Fatalf("failed to create test workspace directory: %v", err)
	}

	w := state.Workspace{
		ID:     workspaceID,
		Repo:   "test",
		Branch: "main",
		Path:   workspacePath,
	}
	st.AddWorkspace(w)

	// Initialize git repository to satisfy git safety check
	if err := exec.Command("git", "init", "-q", workspacePath).Run(); err != nil {
		t.Fatalf("failed to initialize git repository: %v", err)
	}

	// Dispose the workspace
	err := m.Dispose(context.Background(), workspaceID)
	if err != nil {
		t.Errorf("Dispose() error = %v", err)
	}

	// Verify workspace removed from state
	_, found := st.GetWorkspace(workspaceID)
	if found {
		t.Error("workspace should be removed from state")
	}

	// Verify directory deleted
	if _, err := os.Stat(workspacePath); !os.IsNotExist(err) {
		t.Error("workspace directory should be deleted")
	}
}

// TestDispose_LeftoverRecyclableRecordIsDeleted verifies that a leftover
// record whose status is still "recyclable" disposes through the normal path:
// its directory and its state record both go.
func TestDispose_LeftoverRecyclableRecordIsDeleted(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	workspaceID := "test-001"
	workspacePath := filepath.Join(tmpDir, workspaceID)
	if err := os.MkdirAll(workspacePath, 0755); err != nil {
		t.Fatalf("failed to create test workspace directory: %v", err)
	}
	if err := exec.Command("git", "init", "-q", workspacePath).Run(); err != nil {
		t.Fatalf("failed to initialize git repository: %v", err)
	}

	st.AddWorkspace(state.Workspace{
		ID:     workspaceID,
		Repo:   "test",
		Branch: "main",
		Path:   workspacePath,
		Status: "recyclable",
	})

	if err := m.Dispose(context.Background(), workspaceID); err != nil {
		t.Fatalf("Dispose() error = %v, want nil", err)
	}

	if _, err := os.Stat(workspacePath); !os.IsNotExist(err) {
		t.Error("workspace directory should be deleted")
	}
	if _, found := st.GetWorkspace(workspaceID); found {
		t.Error("workspace should be removed from state")
	}
}

func TestDispose_NotFound(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Try to dispose non-existent workspace
	err := m.Dispose(context.Background(), "nonexistent")
	if err == nil {
		t.Error("Dispose() should return error for non-existent workspace")
	}
	if err != nil && err.Error() != "workspace not found: nonexistent" {
		t.Errorf("Dispose() error = %v, want 'workspace not found: nonexistent'", err)
	}
}

func TestDispose_ActiveSessions(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Create test workspace directory and state entry
	workspaceID := "test-001"
	workspacePath := filepath.Join(tmpDir, workspaceID)
	if err := os.MkdirAll(workspacePath, 0755); err != nil {
		t.Fatalf("failed to create test workspace directory: %v", err)
	}

	w := state.Workspace{
		ID:     workspaceID,
		Repo:   "test",
		Branch: "main",
		Path:   workspacePath,
	}
	st.AddWorkspace(w)

	// Initialize git repository to satisfy git safety check
	if err := exec.Command("git", "init", "-q", workspacePath).Run(); err != nil {
		t.Fatalf("failed to initialize git repository: %v", err)
	}

	// Add an active session for this workspace
	sess := state.Session{
		ID:          "sess-001",
		WorkspaceID: workspaceID,
		Target:      "test-agent",
	}
	st.AddSession(sess)

	// Try to dispose workspace with active session
	err := m.Dispose(context.Background(), workspaceID)
	if err == nil {
		t.Error("Dispose() should return error when workspace has active sessions")
	}
	if err != nil && err.Error() != "workspace has active sessions: test-001" {
		t.Errorf("Dispose() error = %v, want 'workspace has active sessions: test-001'", err)
	}

	// Verify workspace still exists in state (not removed)
	_, found := st.GetWorkspace(workspaceID)
	if !found {
		t.Error("workspace should still exist in state after failed dispose")
	}

	// Verify directory still exists
	if _, err := os.Stat(workspacePath); os.IsNotExist(err) {
		t.Error("workspace directory should still exist after failed dispose")
	}
}

func TestDispose_ZombieWorkspace_EmptyDir(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Create workspace directory with NO git metadata (zombie state)
	workspaceID := "zombie-001"
	workspacePath := filepath.Join(tmpDir, workspaceID)
	if err := os.MkdirAll(workspacePath, 0755); err != nil {
		t.Fatalf("failed to create zombie workspace directory: %v", err)
	}

	w := state.Workspace{
		ID:     workspaceID,
		Repo:   "test",
		Branch: "main",
		Path:   workspacePath,
		VCS:    "git",
	}
	st.AddWorkspace(w)

	// Dispose should succeed — dir is empty, no VCS metadata
	err := m.Dispose(context.Background(), workspaceID)
	if err != nil {
		t.Errorf("Dispose() of empty zombie should succeed, got error: %v", err)
	}

	// Workspace removed from state
	_, found := st.GetWorkspace(workspaceID)
	if found {
		t.Error("zombie workspace should be removed from state")
	}

	// Empty directory should be removed
	if _, err := os.Stat(workspacePath); !os.IsNotExist(err) {
		t.Error("empty zombie directory should be deleted")
	}
}

func TestDispose_ZombieWorkspace_NonEmptyDir(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Create zombie workspace with leftover files (no VCS metadata)
	workspaceID := "zombie-002"
	workspacePath := filepath.Join(tmpDir, workspaceID)
	if err := os.MkdirAll(filepath.Join(workspacePath, ".schmux", "events"), 0755); err != nil {
		t.Fatalf("failed to create zombie workspace directory: %v", err)
	}

	w := state.Workspace{
		ID:     workspaceID,
		Repo:   "test",
		Branch: "main",
		Path:   workspacePath,
		VCS:    "git",
	}
	st.AddWorkspace(w)

	// Dispose should succeed — workspace removed from state
	err := m.Dispose(context.Background(), workspaceID)
	if err != nil {
		t.Errorf("Dispose() of non-empty zombie should succeed, got error: %v", err)
	}

	// Workspace removed from state
	_, found := st.GetWorkspace(workspaceID)
	if found {
		t.Error("zombie workspace should be removed from state")
	}

	// Non-empty directory is moved aside to one remnant, not deleted
	if _, err := os.Stat(workspacePath); !os.IsNotExist(err) {
		t.Errorf("zombie directory should be gone from its original path, stat err = %v", err)
	}
	remnants, err := filepath.Glob(workspacePath + ".disposed-*")
	if err != nil || len(remnants) != 1 {
		t.Fatalf("remnants = %v, err = %v; want exactly one", remnants, err)
	}
	if info, err := os.Stat(filepath.Join(remnants[0], ".schmux", "events")); err != nil || !info.IsDir() {
		t.Errorf("remnant should hold .schmux/events, stat err = %v", err)
	}
}

// TestDispose_Integration creates a real git workspace and disposes it.
func TestDispose_Integration(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)

	// Create test repo with a branch
	repoDir := gitTestWorkTree(t)
	gitTestBranch(t, repoDir, "feature-1")

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})

	// Create workspace via GetOrCreate (real git clone/checkout)
	ws, err := m.GetOrCreate(context.Background(), repoDir, "main")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	// Verify workspace exists
	if _, err := os.Stat(ws.Path); os.IsNotExist(err) {
		t.Fatal("workspace directory should exist after GetOrCreate")
	}

	// Verify state entry
	wsState, found := st.GetWorkspace(ws.ID)
	if !found {
		t.Fatal("workspace should be in state")
	}
	if wsState.Branch != "main" {
		t.Errorf("expected branch main, got %s", wsState.Branch)
	}

	// Dispose the workspace
	if err := m.Dispose(context.Background(), ws.ID); err != nil {
		t.Fatalf("Dispose failed: %v", err)
	}

	// Verify directory deleted
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Error("workspace directory should be deleted after Dispose")
	}

	// Verify state removed
	_, found = st.GetWorkspace(ws.ID)
	if found {
		t.Error("workspace should be removed from state after Dispose")
	}
}

// TestDispose_DeletesLocalBranch verifies that disposing a workspace deletes
// the local branch from the bare clone when the branch was never pushed to remote.
func TestDispose_DeletesLocalBranch(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)

	// Create test repo (source / "remote") — only has main branch
	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})
	ctx := context.Background()

	// Create workspace on a new branch that doesn't exist on origin.
	// addWorktree will create it locally from origin/main.
	ws, err := m.GetOrCreate(ctx, repoDir, "feature-local-only")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	// Find the bare clone path so we can verify branch existence
	worktreeBasePath, err := m.findWorktreeBaseForWorkspace(*ws)
	if err != nil {
		t.Fatalf("findWorktreeBaseForWorkspace failed: %v", err)
	}

	// Verify branch exists in bare clone before dispose
	if !m.localBranchExists(ctx, worktreeBasePath, "feature-local-only") {
		t.Fatal("branch should exist in bare clone before dispose")
	}

	// Dispose the workspace
	if err := m.Dispose(context.Background(), ws.ID); err != nil {
		t.Fatalf("Dispose failed: %v", err)
	}

	// Verify the local branch was deleted from the bare clone
	if m.localBranchExists(ctx, worktreeBasePath, "feature-local-only") {
		t.Error("local branch should be deleted after dispose when not pushed to remote")
	}
}

// TestDispose_PrunesBaseWhenWorkspaceDirDeleted covers the entry fallback for
// finding a workspace's base: with the workspace directory deleted outside
// schmux there is no .git file to follow, so the repo entry's bare_path must
// locate the base and prune the stale registration.
func TestDispose_PrunesBaseWhenWorkspaceDirDeleted(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)
	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	entry := testRepoWithBarePath(t, "test", repoDir)
	seedRepos(t, st, []state.Repo{entry})
	ctx := context.Background()

	ws, err := m.GetOrCreate(ctx, repoDir, "feature-x")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatalf("remove workspace dir: %v", err)
	}

	if err := m.Dispose(ctx, ws.ID); err != nil {
		t.Fatalf("Dispose failed: %v", err)
	}

	basePath := filepath.Join(cfg.WorktreeBasePath, entry.BarePath)
	list := runGitOut(t, basePath, "worktree", "list", "--porcelain")
	for _, line := range strings.Split(list, "\n") {
		if strings.HasSuffix(line, filepath.Base(ws.Path)) {
			t.Errorf("stale worktree registration survived dispose: %q", line)
		}
	}
}

func TestCreateFromWorkspace_UsesLocalSourceBranch(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	statePath := filepath.Join(t.TempDir(), "state.json")
	st := state.New(statePath, nil)
	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = t.TempDir()
	cfg.WorktreeBasePath = t.TempDir()
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})
	ctx := context.Background()

	source, err := m.GetOrCreate(ctx, repoDir, "feature/local-source")
	if err != nil {
		t.Fatalf("GetOrCreate source failed: %v", err)
	}
	writeFile(t, source.Path, "local-only.txt", "source tip")
	runGit(t, source.Path, "add", ".")
	runGit(t, source.Path, "commit", "-m", "local-only source commit")
	sourceHead := runGitOut(t, source.Path, "rev-parse", "HEAD")

	child, err := m.CreateFromWorkspace(ctx, source.ID, "feature/local-child")
	if err != nil {
		t.Fatalf("CreateFromWorkspace failed: %v", err)
	}
	childHead := runGitOut(t, child.Path, "rev-parse", "HEAD")

	if childHead != sourceHead {
		t.Fatalf("child HEAD = %s, want source HEAD %s", childHead, sourceHead)
	}
}

// TestDispose_KeepsBranchPushedToRemote verifies that disposing a workspace
// keeps the local branch if it exists on the remote.
func TestDispose_KeepsBranchPushedToRemote(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)

	// Create test repo with a feature branch
	repoDir := gitTestWorkTree(t)
	gitTestBranch(t, repoDir, "feature-pushed")

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})
	ctx := context.Background()

	// Create workspace on the feature branch
	ws, err := m.GetOrCreate(ctx, repoDir, "feature-pushed")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	// Find the bare clone path
	worktreeBasePath, err := m.findWorktreeBaseForWorkspace(*ws)
	if err != nil {
		t.Fatalf("findWorktreeBaseForWorkspace failed: %v", err)
	}

	// Fetch to ensure remote refs are up to date — the source repo has
	// "feature-pushed" so the bare clone's origin should track it
	fetchCmd := exec.Command("git", "fetch", "origin")
	fetchCmd.Dir = worktreeBasePath
	if output, fetchErr := fetchCmd.CombinedOutput(); fetchErr != nil {
		t.Fatalf("git fetch failed: %v: %s", fetchErr, output)
	}

	// Verify remote branch exists
	remoteBranchExists, err := m.gitRemoteBranchExists(ctx, worktreeBasePath, "feature-pushed")
	if err != nil {
		t.Fatalf("gitRemoteBranchExists failed: %v", err)
	}
	if !remoteBranchExists {
		t.Fatal("remote branch should exist after fetch")
	}

	// Dispose the workspace
	if err := m.Dispose(context.Background(), ws.ID); err != nil {
		t.Fatalf("Dispose failed: %v", err)
	}

	// Verify the local branch was NOT deleted (it exists on remote)
	if !m.localBranchExists(ctx, worktreeBasePath, "feature-pushed") {
		t.Error("local branch should be kept after dispose when pushed to remote")
	}
}

func TestGetOrCreate_LocalRepo(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	configPath := filepath.Join(tmpDir, "config.json")
	cfg := config.CreateDefault(configPath)
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	ctx := context.Background()

	// Create a local repo via GetOrCreate
	w, err := m.GetOrCreate(ctx, "local:testproject", "main")
	if err != nil {
		t.Fatalf("GetOrCreate() unexpected error: %v", err)
	}

	// Verify workspace ID
	if w.ID != "testproject-001" {
		t.Errorf("GetOrCreate() ID = %v, want %v", w.ID, "testproject-001")
	}

	// Verify directory exists
	if _, err := os.Stat(w.Path); os.IsNotExist(err) {
		t.Errorf("GetOrCreate() directory does not exist: %s", w.Path)
	}

	// Verify it's a valid git repository
	gitDir := filepath.Join(w.Path, ".git")
	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		t.Error("GetOrCreate() .git directory does not exist")
	}
}

// mockStateStore wraps a state.Store and can simulate failures.
type mockStateStore struct {
	state    *state.State
	failSave bool
}

func (m *mockStateStore) GetWorkspaces() []state.Workspace {
	return m.state.GetWorkspaces()
}

func (m *mockStateStore) GetWorkspace(id string) (state.Workspace, bool) {
	return m.state.GetWorkspace(id)
}

func (m *mockStateStore) FindWorkspaceByRepoBranch(repo, branch string) (state.Workspace, bool) {
	return m.state.FindWorkspaceByRepoBranch(repo, branch)
}

func (m *mockStateStore) AddWorkspace(w state.Workspace) error {
	return m.state.AddWorkspace(w)
}

func (m *mockStateStore) UpdateWorkspace(w state.Workspace) error {
	return m.state.UpdateWorkspace(w)
}

func (m *mockStateStore) RemoveWorkspace(id string) error {
	return m.state.RemoveWorkspace(id)
}

func (m *mockStateStore) GetPreviews() []state.WorkspacePreview {
	return m.state.GetPreviews()
}

func (m *mockStateStore) GetWorkspacePreviews(workspaceID string) []state.WorkspacePreview {
	return m.state.GetWorkspacePreviews(workspaceID)
}

func (m *mockStateStore) GetPreview(id string) (state.WorkspacePreview, bool) {
	return m.state.GetPreview(id)
}

func (m *mockStateStore) FindPreview(workspaceID, targetHost string, targetPort int) (state.WorkspacePreview, bool) {
	return m.state.FindPreview(workspaceID, targetHost, targetPort)
}

func (m *mockStateStore) UpsertPreview(preview state.WorkspacePreview) error {
	return m.state.UpsertPreview(preview)
}

func (m *mockStateStore) RemovePreview(id string) error {
	return m.state.RemovePreview(id)
}

func (m *mockStateStore) RemoveWorkspacePreviews(workspaceID string) int {
	return m.state.RemoveWorkspacePreviews(workspaceID)
}

func (m *mockStateStore) UpdateOverlayManifest(workspaceID string, manifest map[string]string) {
	m.state.UpdateOverlayManifest(workspaceID, manifest)
}

func (m *mockStateStore) UpdateOverlayManifestEntry(workspaceID, relPath, hash string) {
	m.state.UpdateOverlayManifestEntry(workspaceID, relPath, hash)
}

func (m *mockStateStore) GetRepos() []state.Repo {
	return m.state.GetRepos()
}

func (m *mockStateStore) GetRepo(name string) (state.Repo, bool) {
	return m.state.GetRepo(name)
}

func (m *mockStateStore) GetRepoByURL(url string) (state.Repo, bool) {
	return m.state.GetRepoByURL(url)
}

func (m *mockStateStore) AddRepo(r state.Repo) error {
	return m.state.AddRepo(r)
}

func (m *mockStateStore) UpdateRepo(r state.Repo) error {
	return m.state.UpdateRepo(r)
}

func (m *mockStateStore) RemoveRepo(name string) error {
	return m.state.RemoveRepo(name)
}

func (m *mockStateStore) GetSessions() []state.Session {
	return m.state.GetSessions()
}

func (m *mockStateStore) GetSession(id string) (state.Session, bool) {
	return m.state.GetSession(id)
}

func (m *mockStateStore) AddSession(s state.Session) error {
	return m.state.AddSession(s)
}

func (m *mockStateStore) UpdateSession(s state.Session) error {
	return m.state.UpdateSession(s)
}

func (m *mockStateStore) UpdateSessionFunc(id string, fn func(sess *state.Session)) bool {
	return m.state.UpdateSessionFunc(id, fn)
}

func (m *mockStateStore) RemoveSession(id string) error {
	return m.state.RemoveSession(id)
}

func (m *mockStateStore) UpdateSessionLastOutput(sessionID string, t time.Time) {
	m.state.UpdateSessionLastOutput(sessionID, t)
}

func (m *mockStateStore) UpdateSessionLastSignal(sessionID string, t time.Time) {
	m.state.UpdateSessionLastSignal(sessionID, t)
}

func (m *mockStateStore) UpdateSessionXtermTitle(sessionID, title string) bool {
	return m.state.UpdateSessionXtermTitle(sessionID, title)
}

func (m *mockStateStore) IncrementNudgeSeq(sessionID string) uint64 {
	return m.state.IncrementNudgeSeq(sessionID)
}

func (m *mockStateStore) GetNudgeSeq(sessionID string) uint64 {
	return m.state.GetNudgeSeq(sessionID)
}

func (m *mockStateStore) UpdateSessionNudge(sessionID, nudge string) error {
	return m.state.UpdateSessionNudge(sessionID, nudge)
}

func (m *mockStateStore) ClearSessionNudge(sessionID string) bool {
	return m.state.ClearSessionNudge(sessionID)
}

func (m *mockStateStore) UpdateSessionResumeID(sessionID, resumeID string) bool {
	return m.state.UpdateSessionResumeID(sessionID, resumeID)
}

func (m *mockStateStore) GetNeedsRestart() bool {
	return m.state.GetNeedsRestart()
}

func (m *mockStateStore) SetNeedsRestart(needsRestart bool) error {
	return m.state.SetNeedsRestart(needsRestart)
}

func (m *mockStateStore) GetPullRequests() []contracts.PullRequest  { return nil }
func (m *mockStateStore) SetPullRequests(_ []contracts.PullRequest) {}

func (m *mockStateStore) GetDashboardSXStatus() *state.DashboardSXStatus  { return nil }
func (m *mockStateStore) SetDashboardSXStatus(_ *state.DashboardSXStatus) {}

// Tab methods
func (m *mockStateStore) GetWorkspaceTabs(workspaceID string) []state.Tab {
	return m.state.GetWorkspaceTabs(workspaceID)
}
func (m *mockStateStore) GetWorkspaceResolveConflicts(workspaceID string) []state.ResolveConflict {
	return m.state.GetWorkspaceResolveConflicts(workspaceID)
}
func (m *mockStateStore) GetResolveConflict(workspaceID, hash string) (state.ResolveConflict, bool) {
	return m.state.GetResolveConflict(workspaceID, hash)
}
func (m *mockStateStore) UpsertResolveConflict(workspaceID string, conflict state.ResolveConflict) error {
	return m.state.UpsertResolveConflict(workspaceID, conflict)
}
func (m *mockStateStore) RemoveResolveConflict(workspaceID, hash string) error {
	return m.state.RemoveResolveConflict(workspaceID, hash)
}
func (m *mockStateStore) AddTab(workspaceID string, tab state.Tab) error {
	return m.state.AddTab(workspaceID, tab)
}
func (m *mockStateStore) RemoveTab(workspaceID, tabID string) error {
	return m.state.RemoveTab(workspaceID, tabID)
}

func (m *mockStateStore) Save() error {
	if m.failSave {
		return fmt.Errorf("mock state save failure")
	}
	return m.state.Save()
}

func (m *mockStateStore) SaveBatched() {
	if m.failSave {
		return
	}
	m.state.SaveBatched()
}

func (m *mockStateStore) FlushPending() {
	m.state.FlushPending()
}

// TestCreateCleanupOnStateSaveFailure verifies that workspace directory is cleaned up
// when clone succeeds but state.Save() fails.
func TestCreateCleanupOnStateSaveFailure(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	workspaceBaseDir := filepath.Join(tmpDir, "workspaces")
	reposDir := filepath.Join(tmpDir, "repos")
	if err := os.MkdirAll(workspaceBaseDir, 0755); err != nil {
		t.Fatalf("failed to create workspace base dir: %v", err)
	}

	// Create a real test repo
	repoDir := gitTestWorkTree(t)

	// Create a minimal config
	cfg := &config.Config{}
	cfg.WorkspacePath = workspaceBaseDir
	cfg.WorktreeBasePath = reposDir
	// Create a mock state store that will fail on Save
	st := state.New("", nil)
	mockSt := &mockStateStore{state: st, failSave: true}

	mgr := New(cfg, mockSt, repo.New(cfg, mockSt, nil), "", testLogger())
	seedRepos(t, mockSt, []state.Repo{
		testRepoWithBarePath(t, "test-repo", repoDir),
	})

	ctx := context.Background()

	// Attempt to create a workspace - should fail during state.Save
	_, err := mgr.create(ctx, repoDir, "main", "")
	if err == nil {
		t.Fatal("expected error from create, got nil")
	}

	// Verify the workspace directory was cleaned up
	entries, err := os.ReadDir(workspaceBaseDir)
	if err != nil {
		t.Fatalf("failed to read workspace base dir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("expected workspace directory to be cleaned up, found %d entries", len(entries))
		for _, e := range entries {
			t.Errorf("  - %s", e.Name())
		}
	}
}

// TestCreateNoCleanupOnSuccess verifies that workspace directory is NOT cleaned up
// when creation succeeds.
func TestCreateNoCleanupOnSuccess(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	// Create a real git repo to clone
	repoDir := gitTestWorkTree(t)

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	workspaceBaseDir := filepath.Join(tmpDir, "workspaces")
	if err := os.MkdirAll(workspaceBaseDir, 0755); err != nil {
		t.Fatalf("failed to create workspace base dir: %v", err)
	}

	// Create a minimal config
	cfg := &config.Config{}
	cfg.WorkspacePath = workspaceBaseDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	// Create a mock state store that will succeed
	st := state.New(statePath, nil)
	mockSt := &mockStateStore{state: st, failSave: false}

	mgr := New(cfg, mockSt, repo.New(cfg, mockSt, nil), statePath, testLogger())
	seedRepos(t, mockSt, []state.Repo{
		testRepoWithBarePath(t, "test-repo", repoDir),
	})

	ctx := context.Background()

	// Create a workspace - should succeed
	w, err := mgr.create(ctx, repoDir, "main", "")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}

	// Verify the workspace directory still exists
	if _, err := os.Stat(w.Path); os.IsNotExist(err) {
		t.Errorf("workspace directory was cleaned up on success, path: %s", w.Path)
	}
}

func TestLoadRepoConfig(t *testing.T) {
	t.Parallel()
	t.Run("returns nil when directory does not exist", func(t *testing.T) {
		tmpDir := t.TempDir()
		nonExistentPath := filepath.Join(tmpDir, "nonexistent")
		cfg, err := LoadRepoConfig(nonExistentPath)
		if err != nil {
			t.Errorf("LoadRepoConfig() returned error for non-existent path: %v", err)
		}
		if cfg != nil {
			t.Errorf("LoadRepoConfig() returned non-nil config for non-existent path")
		}
	})

	t.Run("returns nil when .schmux directory does not exist", func(t *testing.T) {
		tmpDir := t.TempDir()
		cfg, err := LoadRepoConfig(tmpDir)
		if err != nil {
			t.Errorf("LoadRepoConfig() returned error: %v", err)
		}
		if cfg != nil {
			t.Errorf("LoadRepoConfig() returned non-nil config when no .schmux dir")
		}
	})

	t.Run("returns nil when config.json does not exist", func(t *testing.T) {
		tmpDir := t.TempDir()
		schmuxDir := filepath.Join(tmpDir, ".schmux")
		if err := os.Mkdir(schmuxDir, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		cfg, err := LoadRepoConfig(tmpDir)
		if err != nil {
			t.Errorf("LoadRepoConfig() returned error for missing config.json: %v", err)
		}
		if cfg != nil {
			t.Errorf("LoadRepoConfig() returned non-nil config for missing config.json")
		}
	})

	t.Run("returns error for invalid JSON", func(t *testing.T) {
		tmpDir := t.TempDir()
		schmuxDir := filepath.Join(tmpDir, ".schmux")
		if err := os.Mkdir(schmuxDir, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		configPath := filepath.Join(schmuxDir, "config.json")
		if err := os.WriteFile(configPath, []byte("{invalid json}"), 0644); err != nil {
			t.Fatalf("failed to write config.json: %v", err)
		}
		cfg, err := LoadRepoConfig(tmpDir)
		if err == nil {
			t.Error("LoadRepoConfig() returned nil error for invalid JSON")
		}
		if cfg != nil {
			t.Errorf("LoadRepoConfig() returned non-nil config for invalid JSON")
		}
	})

	t.Run("parses valid config.json", func(t *testing.T) {
		tmpDir := t.TempDir()
		schmuxDir := filepath.Join(tmpDir, ".schmux")
		if err := os.Mkdir(schmuxDir, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		configPath := filepath.Join(schmuxDir, "config.json")
		configContent := `{
  "quick_launch": [
    {
      "name": "test command",
      "target": "claude",
      "prompt": "test prompt"
    }
  ]
}`
		if err := os.WriteFile(configPath, []byte(configContent), 0644); err != nil {
			t.Fatalf("failed to write config.json: %v", err)
		}
		cfg, err := LoadRepoConfig(tmpDir)
		if err != nil {
			t.Errorf("LoadRepoConfig() returned error: %v", err)
		}
		if cfg == nil {
			t.Fatal("LoadRepoConfig() returned nil config for valid JSON")
		}
		if len(cfg.QuickLaunch) != 1 {
			t.Errorf("LoadRepoConfig() returned %d quicklaunch items, want 1", len(cfg.QuickLaunch))
		}
		if cfg.QuickLaunch[0].Name != "test command" {
			t.Errorf("LoadRepoConfig() returned name %s, want 'test command'", cfg.QuickLaunch[0].Name)
		}
	})

	t.Run("returns empty quicklaunch for config with no quick_launch", func(t *testing.T) {
		tmpDir := t.TempDir()
		schmuxDir := filepath.Join(tmpDir, ".schmux")
		if err := os.Mkdir(schmuxDir, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		configPath := filepath.Join(schmuxDir, "config.json")
		if err := os.WriteFile(configPath, []byte(`{}`), 0644); err != nil {
			t.Fatalf("failed to write config.json: %v", err)
		}
		cfg, err := LoadRepoConfig(tmpDir)
		if err != nil {
			t.Errorf("LoadRepoConfig() returned error: %v", err)
		}
		if cfg == nil {
			t.Fatal("LoadRepoConfig() returned nil config")
		}
		if len(cfg.QuickLaunch) != 0 {
			t.Errorf("LoadRepoConfig() returned %d quicklaunch items, want 0", len(cfg.QuickLaunch))
		}
	})
}

func TestRefreshWorkspaceConfig(t *testing.T) {
	t.Parallel()
	t.Run("caches config per workspace without merging", func(t *testing.T) {
		tmpDir := t.TempDir()
		statePath := filepath.Join(tmpDir, "state.json")
		configPath := filepath.Join(tmpDir, "config.json")

		cfg := config.CreateDefault(configPath)
		cfg.WorkspacePath = tmpDir
		st := state.New(statePath, nil)

		mgr := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

		ws1 := state.Workspace{
			ID:     "repo-001",
			Repo:   "http://example.com/repo",
			Branch: "main",
			Path:   filepath.Join(tmpDir, "repo-001"),
		}
		ws2 := state.Workspace{
			ID:     "repo-002",
			Repo:   "http://example.com/repo",
			Branch: "feature",
			Path:   filepath.Join(tmpDir, "repo-002"),
		}

		schmuxDir1 := filepath.Join(ws1.Path, ".schmux")
		if err := os.MkdirAll(schmuxDir1, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		configPath1 := filepath.Join(schmuxDir1, "config.json")
		configContent1 := `{"quick_launch": [{"name": "command1", "command": "echo one"}]}`
		if err := os.WriteFile(configPath1, []byte(configContent1), 0644); err != nil {
			t.Fatalf("failed to write config.json: %v", err)
		}

		schmuxDir2 := filepath.Join(ws2.Path, ".schmux")
		if err := os.MkdirAll(schmuxDir2, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		configPath2 := filepath.Join(schmuxDir2, "config.json")
		configContent2 := `{"quick_launch": [{"name": "command2", "command": "echo two"}]}`
		if err := os.WriteFile(configPath2, []byte(configContent2), 0644); err != nil {
			t.Fatalf("failed to write config.json: %v", err)
		}

		mgr.RefreshWorkspaceConfig(ws1)
		mgr.RefreshWorkspaceConfig(ws2)

		cfg1 := mgr.GetWorkspaceConfig(ws1.ID)
		if cfg1 == nil || len(cfg1.QuickLaunch) != 1 || cfg1.QuickLaunch[0].Name != "command1" {
			t.Fatalf("expected workspace config for ws1 with command1")
		}
		cfg2 := mgr.GetWorkspaceConfig(ws2.ID)
		if cfg2 == nil || len(cfg2.QuickLaunch) != 1 || cfg2.QuickLaunch[0].Name != "command2" {
			t.Fatalf("expected workspace config for ws2 with command2")
		}
	})

	t.Run("clears cache when config is removed", func(t *testing.T) {
		tmpDir := t.TempDir()
		statePath := filepath.Join(tmpDir, "state.json")
		configPath := filepath.Join(tmpDir, "config.json")

		cfg := config.CreateDefault(configPath)
		cfg.WorkspacePath = tmpDir
		st := state.New(statePath, nil)

		mgr := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

		ws := state.Workspace{
			ID:     "repo-001",
			Repo:   "http://example.com/repo",
			Branch: "main",
			Path:   filepath.Join(tmpDir, "repo-001"),
		}

		schmuxDir := filepath.Join(ws.Path, ".schmux")
		if err := os.MkdirAll(schmuxDir, 0755); err != nil {
			t.Fatalf("failed to create .schmux dir: %v", err)
		}
		configPath1 := filepath.Join(schmuxDir, "config.json")
		configContent1 := `{"quick_launch": [{"name": "command1", "command": "echo one"}]}`
		if err := os.WriteFile(configPath1, []byte(configContent1), 0644); err != nil {
			t.Fatalf("failed to write config.json: %v", err)
		}

		mgr.RefreshWorkspaceConfig(ws)
		if mgr.GetWorkspaceConfig(ws.ID) == nil {
			t.Fatalf("expected workspace config to be cached")
		}

		if err := os.Remove(configPath1); err != nil {
			t.Fatalf("failed to remove config.json: %v", err)
		}

		mgr.RefreshWorkspaceConfig(ws)
		if mgr.GetWorkspaceConfig(ws.ID) != nil {
			t.Fatalf("expected workspace config to be cleared after removal")
		}
	})
}

func TestMarkWorkspaceDisposing(t *testing.T) {
	cfg := &config.Config{}
	cfg.WorkspacePath = t.TempDir()
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := state.New(statePath, nil)
	mgr := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	st.AddWorkspace(state.Workspace{
		ID:     "ws-1",
		Repo:   "https://example.com/repo.git",
		Branch: "main",
		Path:   t.TempDir(),
		Status: state.WorkspaceStatusRunning,
	})

	prevStatus, err := mgr.MarkWorkspaceDisposing("ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if prevStatus != state.WorkspaceStatusRunning {
		t.Errorf("expected previous status 'running', got %q", prevStatus)
	}

	w, found := st.GetWorkspace("ws-1")
	if !found {
		t.Fatal("workspace not found")
	}
	if w.Status != state.WorkspaceStatusDisposing {
		t.Errorf("expected disposing, got %q", w.Status)
	}
}

func TestMarkWorkspaceDisposingIdempotent(t *testing.T) {
	cfg := &config.Config{}
	cfg.WorkspacePath = t.TempDir()
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := state.New(statePath, nil)
	mgr := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	st.AddWorkspace(state.Workspace{
		ID:     "ws-1",
		Repo:   "https://example.com/repo.git",
		Branch: "main",
		Path:   t.TempDir(),
		Status: state.WorkspaceStatusDisposing,
	})

	prevStatus, err := mgr.MarkWorkspaceDisposing("ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if prevStatus != state.WorkspaceStatusDisposing {
		t.Errorf("expected disposing (idempotent), got %q", prevStatus)
	}
}

func TestMarkWorkspaceDisposingNotFound(t *testing.T) {
	cfg := &config.Config{}
	cfg.WorkspacePath = t.TempDir()
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := state.New(statePath, nil)
	mgr := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	_, err := mgr.MarkWorkspaceDisposing("nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent workspace")
	}
}

func TestCreateLocalRepo_RejectsDuplicateName(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	statePath := filepath.Join(tmpDir, "state.json")

	cfg := config.CreateDefault(configPath)
	cfg.WorkspacePath = filepath.Join(tmpDir, "workspaces")
	cfg.Save()

	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		{Name: "myrepo", URL: "https://github.com/user/myrepo.git", BarePath: "myrepo.git"},
	})

	_, err := m.CreateLocalRepo(context.Background(), "myrepo", "main")
	if err == nil {
		t.Fatal("expected error for duplicate repo name")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error should mention name already exists, got: %v", err)
	}
}

// TestCreateLocalRepo_TakenName proves a taken name is rejected before any
// directory is made: no workspace directory, no workspace, no repo entry.
func TestCreateLocalRepo_TakenName(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	statePath := filepath.Join(tmpDir, "state.json")
	workspacesDir := filepath.Join(tmpDir, "workspaces")

	cfg := config.CreateDefault(configPath)
	cfg.WorkspacePath = workspacesDir
	cfg.Save()

	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		{Name: "myrepo", URL: "local:myrepo", BarePath: "myrepo.git"},
	})

	if _, err := m.CreateLocalRepo(context.Background(), "myrepo", "main"); err == nil {
		t.Fatal("expected error for a taken repo name")
	}

	// No directory was made for the rejected workspace.
	entries, err := os.ReadDir(workspacesDir)
	if err == nil && len(entries) != 0 {
		t.Errorf("workspaces dir has %d entries, want 0", len(entries))
	}

	// No workspace was stored.
	if got := st.GetWorkspaces(); len(got) != 0 {
		t.Errorf("stored workspaces = %d, want 0", len(got))
	}

	// No repo entry was added.
	if got := m.repos.List(); len(got) != 1 {
		t.Errorf("stored repos = %d, want 1", len(got))
	}
}

func TestCreateLocalRepo_DottedNameConfigAndTmux(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	statePath := filepath.Join(tmpDir, "state.json")

	cfg := config.CreateDefault(configPath)
	cfg.WorkspacePath = filepath.Join(tmpDir, "workspaces")
	cfg.Save()

	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	w, err := m.CreateLocalRepo(context.Background(), "lordbalto.games", "main")
	if err != nil {
		t.Fatalf("CreateLocalRepo: %v", err)
	}
	if w.ID != "lordbalto-games-001" {
		t.Errorf("workspace ID = %q, want %q", w.ID, "lordbalto-games-001")
	}

	repo, found := m.repos.Get("lordbalto-games")
	if !found {
		t.Fatalf("no repo named %q; repos: %+v", "lordbalto-games", m.repos.List())
	}
	if repo.URL != "local:lordbalto-games" {
		t.Errorf("repo URL = %q, want %q", repo.URL, "local:lordbalto-games")
	}
	if repo.BarePath != "lordbalto-games.git" {
		t.Errorf("repo bare path = %q, want %q", repo.BarePath, "lordbalto-games.git")
	}

	// A session ID is the workspace ID plus a short suffix, and it becomes the
	// tmux session name — it must pass tmux's own validation.
	sessionID := w.ID + "-d0659c47"
	if err := tmux.ValidateSessionName(sessionID); err != nil {
		t.Errorf("session name %q rejected by tmux: %v", sessionID, err)
	}
}

func TestCreateLocalRepo_DottedNameCollidesWithExisting(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	statePath := filepath.Join(tmpDir, "state.json")

	cfg := config.CreateDefault(configPath)
	cfg.WorkspacePath = filepath.Join(tmpDir, "workspaces")
	cfg.Save()

	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		{Name: "my-proj", URL: "https://github.com/user/my-proj.git", BarePath: "my-proj.git"},
	})

	_, err := m.CreateLocalRepo(context.Background(), "my.proj", "main")
	if err == nil {
		t.Fatal("expected error for duplicate repo name")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error should mention name already exists, got: %v", err)
	}
}

// TestDispose_WorktreeRemovalCleansBookkeeping verifies that disposing a
// worktree-backed workspace removes the directory AND cleans up git's
// worktree bookkeeping via prune.
func TestDispose_WorktreeRemovalCleansBookkeeping(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)

	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})
	ctx := context.Background()

	// Create a worktree-backed workspace with some files
	ws, err := m.GetOrCreate(ctx, repoDir, "feature-bookkeeping")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	// Add files so the worktree has content to remove
	writeFile(t, ws.Path, "large1.txt", strings.Repeat("data", 1000))
	writeFile(t, ws.Path, "large2.txt", strings.Repeat("more", 1000))
	runGit(t, ws.Path, "add", ".")
	runGit(t, ws.Path, "commit", "-m", "add files")

	// Verify it's actually a worktree (not a full clone)
	gitPath := filepath.Join(ws.Path, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		t.Fatalf("cannot stat .git: %v", err)
	}
	if info.IsDir() {
		t.Fatal("expected .git to be a file (worktree), not a directory")
	}

	// Find the bare clone to check worktree bookkeeping
	worktreeBasePath, err := m.findWorktreeBaseForWorkspace(*ws)
	if err != nil {
		t.Fatalf("findWorktreeBaseForWorkspace failed: %v", err)
	}

	// Verify worktree is registered before dispose
	cmd := exec.Command("git", "worktree", "list", "--porcelain")
	cmd.Dir = worktreeBasePath
	beforeOutput, err := cmd.Output()
	if err != nil {
		t.Fatalf("git worktree list failed: %v", err)
	}
	if !strings.Contains(string(beforeOutput), ws.Path) {
		t.Fatal("worktree should be listed before dispose")
	}

	// Dispose the workspace
	if err := m.Dispose(ctx, ws.ID); err != nil {
		t.Fatalf("Dispose failed: %v", err)
	}

	// Directory must be gone
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Error("workspace directory should be deleted after dispose")
	}

	// Worktree bookkeeping must be cleaned up (prune removes stale entries)
	cmd = exec.Command("git", "worktree", "list", "--porcelain")
	cmd.Dir = worktreeBasePath
	afterOutput, err := cmd.Output()
	if err != nil {
		t.Fatalf("git worktree list failed after dispose: %v", err)
	}
	if strings.Contains(string(afterOutput), ws.Path) {
		t.Error("worktree should not be listed after dispose (prune should have cleaned it)")
	}
}

// TestDispose_PartiallyDeletedWorktree verifies that a workspace left in a
// partially-deleted state (simulating an interrupted git worktree remove)
// can still be disposed successfully on retry.
func TestDispose_PartiallyDeletedWorktree(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)

	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})
	ctx := context.Background()

	// Create worktree-backed workspace with multiple files
	ws, err := m.GetOrCreate(ctx, repoDir, "feature-partial")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	writeFile(t, ws.Path, "keep.txt", "this stays")
	writeFile(t, ws.Path, "gone1.txt", "deleted")
	writeFile(t, ws.Path, "gone2.txt", "also deleted")
	writeFile(t, ws.Path, "gone3.txt", "also also deleted")
	runGit(t, ws.Path, "add", ".")
	runGit(t, ws.Path, "commit", "-m", "add files")

	// Simulate partial worktree removal: delete some tracked files
	// This is what happens when git worktree remove is killed mid-operation
	os.Remove(filepath.Join(ws.Path, "gone1.txt"))
	os.Remove(filepath.Join(ws.Path, "gone2.txt"))
	os.Remove(filepath.Join(ws.Path, "gone3.txt"))

	// Verify git sees dirty state (the precondition that used to block retry)
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = ws.Path
	statusOut, _ := cmd.Output()
	if !strings.Contains(string(statusOut), " D ") {
		t.Fatalf("expected deleted files in git status, got: %s", statusOut)
	}

	// Dispose should succeed despite the dirty (deletion-only) state
	if err := m.Dispose(ctx, ws.ID); err != nil {
		t.Fatalf("Dispose failed on partially-deleted worktree: %v", err)
	}

	// Directory must be gone
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Error("workspace directory should be deleted after dispose")
	}

	// State must be cleaned up
	_, found := st.GetWorkspace(ws.ID)
	if found {
		t.Error("workspace should be removed from state after dispose")
	}
}

// TestDispose_CancelledContextStillRemovesDirectory verifies that os.RemoveAll
// (which doesn't use the context) succeeds even if the context is already
// cancelled, unlike the old git worktree remove approach.
func TestDispose_CancelledContextStillRemovesDirectory(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)

	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{
		testRepoWithBarePath(t, "test", repoDir),
	})

	// Create worktree-backed workspace
	ws, err := m.GetOrCreate(context.Background(), repoDir, "feature-timeout")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	writeFile(t, ws.Path, "data.txt", strings.Repeat("x", 10000))
	runGit(t, ws.Path, "add", ".")
	runGit(t, ws.Path, "commit", "-m", "add data")

	// Force-dispose with an already-cancelled context.
	// os.RemoveAll doesn't respect context, so directory deletion should work.
	// Only the git worktree prune (metadata cleanup) might be skipped.
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	err = m.DisposeForce(ctx, ws.ID)
	if err != nil {
		t.Fatalf("DisposeForce with cancelled context failed: %v", err)
	}

	// Directory must be gone despite cancelled context
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Error("workspace directory should be deleted even with cancelled context")
	}
}

// TestUpdateAllVCSStatus_PollsLeftoverRecyclable verifies that a leftover
// record whose status is still "recyclable" is polled for git status like any
// other workspace — the status constant is gone, so nothing skips it.
func TestUpdateAllVCSStatus_PollsLeftoverRecyclable(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	recyclablePath := filepath.Join(tmpDir, "recyclable-001")
	os.MkdirAll(recyclablePath, 0755)
	exec.Command("git", "init", "-q", recyclablePath).Run()
	if err := os.WriteFile(filepath.Join(recyclablePath, "untracked.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	st.AddWorkspace(state.Workspace{
		ID:     "recyclable-001",
		Repo:   "test",
		Branch: "main",
		Path:   recyclablePath,
		Status: "recyclable",
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.UpdateAllVCSStatus(ctx)

	w, _ := st.GetWorkspace("recyclable-001")
	if !w.Dirty {
		t.Errorf("Dirty = %v, want true for a leftover recyclable workspace with an untracked file (status %q)", w.Dirty, w.Status)
	}
}

func TestUpdateAllVCSStatus_SkipsDisposing(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	disposingPath := filepath.Join(tmpDir, "disposing-001")
	os.MkdirAll(disposingPath, 0755)
	exec.Command("git", "init", "-q", disposingPath).Run()

	st.AddWorkspace(state.Workspace{
		ID:     "disposing-001",
		Repo:   "test",
		Branch: "main",
		Path:   disposingPath,
		Status: state.WorkspaceStatusDisposing,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m.UpdateAllVCSStatus(ctx)

	w, _ := st.GetWorkspace("disposing-001")
	if w.Status != state.WorkspaceStatusDisposing {
		t.Errorf("status changed to %q during polling, expected disposing", w.Status)
	}
}

func TestPrepareLocksOutVCSStatus(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	st.AddWorkspace(state.Workspace{
		ID:     "preparing-001",
		Repo:   "test",
		Branch: "main",
		Path:   filepath.Join(tmpDir, "preparing-001"),
		VCS:    "sapling",
		Status: state.WorkspaceStatusRunning,
	})

	prepareLocked := make(chan struct{})
	releasePrepare := make(chan struct{})
	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() { close(releasePrepare) })
	}
	defer release()

	m.SetOnLockChangeFn(func(workspaceID string, locked bool) {
		if workspaceID == "preparing-001" && locked {
			close(prepareLocked)
			<-releasePrepare
		}
	})

	prepareDone := make(chan error, 1)
	go func() {
		prepareDone <- m.prepare(context.Background(), "preparing-001", "main")
	}()

	select {
	case <-prepareLocked:
	case <-time.After(5 * time.Second):
		t.Fatal("prepare did not acquire the workspace lock")
	}

	if _, err := m.UpdateVCSStatus(context.Background(), "preparing-001"); !errors.Is(err, ErrWorkspaceLocked) {
		t.Fatalf("UpdateVCSStatus() error = %v, want ErrWorkspaceLocked", err)
	}

	release()
	select {
	case err := <-prepareDone:
		if err != nil {
			t.Fatalf("prepare() error = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("prepare did not finish after releasing the workspace lock callback")
	}
}

func TestUpdateVCSStatus_DoesNotOverwriteStatusChange(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir

	// Create a real git repo so git status commands succeed
	wsPath := filepath.Join(tmpDir, "ws-001")
	exec.Command("git", "init", "-q", wsPath).Run()
	exec.Command("git", "-C", wsPath, "commit", "--allow-empty", "-m", "init").Run()

	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	st.AddWorkspace(state.Workspace{
		ID:     "ws-001",
		Repo:   wsPath,
		Branch: "main",
		Path:   wsPath,
		Status: state.WorkspaceStatusRunning,
	})

	// Simulate: git status update reads workspace (status="running")
	updated, err := m.UpdateVCSStatus(context.Background(), "ws-001")
	if err != nil {
		t.Fatalf("UpdateVCSStatus() failed: %v", err)
	}
	if updated == nil {
		t.Fatal("UpdateVCSStatus() returned nil")
	}

	// The workspace status should still be "running" — not blank or changed
	w, _ := st.GetWorkspace("ws-001")
	if w.Status != state.WorkspaceStatusRunning {
		t.Errorf("status = %q after UpdateVCSStatus, want %q", w.Status, state.WorkspaceStatusRunning)
	}

	// Now simulate the race: mark the workspace disposing (as
	// disposal.Service.DisposeAll does), then verify that a subsequent
	// UpdateVCSStatus preserves it.
	w.Status = state.WorkspaceStatusDisposing
	st.UpdateWorkspace(w)

	// UpdateVCSStatus should re-read the workspace and preserve the status
	updated2, err := m.UpdateVCSStatus(context.Background(), "ws-001")
	if err != nil {
		t.Fatalf("UpdateVCSStatus() after status change failed: %v", err)
	}
	if updated2 == nil {
		t.Fatal("UpdateVCSStatus() returned nil after status change")
	}

	w2, _ := st.GetWorkspace("ws-001")
	if w2.Status != state.WorkspaceStatusDisposing {
		t.Errorf("status = %q after concurrent status change + UpdateVCSStatus, want %q",
			w2.Status, state.WorkspaceStatusDisposing)
	}
}

func TestUpdateVCSStatus_PreservesAllNonVCSFields(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir

	wsPath := filepath.Join(tmpDir, "ws-001")
	exec.Command("git", "init", "-q", wsPath).Run()
	exec.Command("git", "-C", wsPath, "commit", "--allow-empty", "-m", "init").Run()

	conflictBranch := "review"
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	st.AddWorkspace(state.Workspace{
		ID:               "ws-001",
		Repo:             wsPath,
		Branch:           "main",
		Path:             wsPath,
		Status:           state.WorkspaceStatusDisposing,
		IntentShared:     true,
		Backburner:       true,
		ConflictOnBranch: &conflictBranch,
		OverlayManifest:  map[string]string{"a.json": "abc123"},
	})

	_, err := m.UpdateVCSStatus(context.Background(), "ws-001")
	if err != nil {
		t.Fatalf("UpdateVCSStatus() failed: %v", err)
	}

	w, _ := st.GetWorkspace("ws-001")
	if w.Status != state.WorkspaceStatusDisposing {
		t.Errorf("Status = %q, want %q", w.Status, state.WorkspaceStatusDisposing)
	}
	if !w.IntentShared {
		t.Error("IntentShared was clobbered to false")
	}
	if !w.Backburner {
		t.Error("Backburner was clobbered to false")
	}
	if w.ConflictOnBranch == nil || *w.ConflictOnBranch != "review" {
		t.Errorf("ConflictOnBranch was clobbered, got %v", w.ConflictOnBranch)
	}
	if w.OverlayManifest == nil || w.OverlayManifest["a.json"] != "abc123" {
		t.Errorf("OverlayManifest was clobbered, got %v", w.OverlayManifest)
	}
}

func TestUpdateVCSStatus_WorkspaceRemovedDuringUpdate(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Workspace exists in state but has no git repo — gitStatusWithRound will
	// return zeros, but the workspace is still looked up for the re-read.
	st.AddWorkspace(state.Workspace{
		ID:     "ephemeral-001",
		Repo:   "test",
		Branch: "main",
		Path:   filepath.Join(tmpDir, "nonexistent"),
		Status: state.WorkspaceStatusRunning,
	})

	// Remove from state before calling UpdateVCSStatus
	st.RemoveWorkspace("ephemeral-001")

	_, err := m.UpdateVCSStatus(context.Background(), "ephemeral-001")
	if err == nil {
		t.Fatal("expected error for removed workspace, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestUpdateVCSStatus_ConcurrentDisposalRace(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir

	wsPath := filepath.Join(tmpDir, "ws-001")
	exec.Command("git", "init", "-q", wsPath).Run()
	exec.Command("git", "-C", wsPath, "commit", "--allow-empty", "-m", "init").Run()

	st := state.New(statePath, nil)
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	st.AddWorkspace(state.Workspace{
		ID:     "ws-001",
		Repo:   wsPath,
		Branch: "main",
		Path:   wsPath,
		Status: state.WorkspaceStatusRunning,
	})

	// Run UpdateVCSStatus and a simulated disposal concurrently many times.
	// Under -race this catches data races; without -race it verifies that the
	// final status is always "disposing" (the disposal's write wins because
	// UpdateVCSStatus re-reads before writing).
	for i := 0; i < 20; i++ {
		// Reset to running
		w, _ := st.GetWorkspace("ws-001")
		w.Status = state.WorkspaceStatusRunning
		st.UpdateWorkspace(w)

		var wg sync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()
			m.UpdateVCSStatus(context.Background(), "ws-001")
		}()

		go func() {
			defer wg.Done()
			// Simulate disposal: mark disposing (as disposal.Service.DisposeAll does)
			w, _ := st.GetWorkspace("ws-001")
			w.Status = state.WorkspaceStatusDisposing
			st.UpdateWorkspace(w)
		}()

		wg.Wait()

		final, _ := st.GetWorkspace("ws-001")
		if final.Status != state.WorkspaceStatusDisposing {
			t.Errorf("iteration %d: status = %q, want %q (disposal was overwritten)",
				i, final.Status, state.WorkspaceStatusDisposing)
		}
	}
}

func TestSetOwnerFlightAndOwnedWorkspace(t *testing.T) {
	cfg := &config.Config{}
	cfg.WorkspacePath = t.TempDir()
	statePath := filepath.Join(t.TempDir(), "state.json")
	st := state.New(statePath, nil)
	mgr := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	for _, id := range []string{"ws-1", "ws-2"} {
		st.AddWorkspace(state.Workspace{ID: id, Repo: "https://example.com/repo.git", Branch: "main", Path: t.TempDir(), Status: state.WorkspaceStatusRunning})
	}

	if err := mgr.SetOwnerFlight("ws-2", "fl-abc"); err != nil {
		t.Fatal(err)
	}
	got, ok := mgr.OwnedWorkspace("fl-abc")
	if !ok || got.ID != "ws-2" {
		t.Fatalf("OwnedWorkspace(fl-abc) = %+v, %v", got, ok)
	}
	if _, ok := mgr.OwnedWorkspace("fl-other"); ok {
		t.Error("another flight found a workspace")
	}
	reloaded, err := state.Load(statePath, nil)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := reloaded.GetWorkspace("ws-2"); w.OwnerFlightID != "fl-abc" {
		t.Errorf("owner not saved: %+v", w)
	}
	if err := mgr.SetOwnerFlight("ws-missing", "fl-abc"); err == nil || !strings.Contains(err.Error(), "workspace not found") {
		t.Errorf("SetOwnerFlight(missing) error = %v", err)
	}
}

// newRemnantTestManager builds a manager over a real git repo, with workspaces
// under <tmp>/workspaces so tests can change that directory's permissions.
func newRemnantTestManager(t *testing.T) (*Manager, state.StateStore, string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	st := state.New(statePath, nil)
	repoDir := gitTestWorkTree(t)

	cfg := &config.Config{}
	cfg.WorkspacePath = filepath.Join(tmpDir, "workspaces")
	cfg.WorktreeBasePath = filepath.Join(tmpDir, "repos")
	if err := os.MkdirAll(cfg.WorkspacePath, 0755); err != nil {
		t.Fatal(err)
	}
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())
	seedRepos(t, st, []state.Repo{testRepoWithBarePath(t, "test", repoDir)})
	return m, st, repoDir, cfg.WorkspacePath
}

// worktreeListed reports whether git's worktree list in base still names a
// worktree whose directory is called name.
func worktreeListed(t *testing.T, base, name string) bool {
	t.Helper()
	for _, line := range strings.Split(runGitOut(t, base, "worktree", "list", "--porcelain"), "\n") {
		if strings.HasPrefix(line, "worktree ") && filepath.Base(strings.TrimPrefix(line, "worktree ")) == name {
			return true
		}
	}
	return false
}

func remnantsOf(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + remnantMarker + "*")
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func plantDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "keep.txt", "planted")
}

func assertPlanted(t *testing.T, dir string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, "keep.txt"))
	if err != nil || string(got) != "planted" {
		t.Errorf("planted file = %q, %v; want \"planted\"", got, err)
	}
}

func TestGetOrCreate_RefusesExistingWorkspacePath(t *testing.T) {
	t.Parallel()
	m, st, repoDir, workspacesDir := newRemnantTestManager(t)
	target := filepath.Join(workspacesDir, "test-001")
	plantDir(t, target)

	_, err := m.GetOrCreate(context.Background(), repoDir, "refused-branch")
	if err == nil || !strings.Contains(err.Error(), "workspace path already exists: "+target) {
		t.Fatalf("err = %v, want workspace path already exists: %s", err, target)
	}
	assertPlanted(t, target)
	if got := st.GetWorkspaces(); len(got) != 0 {
		t.Errorf("stored workspaces = %d, want 0", len(got))
	}
}

func TestCreateFromWorkspace_RefusesExistingWorkspacePath(t *testing.T) {
	t.Parallel()
	m, _, repoDir, workspacesDir := newRemnantTestManager(t)
	ctx := context.Background()
	source, err := m.GetOrCreate(ctx, repoDir, "source-branch")
	if err != nil {
		t.Fatalf("GetOrCreate source failed: %v", err)
	}
	target := filepath.Join(workspacesDir, "test-002")
	plantDir(t, target)

	_, err = m.CreateFromWorkspace(ctx, source.ID, "feature-from-ws")
	if err == nil || !strings.Contains(err.Error(), "workspace path already exists: "+target) {
		t.Fatalf("err = %v, want workspace path already exists: %s", err, target)
	}
	assertPlanted(t, target)
	if out := runGitOut(t, source.Path, "branch", "--list", "feature-from-ws"); strings.TrimSpace(out) != "" {
		t.Errorf("branch feature-from-ws was created: %q", out)
	}
}

func TestCreateLocalRepo_RefusesExistingWorkspacePath(t *testing.T) {
	t.Parallel()
	m, _, _, workspacesDir := newRemnantTestManager(t)
	target := filepath.Join(workspacesDir, "localproj-001")
	plantDir(t, target)

	_, err := m.CreateLocalRepo(context.Background(), "localproj", "main")
	if err == nil || !strings.Contains(err.Error(), "workspace path already exists: "+target) {
		t.Fatalf("err = %v, want workspace path already exists: %s", err, target)
	}
	assertPlanted(t, target)
}

func TestDispose_DeleteFails_LeavesRemnantAndReleasesBranch(t *testing.T) {
	t.Parallel()
	m, st, repoDir, _ := newRemnantTestManager(t)
	ctx := context.Background()
	const branch = "special/branch-name"
	ws, err := m.GetOrCreate(ctx, repoDir, branch)
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}
	base, err := m.findWorktreeBaseForWorkspace(*ws)
	if err != nil {
		t.Fatal(err)
	}

	// A read-only subfolder makes the delete fail partway.
	locked := filepath.Join(ws.Path, "locked")
	plantDir(t, locked)
	if err := os.Chmod(locked, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, r := range remnantsOf(t, ws.Path) {
			os.Chmod(filepath.Join(r, "locked"), 0755)
		}
	})

	if err := m.DisposeForce(ctx, ws.ID); err != nil {
		t.Fatalf("DisposeForce() = %v, want nil", err)
	}
	if _, err := os.Stat(ws.Path); !os.IsNotExist(err) {
		t.Errorf("workspace path still exists, stat err = %v", err)
	}
	remnants := remnantsOf(t, ws.Path)
	if len(remnants) != 1 {
		t.Fatalf("remnants = %v, want exactly one", remnants)
	}
	assertPlanted(t, filepath.Join(remnants[0], "locked"))
	if _, err := os.Lstat(filepath.Join(remnants[0], ".git")); !os.IsNotExist(err) {
		t.Errorf("remnant still has .git, lstat err = %v", err)
	}
	if _, found := st.GetWorkspace(ws.ID); found {
		t.Error("workspace still in state")
	}
	if worktreeListed(t, base, filepath.Base(ws.Path)) {
		t.Error("git still lists the disposed worktree")
	}

	again, err := m.GetOrCreate(ctx, repoDir, branch)
	if err != nil {
		t.Fatalf("GetOrCreate after dispose failed: %v", err)
	}
	if again.ID != ws.ID || again.Branch != branch {
		t.Errorf("new workspace = %s on %s, want %s on %s", again.ID, again.Branch, ws.ID, branch)
	}
}

func TestDispose_RenameFails_KeepsWorkspace(t *testing.T) {
	t.Parallel()
	m, st, repoDir, workspacesDir := newRemnantTestManager(t)
	ctx := context.Background()
	ws, err := m.GetOrCreate(ctx, repoDir, "rename-fails")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	if err := os.Chmod(workspacesDir, 0555); err != nil {
		t.Fatal(err)
	}
	err = m.DisposeForce(ctx, ws.ID)
	os.Chmod(workspacesDir, 0755)

	if err == nil {
		t.Fatal("DisposeForce() = nil, want an error")
	}
	if _, found := st.GetWorkspace(ws.ID); !found {
		t.Error("workspace removed from state")
	}
	if _, err := os.Stat(filepath.Join(ws.Path, ".git")); err != nil {
		t.Errorf("workspace .git gone: %v", err)
	}
	if r := remnantsOf(t, ws.Path); len(r) != 0 {
		t.Errorf("remnants = %v, want none", r)
	}
}

func TestDispose_UnreadableRoot_ReportsRealError(t *testing.T) {
	t.Parallel()
	m, _, repoDir, workspacesDir := newRemnantTestManager(t)
	ctx := context.Background()
	ws, err := m.GetOrCreate(ctx, repoDir, "unreadable-root")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}

	if err := os.Chmod(workspacesDir, 0); err != nil {
		t.Fatal(err)
	}
	err = m.DisposeForce(ctx, ws.ID)
	os.Chmod(workspacesDir, 0755)

	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("DisposeForce() = %v, want a permission denied error", err)
	}
}

func TestMoveToRemnant_SamePathTwice(t *testing.T) {
	t.Parallel()
	m := New(&config.Config{}, state.New(filepath.Join(t.TempDir(), "state.json"), nil), nil, "", testLogger())
	path := filepath.Join(t.TempDir(), "ws-001")

	plantDir(t, path)
	first, err := m.moveToRemnant(path)
	if err != nil {
		t.Fatalf("first moveToRemnant() = %v", err)
	}
	plantDir(t, path)
	second, err := m.moveToRemnant(path)
	if err != nil {
		t.Fatalf("second moveToRemnant() = %v", err)
	}
	if first == second {
		t.Fatalf("both moves returned %s", first)
	}
	assertPlanted(t, first)
	assertPlanted(t, second)
}

func TestDispose_ZombieWorktree_ReleasesBranch(t *testing.T) {
	t.Parallel()
	m, _, repoDir, _ := newRemnantTestManager(t)
	ctx := context.Background()
	ws, err := m.GetOrCreate(ctx, repoDir, "special/zombie-branch")
	if err != nil {
		t.Fatalf("GetOrCreate failed: %v", err)
	}
	base, err := m.findWorktreeBaseForWorkspace(*ws)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws.Path, ".git")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, ws.Path, "keep.txt", "planted")

	if err := m.Dispose(ctx, ws.ID); err != nil {
		t.Fatalf("Dispose() = %v, want nil", err)
	}
	if worktreeListed(t, base, filepath.Base(ws.Path)) {
		t.Error("git still lists the zombie worktree")
	}
	remnants := remnantsOf(t, ws.Path)
	if len(remnants) != 1 {
		t.Fatalf("remnants = %v, want exactly one", remnants)
	}
	assertPlanted(t, remnants[0])
}
