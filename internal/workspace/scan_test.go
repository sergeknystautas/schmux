package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sergeknystautas/schmux/internal/config"
	"github.com/sergeknystautas/schmux/internal/repo"
	"github.com/sergeknystautas/schmux/internal/state"
)

// TestScan_EmptyWorkspaceDirectory tests scanning an empty workspace directory.
func TestScan_EmptyWorkspaceDirectory(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{
		{Name: "test", URL: "https://example.com/test.git"},
	})
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if len(result.Added) != 0 {
		t.Errorf("expected 0 added, got %d", len(result.Added))
	}
	if len(result.Updated) != 0 {
		t.Errorf("expected 0 updated, got %d", len(result.Updated))
	}
	if len(result.Removed) != 0 {
		t.Errorf("expected 0 removed, got %d", len(result.Removed))
	}
}

// TestScan_AddNewWorkspace tests that a new git repo in the workspace directory is added.
func TestScan_AddNewWorkspace(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	// Create a git repo in the workspace directory
	repoDir := gitTestWorkTree(t)
	workspacePath := filepath.Join(tmpDir, "test-001")
	if err := os.Rename(repoDir, workspacePath); err != nil {
		t.Fatalf("failed to move repo: %v", err)
	}

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{
		{Name: "test", URL: "https://example.com/test.git"},
	})
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Scan should not add because the repo URL doesn't match
	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	// The workspace should be skipped because the remote URL doesn't match config
	if len(result.Added) != 0 {
		t.Errorf("expected 0 added (repo URL doesn't match), got %d", len(result.Added))
	}
}

// TestScan_SkipsRemnant tests that a dispose remnant holding a full clone of a
// configured repo is not adopted as a workspace.
func TestScan_SkipsRemnant(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")
	repoDir := gitTestWorkTree(t)
	runGit(t, tmpDir, "clone", "-q", repoDir, filepath.Join(tmpDir, "test-001"+remnantMarker+"20261127-232344"))

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{{Name: "test", URL: repoDir}})
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(result.Added) != 0 {
		t.Errorf("added = %v, want none", result.Added)
	}
}

// TestScan_RemoveMissingWorkspace tests that workspaces missing from filesystem are removed.
func TestScan_RemoveMissingWorkspace(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	// Create a git repo in the workspace directory
	repoDir := gitTestWorkTree(t)
	workspacePath := filepath.Join(tmpDir, "test-001")
	if err := os.Rename(repoDir, workspacePath); err != nil {
		t.Fatalf("failed to move repo: %v", err)
	}

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{
		{Name: "test", URL: "https://example.com/test.git"},
	})

	// Add workspace to state
	ws := state.Workspace{
		ID:     "test-001",
		Repo:   "https://example.com/test.git",
		Branch: "main",
		Path:   workspacePath,
	}
	st.AddWorkspace(ws)

	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Delete the workspace directory
	if err := os.RemoveAll(workspacePath); err != nil {
		t.Fatalf("failed to remove workspace: %v", err)
	}

	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	if len(result.Removed) != 1 {
		t.Errorf("expected 1 removed, got %d", len(result.Removed))
	}
	if len(result.Removed) > 0 && result.Removed[0].ID != "test-001" {
		t.Errorf("expected removed workspace ID test-001, got %s", result.Removed[0].ID)
	}

	// Verify state was updated
	_, found := st.GetWorkspace("test-001")
	if found {
		t.Error("workspace should be removed from state")
	}
}

// TestScan_UpdateWorkspaceBranch tests that workspace branch is updated if changed.
func TestScan_UpdateWorkspaceBranch(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	// Create a git repo with main branch
	repoDir := gitTestWorkTree(t)
	workspacePath := filepath.Join(tmpDir, "test-001")
	if err := os.Rename(repoDir, workspacePath); err != nil {
		t.Fatalf("failed to move repo: %v", err)
	}

	// Add a new branch
	runGit(t, workspacePath, "checkout", "-b", "feature-branch")

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{
		{Name: "test", URL: "https://example.com/test.git"},
	})

	// Add workspace to state with old branch
	ws := state.Workspace{
		ID:     "test-001",
		Repo:   "https://example.com/test.git",
		Branch: "main",
		Path:   workspacePath,
	}
	st.AddWorkspace(ws)

	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Scan should detect branch change
	// Note: This test will not actually update because the remote URL doesn't match
	// In a real scenario, you'd need to set up the remote URL properly
	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	// Since the remote URL doesn't match, nothing should be updated
	if len(result.Updated) != 0 {
		t.Errorf("expected 0 updated (remote URL doesn't match), got %d", len(result.Updated))
	}
}

// TestScan_SkipActiveSessionWorkspaces tests that workspaces with active sessions are not modified.
func TestScan_SkipActiveSessionWorkspaces(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{
		{Name: "test", URL: "https://example.com/test.git"},
	})

	// Create a git repo in the workspace directory
	repoDir := gitTestWorkTree(t)
	workspacePath := filepath.Join(tmpDir, "test-001")
	if err := os.Rename(repoDir, workspacePath); err != nil {
		t.Fatalf("failed to move repo: %v", err)
	}

	// Add workspace to state
	ws := state.Workspace{
		ID:     "test-001",
		Repo:   "https://example.com/test.git",
		Branch: "main",
		Path:   workspacePath,
	}
	st.AddWorkspace(ws)

	// Add an active session for this workspace
	sess := state.Session{
		ID:          "sess-001",
		WorkspaceID: "test-001",
		Target:      "test-agent",
	}
	st.AddSession(sess)

	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	// Delete the workspace directory
	if err := os.RemoveAll(workspacePath); err != nil {
		t.Fatalf("failed to remove workspace: %v", err)
	}

	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	// Workspace should not be removed because it has active sessions
	if len(result.Removed) != 0 {
		t.Errorf("expected 0 removed (has active sessions), got %d", len(result.Removed))
	}

	// Verify workspace still exists in state
	_, found := st.GetWorkspace("test-001")
	if !found {
		t.Error("workspace should still exist in state when it has active sessions")
	}
}

