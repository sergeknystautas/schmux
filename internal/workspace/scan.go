package workspace

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sergeknystautas/schmux/internal/state"
)

// Scan scans the workspace directory and reconciles state with filesystem.
// Returns what was added, updated, and removed.
func (m *Manager) Scan() (ScanResult, error) {
	m.logger.Info("scanning directory", "path", m.config.GetWorkspacePath())

	result := ScanResult{
		Added:   []state.Workspace{},
		Updated: []WorkspaceChange{},
		Removed: []state.Workspace{},
	}

	workspaceBasePath := m.config.GetWorkspacePath()

	// Step 1: Scan filesystem for git repos
	type fsRepoInfo struct {
		path   string
		branch string
		repo   string
	}

	fsRepos := make(map[string]fsRepoInfo)

	entries, err := os.ReadDir(workspaceBasePath)
	if err != nil && !os.IsNotExist(err) {
		return ScanResult{}, fmt.Errorf("failed to read workspace directory: %w", err)
	}

	for _, entry := range entries {
		// Remnants left by dispose may still hold a full clone's .git; they
		// are never workspaces.
		if !entry.IsDir() || strings.Contains(entry.Name(), remnantMarker) {
			continue
		}

		dirPath := filepath.Join(workspaceBasePath, entry.Name())
		gitDir := filepath.Join(dirPath, ".git")

		// Check if it's a git repo
		if _, err := os.Stat(gitDir); err != nil {
			continue
		}

		// Get current branch
		branch, err := m.gitGetCurrentBranch(dirPath)
		if err != nil {
			m.logger.Warn("failed to get branch", "path", dirPath, "err", err)
			continue
		}

		// Get remote URL
		repoURL, err := m.gitGetRemoteURL(dirPath)
		if err != nil {
			m.logger.Warn("failed to get remote URL", "path", dirPath, "err", err)
			continue
		}

		// Only include repos that are in our config
		if _, found := m.findRepoByURL(repoURL); !found {
			m.logger.Debug("skipping unconfigured repo", "url", repoURL)
			continue
		}

		fsRepos[entry.Name()] = fsRepoInfo{
			path:   dirPath,
			branch: branch,
			repo:   repoURL,
		}
	}

	// Step 2: Validate existing workspaces and check for updates
	existingWorkspaces := m.state.GetWorkspaces()
	for _, ws := range existingWorkspaces {
		// Skip non-git workspaces - scan uses git commands for branch/URL detection
		if !IsGitVCS(ws.VCS) {
			continue
		}

		// Check if workspace has active sessions - skip these
		hasActiveSessions := false
		for _, s := range m.state.GetSessions() {
			if s.WorkspaceID == ws.ID {
				hasActiveSessions = true
				break
			}
		}
		if hasActiveSessions {
			continue
		}

		// Get directory name from path
		dirName := filepath.Base(ws.Path)

		fsInfo, foundInFS := fsRepos[dirName]
		if !foundInFS {
			// local: repos have no origin remote, so they can never appear in
			// fsRepos (the remote-URL probe fails) — removing them here would
			// delete a healthy workspace. They also stay "local:" mid-way
			// through the GitHub connect flow; never remove them.
			if strings.HasPrefix(ws.Repo, "local:") {
				continue
			}
			// Workspace no longer exists or is not a git repo - remove it
			m.state.RemoveWorkspace(ws.ID)
			result.Removed = append(result.Removed, ws)
			m.logger.Info("removed workspace", "id", ws.ID)
			continue
		}

		// Check if branch or repo changed
		if fsInfo.branch != ws.Branch || fsInfo.repo != ws.Repo {
			// The write holds repoLock and repeats the entry lookup: a repo
			// removed since step 1 must not gain a workspace.
			lock := m.repoLock(fsInfo.repo)
			lock.Lock()
			if _, found := m.findRepoByURL(fsInfo.repo); found {
				oldWS := ws // Capture old state before modifying
				ws.Branch = fsInfo.branch
				ws.Repo = fsInfo.repo
				m.state.UpdateWorkspace(ws)
				result.Updated = append(result.Updated, WorkspaceChange{
					Old: oldWS,
					New: ws,
				})
				m.logger.Info("updated workspace", "id", ws.ID, "branch", ws.Branch, "repo", ws.Repo)
			}
			lock.Unlock()
		}

		// Remove from fsRepos so we know it's been processed
		delete(fsRepos, dirName)
	}

	// Step 3: Add new workspaces that we found but weren't in state
	for dirName, fsInfo := range fsRepos {
		// Create a workspace ID from the directory name
		workspaceID := dirName

		// Check if this workspace ID already exists (shouldn't happen but be safe)
		if _, exists := m.state.GetWorkspace(workspaceID); exists {
			continue
		}

		newWS := state.Workspace{
			ID:     workspaceID,
			Repo:   fsInfo.repo,
			Branch: fsInfo.branch,
			Path:   fsInfo.path,
		}
		// The add holds repoLock and repeats the entry lookup: a repo removed
		// since step 1 must not gain a workspace.
		lock := m.repoLock(fsInfo.repo)
		lock.Lock()
		if _, found := m.findRepoByURL(fsInfo.repo); !found {
			lock.Unlock()
			m.logger.Debug("skipping directory of removed repo", "id", workspaceID, "url", fsInfo.repo)
			continue
		}
		err := m.AddWorkspaceWithTabs(newWS)
		lock.Unlock()
		if err != nil {
			m.logger.Warn("failed to add workspace", "id", newWS.ID, "err", err)
			continue
		}
		result.Added = append(result.Added, newWS)
		m.logger.Info("added workspace", "id", newWS.ID, "repo", newWS.Repo, "branch", newWS.Branch)
	}

	// Step 4: Save state if anything changed
	if len(result.Updated) > 0 || len(result.Removed) > 0 {
		if err := m.state.Save(); err != nil {
			return ScanResult{}, fmt.Errorf("failed to save state: %w", err)
		}
	}

	m.logger.Info("scan complete", "added", len(result.Added), "updated", len(result.Updated), "removed", len(result.Removed))
	return result, nil
}

// gitGetCurrentBranch returns the current branch name of a git repository.
func (m *Manager) gitGetCurrentBranch(dir string) (string, error) {
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git rev-parse failed: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

// gitGetRemoteURL returns the origin remote URL of a git repository.
func (m *Manager) gitGetRemoteURL(dir string) (string, error) {
	cmd := exec.Command("git", "config", "--get", "remote.origin.url")
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git config remote.origin.url failed: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}