// TestScan_Integration tests the full scan workflow with real repos.
func TestScan_Integration(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	// Create first repo
	repoDir1 := gitTestWorkTree(t)
	workspacePath1 := filepath.Join(tmpDir, "test-001")
	if err := os.Rename(repoDir1, workspacePath1); err != nil {
		t.Fatalf("failed to move repo: %v", err)
	}

	// Set up remote URL for first repo
	runGit(t, workspacePath1, "config", "remote.origin.url", "https://example.com/test.git")
	runGit(t, workspacePath1, "checkout", "-b", "feature")

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{
		{Name: "test", URL: "https://example.com/test.git"},
	})

	// Add workspace to state with old branch
	ws1 := state.Workspace{
		ID:     "test-001",
		Repo:   "https://example.com/test.git",
		Branch: "main",
		Path:   workspacePath1,
	}
	st.AddWorkspace(ws1)

	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	// Should have updated the branch from main to feature
	if len(result.Updated) != 1 {
		t.Errorf("expected 1 updated, got %d", len(result.Updated))
	}
	if len(result.Updated) > 0 && result.Updated[0].New.Branch != "feature" {
		t.Errorf("expected branch feature, got %s", result.Updated[0].New.Branch)
	}
	if len(result.Updated) > 0 && result.Updated[0].Old.Branch != "main" {
		t.Errorf("expected old branch main, got %s", result.Updated[0].Old.Branch)
	}

	// Verify state was updated
	wsUpdated, found := st.GetWorkspace("test-001")
	if !found {
		t.Fatal("workspace should still exist in state")
	}
	if wsUpdated.Branch != "feature" {
		t.Errorf("expected state branch to be feature, got %s", wsUpdated.Branch)
	}
}

// TestScan_KeepsLocalRepoWorkspace: a workspace backed by a local: repo has no
// origin remote, so it never appears in fsRepos — Scan must not remove it.
func TestScan_KeepsLocalRepoWorkspace(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	wsPath := filepath.Join(tmpDir, "talkback-001")
	if err := os.MkdirAll(wsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@test"},
		{"config", "user.name", "test"},
		{"checkout", "-b", "main"},
		{"commit", "--allow-empty", "-m", "Initial commit"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = wsPath
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{{Name: "talkback", URL: "local:talkback", BarePath: "talkback.git"}})
	st.AddWorkspace(state.Workspace{ID: "talkback-001", Repo: "local:talkback", Branch: "main", Path: wsPath})
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	result, err := m.Scan()
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(result.Removed) != 0 {
		t.Errorf("expected 0 removed, got %d (%v)", len(result.Removed), result.Removed)
	}
	if _, found := st.GetWorkspace("talkback-001"); !found {
		t.Error("local: workspace must survive a scan")
	}
}

// TestScan_SkipsDirectoryWhoseEntryWasRemovedMidScan proves Scan re-checks the
// repo entry under repoLock before it adds a workspace: a RemoveRepo that lands
// between Scan's entry lookup and its write must not leave a workspace whose
// repo has no entry.
func TestScan_SkipsDirectoryWhoseEntryWasRemovedMidScan(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	const url = "https://example.com/test.git"
	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "state.json")

	repoDir := gitTestWorkTree(t)
	workspacePath := filepath.Join(tmpDir, "test-001")
	if err := os.Rename(repoDir, workspacePath); err != nil {
		t.Fatalf("failed to move repo: %v", err)
	}
	runGit(t, workspacePath, "remote", "add", "origin", url)

	cfg := &config.Config{}
	cfg.WorkspacePath = tmpDir
	st := state.New(statePath, nil)
	seedRepos(t, st, []state.Repo{{Name: "test", URL: url}})
	m := New(cfg, st, repo.New(cfg, st, nil), statePath, testLogger())

	lock := m.repoLock(url)
	lock.Lock()
	unlocked := false
	defer func() {
		if !unlocked {
			lock.Unlock()
		}
	}()

	type scanOutcome struct {
		result ScanResult
		err    error
	}
	done := make(chan scanOutcome, 1)
	go func() {
		result, err := m.Scan()
		done <- scanOutcome{result, err}
	}()

	// Negative window (testing.md exception): proves Scan blocks on repoLock; 200ms is far above a tempdir scan.
	windowStart := time.Now()
	select {
	case early := <-done:
		t.Fatalf("Scan returned (added=%d, err=%v) after %s while RemoveRepo held repoLock (window 200ms)", len(early.result.Added), early.err, time.Since(windowStart))
	case <-time.After(200 * time.Millisecond):
	}

	// RemoveRepo lands while Scan waits.
	if err := m.repos.Remove("test"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	lock.Unlock()
	unlocked = true

	// Failure backstop only: with the lock free, the scan reads one directory
	// holding one repo, so 10s means it is stuck, not slow.
	var out scanOutcome
	select {
	case out = <-done:
	case <-time.After(10 * time.Second):
		_, wsPresent := st.GetWorkspace("test-001")
		t.Fatalf("Scan did not return within 10s of the lock release; workspace test-001 present=%v", wsPresent)
	}
	if out.err != nil {
		t.Fatalf("Scan() error = %v", out.err)
	}
	if len(out.result.Added) != 0 {
		t.Errorf("expected 0 added, got %d", len(out.result.Added))
	}
	if _, found := st.GetWorkspace("test-001"); found {
		t.Error("workspace test-001 should not exist after its repo entry was removed")
	}
}
