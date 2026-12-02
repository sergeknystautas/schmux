# Workspaces

## What it does

Workspaces are isolated working directories on the filesystem where AI agents run. schmux creates, tracks, and manages these directories so multiple agents can work in parallel without stepping on each other.

---

## Key files

| File                                            | Purpose                                                                                                             |
| ----------------------------------------------- | ------------------------------------------------------------------------------------------------------------------- |
| `internal/workspace/manager.go`                 | Workspace lifecycle: create, dispose, locking, VCS status                                                           |
| `internal/workspace/interfaces.go`              | `WorkspaceManager` interface for testability                                                                        |
| `internal/workspace/vcs.go`                     | `VCSBackend` interface and VCS-agnostic data types                                                                  |
| `internal/workspace/vcs_git.go`                 | Git backend (worktree, bare clone, status, fetch)                                                                   |
| `internal/workspace/vcs_sapling.go`             | Sapling backend (configurable commands, `sl` observability)                                                         |
| `internal/workspace/linear_sync.go`             | Sync-from-main and sync-to-main via cherry-pick                                                                     |
| `internal/workspace/overlay.go`                 | Overlay file copying                                                                                                |
| `internal/workspace/worktree.go`                | Git worktree creation and management                                                                                |
| `internal/workspace/scan.go`                    | Workspace-root scan and reconciliation (skips dispose remnants)                                                     |
| `internal/workspace/ensure/manager.go`          | Workspace configuration setup (hooks, git exclude)                                                                  |
| `internal/disk/disk.go`                         | Portable free-space probe, byte formatting, threshold check                                                         |
| `internal/disk/disk_unix.go`                    | Darwin/Linux `Statfs` probe (`Bavail * Bsize`)                                                                      |
| `internal/disk/disk_windows.go`                 | Windows `GetDiskFreeSpaceEx` probe (`freeBytesAvailableToCaller`)                                                   |
| `internal/disk/disk_unsupported.go`             | Explicit unsupported-platform error for non-Darwin/Linux/Windows                                                    |
| `internal/repo/bare_paths.go`                   | `Manager.NormalizeBarePaths` (startup rename of non-conforming bare repo dirs) and `Manager.PopulateBarePaths`      |
| `internal/repo/relocate_bare_repo.go`           | Bare repo rename utility with worktree fixup                                                                        |
| `internal/preview/manager.go`                   | Preview proxy lifecycle for workspace web servers                                                                   |
| `internal/dashboard/preview_autodetect.go`      | Auto-detect listening ports from terminal output                                                                    |
| `internal/state/state.go`                       | `Label` and `OwnerFlightID` fields on `state.Workspace` (sapling display alias; the flight that owns the workspace) |
| `internal/api/contracts/spawn_request.go`       | `WorkspaceLabel` on `SpawnRequest` (distinct from session `Nickname`)                                               |
| `assets/dashboard/src/lib/workspace-display.ts` | `workspaceDisplayLabel(ws, computedBranch?)` helper                                                                 |
| `assets/dashboard/src/routes/SpawnPage.tsx`     | Branch-hiding + label-input + LLM-suggester short-circuit for sapling                                               |

---

## VCS Abstraction

schmux supports both git and Sapling workspaces via a `VCSBackend` strategy-object pattern. VCS-specific operations delegate to the interface while the Manager keeps all VCS-agnostic orchestration (state management, overlays, session coordination, reuse logic).

### The VCSBackend interface

Defined in `internal/workspace/vcs.go`. Two tiers:

- **Tier 1 (Lifecycle):** `EnsureRepoBase`, `CreateWorkspace`, `RemoveWorkspace`, `PruneStale`, `Fetch`, `IsBranchInUse`
- **Tier 2 (Observability):** `GetStatus`, `GetChangedFiles`, `GetDefaultBranch`, `GetCurrentBranch`, `EnsureQueryRepo`, `FetchQueryRepo`, `ListRecentBranches`, `GetBranchLog`
- **Not abstracted (Tier 3):** Linear sync, conflict resolution, commit graph, push-to-branch -- these remain git-only.

### Backend resolution

The Manager holds `backends map[string]VCSBackend` with `"git"` and `"sapling"` entries. `backendFor(repoURL)` uses `config.Repo.VCS` (defaults to `"git"`). `backendForWorkspace(workspaceID)` uses `state.Workspace.VCS` (set at creation, persisted).

### Git backend (`vcs_git.go`)

Uses git worktrees backed by a shared bare clone. `EnsureRepoBase` clones a bare repo if missing. `CreateWorkspace` does `git worktree add`. `IsBranchInUse` checks if a branch is already checked out in another worktree.

### Branching from an existing workspace

`Manager.CreateFromWorkspace` branches from the source workspace's current committed branch tip, not from uncommitted working-tree state.

- **Git worktree mode** resolves `refs/heads/<source-branch>` in the shared bare base. Because worktrees share refs, the new workspace includes the source branch's unpushed commits without requiring a push.
- **Full clone / regular git mode** does not share refs with the bare base. It falls back to `origin/<source-branch>`; the spawn UI therefore requires the source branch to be synced with origin before exposing branch creation.
- A later force-update of the source branch does not orphan or invalidate an existing child workspace. The child ref keeps the pre-rewrite commits reachable. The branches merely diverge, so a later merge or rebase can require conflict resolution.

### Sapling backend (`vcs_sapling.go`)

Uses configurable command templates for lifecycle and `sl` directly for observability. Lifecycle commands are Go `text/template` strings (defaults use `sl clone` / `rm -rf`). Environments with specialized tooling (e.g., EdenFS) override via `sapling_commands` in config. Key differences: `IsBranchInUse` always returns false, `PruneStale` is a no-op, `Fetch` runs `sl pull` per workspace.

### Sapling workspace naming

Sapling has no branch concept, so the spawn page's branch input is meaningless for sapling repos and the workspace list would otherwise collapse to opaque sequential IDs. The fix is a workspace-level optional label that is purely a display alias.

- **`Label` field on `state.Workspace` (`internal/state/state.go`)** — optional, `omitempty`. Distinct from `state.Session.Nickname` and `SpawnRequest.Nickname` (session-level) to avoid name collisions. Mirror on the workspace response and a new `WorkspaceLabel` field on `SpawnRequest`. Regenerate types with `go run ./cmd/gen-types`.
- **`Workspace.Branch` stays `""` for sapling.** The unconditional `branch == ""` rejection is relaxed at two gates (`handlers_spawn.go` and `Manager.GetOrCreate`) when the resolved repo's `VCS == "sapling"`. The substitution to `"main"` happens **only** at the `backend.CreateWorkspace` template-variable boundary — never back into persisted state. This keeps `Workspace.Branch` semantically accurate ("no branch — sapling workspace") so the display helper falls through naturally to the workspace ID.
- **`workspaceDisplayLabel(ws, computedBranch?)`** (`assets/dashboard/src/lib/workspace-display.ts`) centralizes the fallback: `label.trim() || computedBranch || ws.branch || ws.id`. The optional `computedBranch` arg lets callers that supply their own branch name (sidebar, header) compose without duplicating the chain. Applied at six render sites (`WorkspaceHeader`, `AppShell` sidebar, `HomePage` active + backburner, `RepofeedPage`, `OverlayPage`).
- **Spawn page hides branch UI when `isSapling` and shows a label input** with a prospective workspace ID as placeholder. Five branch elements are hidden (single-agent input, multi/advanced input, the `showBranchInput` auto-set effect, the "Create new branch from here" checkbox, the `validateForm` branch-required check) and one path short-circuits (the LLM branch suggester). `/resume` and command-target paths send `branch: ""` for sapling so the backend can substitute.
- **`workspace_label` is silently ignored in workspace-mode spawn.** Workspace-mode means "add another session to an existing workspace"; renaming at session-spawn time is a surprising side effect, so a separate endpoint would be the right home. Third-party callers passing it in workspace mode get no error and no effect.

### Architectural decisions for sapling naming

- **Why a workspace-level label, not a sapling bookmark.** Bookmarks are VCS state — they survive `sl pull`, they affect commit graph queries, they need cleanup. The label is a display alias only and is decoupled from the VCS.
- **Why `Workspace.Branch = ""` instead of substituting "main" into persisted state.** Substituting back into persisted state made every label-less sapling workspace render "main" — exactly the failure mode the spec was meant to fix. Persisting the empty string and substituting only at the backend boundary is the only place the substitution is necessary.
- **Why a `computedBranch` arg on the display helper.** Render sites that already hold a branch name pass it in, which keeps the helper composable instead of forcing those sites to reinvent the fallback chain.
- **Why the placeholder is best-effort.** The daemon arbitrates the real workspace ID; the client-side placeholder hints at it but may be off by one or two in concurrent spawns. A new endpoint just to make the placeholder authoritative is over-engineering.

---

## GetOrCreate: Workspace Reuse Tiers

`GetOrCreate` in `manager.go` finds or creates a workspace. Tiers evaluated in order; first match wins.

| Tier                      | What it matches                                                 | What it does                                                  |
| ------------------------- | --------------------------------------------------------------- | ------------------------------------------------------------- |
| **1 -- Same branch**      | Same repo + same branch, no active sessions                     | `prepare()`, re-copies overlays                               |
| **2 -- Different branch** | Same repo, any branch, status not `running`, no active sessions | Checks divergence, `prepare()` with new branch                |
| **3 -- Create**           | No match                                                        | `EnsureRepoBase`, `Fetch`, `CreateWorkspace`, overlays, state |

All tiers promote the workspace to `WorkspaceStatusRunning` on reuse. The per-repo lock (`repoLock`) protects from concurrent callers claiming the same workspace.

---

## Disposal

### Dispose means delete

Disposal removes the workspace directory and its `state.json` record. There is no keep-the-directory mode. An earlier opt-in `recycle_workspaces` flag kept both and moved the workspace status to `"recyclable"`, which forced every workspace consumer — the sidebar, VCS-status polling, overlay propagation, build monitoring, spawn branch-conflict checks — to filter that status out. It was removed on 2026-11-24 so dispose has one meaning everywhere, and the `DELETE /api/workspaces/{id}/purge`, `DELETE /api/workspaces/purge`, and `GET /api/workspaces/recyclable` endpoints went with it.

A workspace whose record predates the removal (status still `"recyclable"`) is treated as an ordinary workspace: it appears in the sidebar, is polled for git status, receives overlay propagation, counts for spawn branch conflicts, and disposes normally. A spawn can reuse one before the user acts on it — Tier 1 matches any status on the same repo and branch, Tier 2 matches any status that is not `running` — and `prepare()` then discards its uncommitted and untracked files.

Dispose clears the workspace's path, but not always its bytes. The directory is renamed aside to `<workspace id>.disposed-<YYYYMMDD-HHMMSS>` before it is deleted, so a delete that fails partway leaves a labelled remnant beside the live workspaces instead of a directory at a path the next spawn will reuse. A failed delete is never retried and a remnant is never deleted automatically — it is the user's to clean up. A worktree's `.git` file inside the remnant is renamed to `.git.disposed`, so git stops counting the remnant as holding its branch, and the base repo's worktree list is pruned afterwards. A directory that already exists at a new workspace's path makes the spawn fail instead of writing into it: `create`, `CreateLocalRepo`, and `CreateFromWorkspace` refuse it with `workspace path already exists: <path>` before any VCS work, so no create path deletes a directory it did not make.

### Dispose remnants

Two incidents set the rules. On 2026-11-27 disposing `schmux-004` deleted its `.git` file and then failed with `unlinkat .../assets/dashboard: directory not empty`; the next dispose treated the workspace as a zombie, left the non-empty directory at `~/dev/schmux-004`, removed the workspace from state, and reported success. On 2026-11-30 a spawn picked number 004 again — numbers come from state only — `git worktree add` failed with `already exists`, and the spawn's failure cleanup ran `os.RemoveAll` on the leftover directory and deleted it without notice. A failed delete is therefore never retried, and what a dispose leaves behind is a named remnant rather than a directory at a path the next spawn will reuse.

The rename target is `<parent>/<id>.disposed-<YYYYMMDD-HHMMSS>` in the workspace's own parent directory, because a rename cannot cross a volume and `~/dev` and `~/.schmux` are different ones. `moveToRemnant` never replaces an existing directory (`os.Rename` would silently replace an empty one): it takes the first free `-2`, `-3`, … suffix, because the same workspace ID can be disposed twice in one second. After the rename:

- **The delete succeeds**: nothing is left on disk.
- **The delete fails**: the daemon logs a WARN naming the remnant and continues — the workspace leaves state, dispose succeeds, and nothing is ever retried. The remnant is the user's to clean up.
- **The rename fails**: dispose returns an error, deletes nothing, and the workspace stays in state, so its number stays reserved.

Three more rules follow from git's worktree bookkeeping. **A remnant must not hold the branch.** Git refuses `git worktree add` for a branch while a registered worktree holds it, even when that worktree's directory has been renamed or has lost its `.git` file, so dispose runs `git worktree prune` against the base repo right after the rename — before the delete, so it happens whether the delete then succeeds or fails. **A remnant's `.git` file must not point at a live workspace.** After the prune, the next worktree created at `<root>/<id>` reuses the admin directory `<base>/.git/worktrees/<id>`, and the remnant's `.git` file still names it, so git commands run inside the remnant would report and change the new workspace's HEAD and index. Dispose therefore renames that file to `.git.disposed` inside the remnant. Full clones keep their `.git` directory; it belongs to the remnant alone. **A zombie has no `.git` to read**, so its base repo is found through the repo entry instead (`findWorktreeBaseForWorkspace`, `internal/workspace/worktree.go:156`).

Sapling keeps its current removal path: a sapling checkout is removed by a configured template command that takes the workspace path, so renaming it first would leave that command looking at the wrong directory.

The other half of the rule is that **no create path may delete a directory it did not make**. `create`, `CreateLocalRepo`, and `CreateFromWorkspace` each check the target path first and fail with `workspace path already exists: <path>` before any VCS work. The check sits before the failure-cleanup `defer` is armed, so that cleanup can only ever remove what the current attempt created — in `CreateFromWorkspace` it also sits before `createBranchFromRef`, so a refused create leaves no new branch behind. `POST /api/workspaces/scan` completes the picture: it adopts every directory in the workspace root that holds a `.git` and a configured origin, so it skips any directory whose name contains `.disposed-` — a full-clone remnant would otherwise come back as a workspace named `<id>.disposed-<timestamp>`.

The behaviors are pinned by Go tests in `internal/workspace/manager_test.go` and `internal/workspace/scan_test.go` (Quick gate): `TestDispose_DeleteFails_LeavesRemnantAndReleasesBranch`, `TestDispose_RenameFails_KeepsWorkspace`, `TestDispose_UnreadableRoot_ReportsRealError`, `TestDispose_ZombieWorktree_ReleasesBranch`, `TestMoveToRemnant_SamePathTwice`, `TestGetOrCreate_RefusesExistingWorkspacePath`, `TestCreateFromWorkspace_RefusesExistingWorkspacePath`, `TestCreateLocalRepo_RefusesExistingWorkspacePath`, and `TestScan_SkipsRemnant`. The user-visible zombie path is also covered at the scenario layer by `test/scenarios/dispose-zombie-nonempty.md`.

### Shared full-workspace disposal

`internal/disposal.Service.DisposeAll` is the single implementation of "destroy this workspace and everything attached to it". The dashboard's `POST /api/workspaces/{id}/dispose-all` handler and flight disposal both call it; neither keeps its own copy. In order, it:

1. deletes the remote branch first when asked (a failure aborts with nothing touched);
2. marks the workspace and every session in it as disposing and broadcasts, so the UI grays out at once;
3. disposes the sessions concurrently on independent contexts (2 minutes each);
4. disposes the workspace on an independent 5-minute context -- `DisposeForce` normally, `DisposeForcePurge` when `ForcePurge` is set;
5. removes the workspace's previews and broadcasts.

Only step 1 runs on the caller's context, so an HTTP client that disconnects cannot interrupt a disposal that has started. A caller may pass an observer that is invoked synchronously after each session, preview, workspace, and branch step; flights use it to persist each outcome as it happens. Already-absent sessions and workspaces count as cleaned (`Result.WorkspaceMissing`; the dashboard maps that back to its existing 400 "workspace not found"). With `ForcePurge`, a session that fails to dispose stops the run before the workspace is touched, and the workspace status is reverted; without it, the dashboard keeps its existing behavior of continuing past session failures. Dispose-all from the dashboard never sets `ForcePurge`.

`Service.DisposeSessions(ctx, sessionIDs, observe)` is the session loop on its own: flight dispose calls it with the session IDs the flight recorded, and `DisposeAll` calls it with the sessions it enumerates. An ID with no session in state is reported cleaned without a dispose call.

### Force purge

`Manager.DisposeForcePurge(ctx, workspaceID)` is the destructive path used by flight disposal. It runs the internal `dispose(force=true, keepLocalBranch=true)` path, so safety checks (active sessions, uncommitted changes, unpushed commits) are bypassed: the directory, workspace state, and every uncommitted file are removed — a delete that fails partway leaves a remnant beside the live workspaces instead. No branch is touched, local or remote: the `keepLocalBranch` flag skips the `cleanupLocalBranch` step that an ordinary dispose runs to reap a local branch the remote lacks. A build before 2026-11-02 deleted the recorded local branch after the purge; the first live flight dispose on that build deleted a branch the user wanted, and the step was removed.

### Flight ownership

A workspace can belong to a flight. `state.Workspace.OwnerFlightID` (`owner_flight_id`, persisted in `state.json`) names the flight that took off in it: `workspace.Manager.SetOwnerFlight` writes it and `OwnedWorkspace` reads it back through `state.FindOwnedWorkspace`. Nothing else clears it — reuse keeps the stamp, and only the removal of the workspace record removes it. Flight dispose finds its workspace by this stamp and by nothing else, because the workspace ID a flight recorded at takeoff can since name a freed and reallocated workspace. The stamp is not part of the dashboard's workspace contract, so `GET /api/workspaces` does not expose it.

### Dedicated ownership

A workspace can carry a dedicated name. `state.Workspace.Dedicated` (`dedicated`, persisted in `state.json`) names the subsystem that owns it — `client-performance`, and one `build-monitor/<repo-slug>/<workflow-slug>` name per monitored workflow. `workspace.Manager.RegisterDedicated`, `UnregisterDedicated`, and `EnsureDedicated` write the stamp and create or replace the workspace behind the name; `state.FindDedicatedWorkspace` finds it back. Like the flight stamp, only the removal of the workspace record removes the name.

A workspace carrying a dedicated name is never taken over by an ordinary spawn: `GetOrCreate`'s reuse tiers skip it, so a user spawning on the dedicated branch while the subsystem's agent is gone cannot reset the workspace. Unregistering the name leaves the workspace in place as an ordinary workspace — it never destroys the user's work. Unlike the flight stamp, the name is part of the dashboard's workspace contract, so `GET /api/sessions` exposes it as `dedicated`. See `docs/architecture.md` ("Dedicated workspaces") for the full mechanism.

The registration behind a name comes from the owning subsystem's configuration, so it is reconciled at three points: daemon start, a config save through the API, and an external edit of `config.json` that the config watcher picks up. A registration change that points a name at another repo strips the name from the old workspace, which then stays an ordinary workspace holding the user's work. Registrations live in memory only, so a daemon restart re-derives them from the config and reconciles against the names still stamped on workspaces in `state.json` — that is what `RegisteredDedicated(prefix)` is for: a consumer lists the names under its prefix and unregisters the ones its current config no longer wants.

**The name is the identity, not the workspace number.** A dedicated workspace's number is freed when it is disposed and handed to the next workspace, so a consumer must never hold a workspace ID across a disposal. It holds its agent's session ID instead, and counts the session only while that session's workspace still carries its name.

### Crash recovery

On daemon startup, workspaces stuck in `"disposing"` are retried via `DisposeForce()`. The directory is deleted and the workspace removed from state. If the directory is already gone, only the state record is removed. If it is non-empty and has no VCS metadata (a zombie), it is moved aside to a `<workspace id>.disposed-<timestamp>` remnant and left there untouched.

---

## BarePath Normalization

### The canonical rule

A repo's bare repo directory is derived from its `Name`: for git repos it is `{name}.git`, for sapling repos it is `{name}`. The `bare_path` field of a repo entry (stored in `state.json`) is always derivable.

### Why `detectExistingBarePath` was removed

The system previously tolerated non-conforming filesystem layouts, scanning the disk to discover whatever directory name happened to exist. This was an architectural violation: config and filesystem are supposed to agree. The correct response to disagreement is to fix the filesystem.

### How normalization works

`Manager.NormalizeBarePaths()` in `internal/repo/bare_paths.go` runs at daemon startup. For each git repo where `BarePath != Name + ".git"`:

1. Finds the current bare repo on disk
2. Calls `relocateBareRepo(oldPath, newPath)` to rename and fix up worktree references
3. Updates the repo entry in state, saves immediately

`Manager.PopulateBarePaths()` runs at startup and at the end of every config reload; it fills in a missing `bare_path` and corrects one that does not exist on disk.

`relocateBareRepo` (`internal/repo/relocate_bare_repo.go`) renames the directory and rewrites `gitdir:` lines in all worktree `.git` files. It resolves symlinks before string replacement and rolls back the rename if worktree fixup fails.

---

## Filesystem-Based, Not Containerized

Workspaces are working directories on your filesystem, not containers or virtualized environments.

- Workspace directories live in `~/.schmux-workspaces/` by default
- Each repository gets sequential workspace directories: `myproject-001`, `myproject-002`, etc.
- Multiple agents can work in the same workspace simultaneously
- Full access to your real files, tools, and environment
- No container startup overhead or complexity

---

## Workspace Ensure System

The `ensure` package (`internal/workspace/ensure/manager.go`) handles ensuring workspaces have the necessary schmux configuration. It is initialized once at daemon startup with a state reference and passed to the session manager and workspace manager.

### Architecture decisions

- **Ensurer is a stateful service, not a bag of functions.** It holds a `state.StateStore` reference and looks up sessions internally. Callers just say "ensure this workspace" without making decisions about what is needed.
- **Two entry points for different contexts:**
  - `ForSpawn(workspaceID, currentTarget)` — called during session spawn; includes the about-to-be-spawned target since it is not in state yet.
  - `ForWorkspace(workspaceID)` — called from daemon startup and overlay refresh; uses sessions already in state.
- **Agent hook detection lives inside ensure.** `workspaceHookTools()` scans sessions in state to determine which agents support hooks, then only sets up hooks for those tools. Non-Claude workspaces do not get Claude hooks.
- **One code path.** Spawn, overlay refresh, and daemon startup all call the same internal `ensureWorkspace()` function. Adding a new ensure step means adding it in one place.

### What ensure does

1. **Agent hooks** — Sets up tool-specific hooks (e.g., Claude hooks, lore scripts) via the detect adapter system, only for agents that support them.
2. **Tool commands** — Sets up tool-specific commands (e.g., `/commit` for OpenCode).
3. **Git exclude** — Writes `.git/info/exclude` entries for schmux-managed paths (`.schmux/hooks/`, `.schmux/events/`, etc.) so they do not appear in `git status`.

### Agent-specific signaling

Agent instructions (`SignalingInstructions`, `AgentInstructions`) stay in `ensure/manager.go` but are called from `internal/session/manager.go`. These are session-level concerns (what prompt injection to use for a specific agent), not workspace-level configuration.

---

## Workspace Locking

The workspace Manager coordinates concurrent git operations via per-workspace locking.

### Problem solved

Sync operations (`LinearSyncFromDefault`, `LinearSyncResolveConflict`) perform multi-step git sequences (fetch, rebase, commit, reset) that must run atomically. The git-watcher fires `UpdateGitStatus` on filesystem events, which can run `git fetch` mid-rebase, causing spurious failures.

### Design

All locking lives in the workspace Manager. There is no dashboard callback.

- **`lockedWorkspaces map[string]bool`** — tracks which workspaces are locked for sync operations.
- **`workspaceGates map[string]*sync.RWMutex`** — per-workspace gate that coordinates git status vs. sync operations.

### Lock semantics

- **Exclusive**: only one sync operation holds the lock per workspace at a time.
- **Fail-fast for competing syncs**: `LockWorkspace()` returns false immediately if another sync already holds the lock.
- **Waits for git status**: `LockWorkspace()` acquires a full write lock on the gate, blocking until any in-flight `UpdateGitStatus` on that workspace completes.
- **Git status bails early**: `UpdateGitStatus()` checks `IsWorkspaceLocked()` and returns `ErrWorkspaceLocked` if the workspace is locked. It also holds an RLock on the gate while running.

### Visual lockdown

Lock state is communicated via a dedicated `workspace_locked` WebSocket message type, sent in real-time (not debounced) when lock state changes. Both sync operations get the same tab lockdown in the frontend.

- The `workspace_locked` message is separate from the debounced `sessions` broadcast to avoid clobber and timing races.
- Frontend stores lock state in a separate `Record<string, WorkspaceLockState>`, not merged into the `workspaces` array.
- `ErrWorkspaceLocked` returns HTTP 409 Conflict.

### Scope

Locking covers `LinearSyncFromDefault` and `LinearSyncResolveConflict` — the two multi-step rebase flows. Single-command operations (`LinearSyncToDefault`, `PushToBranch`) are not locked but can be added later if needed.

---

## Workspace Overlays

Local-only files (`.env`, configs, secrets) that should not be in git can be automatically copied into each workspace via the overlay system.

### Storage

Overlay files are stored in `~/.schmux/overlays/<repo-name>/` where `<repo-name>` matches the name from your repos config.

Example structure:

```
~/.schmux/overlays/
├── myproject/
│   ├── .env                 # Copied to workspace root
│   └── config/
│       └── local.json      # Copied to workspace/config/local.json
```

### Behavior

- Files are copied after workspace creation, preserving directory structure
- Each file must be covered by `.gitignore` (enforced for safety)
- Use `schmux refresh-overlay <workspace-id>` to reapply overlay files to existing workspaces
- Overlay files overwrite existing workspace files

### Safety Check

The overlay system enforces that files are truly local-only by checking `.gitignore` coverage:

```bash
git check-ignore -q <path>
```

If a file is NOT matched by `.gitignore`, the copy is skipped with a warning. This prevents accidentally shadowing tracked repository files.

---

## Minimum Free Disk Space

The workspace Manager rejects new local workspace allocation when free disk space falls below a configured threshold. The check is a preflight — not a reservation — and runs before any VCS write.

### Configuration

Top-level `min_free_disk_space_mib` (integer, MiB) on the global config:

- `0` (default) disables the check — no probes happen, behavior matches pre-feature.
- Nonzero value enables the check. Negative values return HTTP 400 from the config API.
- Applies immediately through the config watcher; no daemon restart.

The dashboard control lives on the **Advanced** tab in a Storage section (compact text input with `inputMode="numeric"`, placeholder `Disabled`). The default Workspaces tab is unaffected. The control commits on blur or Enter — not while typing — to avoid debounced auto-save persisting partial values.

### What the check guards

Three local allocation paths, all before any backend invocation:

1. **`Manager.create`** — fresh workspace creation. Checks workspace directory, configured repo-base directory, then the actual base path returned by `EnsureRepoBase` (covers Sapling-discovered bases).
2. **`Manager.CreateFromWorkspace`** — branch-from-existing-workspace. Same root pair, then the actual base.
3. **`Manager.CreateLocalRepo`** — fresh local git init. Workspace directory only.

`GetOrCreateWithLabel` (workspace reuse) does **not** probe. The threshold is about allocating a new directory, not charging an existing workspace for another session.

### Architecture decisions

- **`internal/disk` owns the threshold check.** The Manager injects a probe (`availableDiskBytes func(path string) (uint64, error)`) initialized to `disk.Available`, but the threshold comparison, byte formatting, and exact error message live in `disk.EnsureAvailable`. Tests override the probe without touching the disk package; production never sees an alternate implementation.
- **Caller-available bytes, not root-reserved.** On Unix: `Bavail * Bsize`. On Windows: `freeBytesAvailableToCaller`. The threshold must reflect space the schmux process can actually use, not space reserved for root or total physically free.
- **Nearest existing ancestor.** The target workspace directory doesn't exist yet at preflight time. `Available` walks up to the first existing directory and probes that — without ever creating anything.
- **Fail closed on probe error.** A nonzero threshold that can't determine free space returns an error like `unable to check disk space for workspace directory: /path: <cause>`. Never assumes there's enough.
- **Both roots checked independently.** Workspace and repo-base directories are commonly the same volume, but the configuration allows different volumes — a low-volume base can otherwise fail mid-fetch even when the workspace volume passes.
- **Top-level config field, not nested.** Matches the placement of `workspace_path`. One value doesn't need a workspace sub-section.
- **`*int64` in `ConfigUpdateRequest`.** Pointer distinguishes "field omitted" (leave existing value) from an explicit `0` (clear). Plain `int64` cannot make that distinction.
- **`type="text"` + `inputMode="numeric"`** in the UI, not `type="number"`. Avoids native wheel/spinner mutation and prevents debounced auto-save from persisting partial values while the user is still typing.

### Error shape

Insufficient space:

```
insufficient disk space: 1.8 GiB available, 5.0 GiB required (workspace directory: /Users/example/schmux-workspaces)
```

Unprobed (fail-closed):

```
unable to check disk space for workspace directory: /path: <stat cause>
```

Both messages contain the formatted binary-unit values (`B`, `KiB`, `MiB`, `GiB`, `TiB`) and the role that failed.

### Cross-platform status

The `internal/disk` package compiles natively on Darwin, Linux, and Windows. **The native Windows daemon is still blocked separately** by `syscall.Flock` in `internal/config/secrets.go`. That is outside this feature's scope.

---

## Preview Proxy

Workspace web servers (Vite, Next.js, etc.) are automatically detected and proxied through stable per-workspace port blocks.

### How it works

1. **Terminal output scanning** detects `localhost:XXXX` patterns in session output (`internal/dashboard/preview_autodetect.go`).
2. **Process port verification** confirms the session's PID is actually listening on detected ports via `lsof` (macOS) or `ss` (Linux).
3. **Stable port allocation** — each workspace gets a fixed block of 10 ports starting from a configurable base (default 53000). Ports are deterministic and survive daemon restarts.
4. **Reverse proxy** via `httputil.ReverseProxy` with WebSocket upgrade support. No path rewriting.

### Key properties

- **Idempotent**: re-requesting preview for same `(workspace, target host, target port)` returns the same stable port.
- **Browser storage persists**: cookies and localStorage survive because the proxy port never changes for a given workspace slot.
- **Loopback-only targets**: proxy targets must resolve to `127.0.0.1`, `::1`, or `localhost`.
- **Cleanup**: previews are removed when workspaces are disposed. No idle timeout.

### Configuration

```json
{
  "network": {
    "preview_port_base": 53000,
    "preview_port_block_size": 10
  }
}
```

These are write-once: changing them after workspaces have been allocated invalidates existing port assignments.

---

## Git Status Visualization

The dashboard shows workspace git status at a glance:

- **Dirty indicator**: Uncommitted changes present
- **Branch name**: Current branch (e.g., `main`, `feature/x`) — clickable link to remote when available
- **Ahead/Behind**: Commits ahead or behind origin
- **Line changes**: Color-coded indicators showing uncommitted line additions (+N in green) and deletions (-M in red)

### Clickable Branch Links

When a branch has a remote tracking branch, the branch name in the workspace table appears as a clickable link that opens the branch in the web UI (GitHub, GitLab, Bitbucket, or generic git hosts). Supports both SSH (`git@host:user/repo`) and HTTPS URL formats, with proper URL encoding for special characters.

### Line Change Tracking

The workspace table displays uncommitted line additions and deletions calculated via `git diff --numstat HEAD`, covering both staged and unstaged modifications:

- **+N** (green): Lines added
- **-M** (red): Lines removed

---

## Diff Viewer

### Built-in Diff Viewer

View what changed in a workspace with the built-in diff viewer:

- Side-by-side git diffs
- See what agents changed across multiple workspaces
- Access via dashboard or `schmux diff` commands

### External Diff Tool Integration

Launch workspace changes in your preferred diff tool (VS Code, Kaleidoscope, or any custom tool) directly from the web dashboard.

Configure named commands in `~/.schmux/config.json` under `external_diff_commands` using template placeholders:

```json
{
  "external_diff_commands": [
    { "name": "VS Code", "command": "code --diff {old_file} {new_file}" },
    { "name": "Kaleidoscope", "command": "ksdiff {old_file} {new_file}" }
  ]
}
```

Available placeholders:

- `{old_file}`: Original file version
- `{new_file}`: Modified file version
- `{file}`: Current file (for single-file tools)

The dashboard displays a DiffDropdown UI component on workspace rows with your configured commands. Temp files are automatically cleaned up via scheduled sweeping.

---

## VS Code Integration

Launch a VS Code window directly in any workspace:

- Dashboard: "Open in VS Code" button on workspace
- CLI: `schmux code <workspace-id>`

---

## Safety Checks

schmux prevents accidental data loss:

- Cannot dispose workspaces with uncommitted changes
- Cannot dispose workspaces with unpushed commits
- Explicit confirmation required for disposal

`VCSSafetyStatus.UnpushedCommits` is the unpushed count: the commits ahead of
the default branch while the local branch does not match its remote branch,
and `0` when the branch is synced with its remote.
`workspace.Manager.UnpushedCommits(ctx, workspaceID)` refreshes the
workspace's git status and then reads that count. Flight dispose consults it
and refuses the whole dispose while the count is above zero.

---

## Git Behavior

### Branch Names

schmux supports standard git branch naming conventions:

**Valid characters:**

- Alphanumeric characters (a-z, A-Z, 0-9)
- Hyphens (-), underscores (\_), periods (.), and forward slashes (/) for hierarchical names
- Examples: `feature-branch`, `feature/subfeature`, `bugfix_123`, `release.v1.0`

**Constraints:**

- Cannot begin or end with a separator (/ - . \_)
- Cannot contain consecutive separators (//, --, \_\_, .., etc.)
- Maximum length follows git conventions (typically 256 characters)

**Automatic handling:**

- If you request a branch name that's already in use, schmux appends a unique suffix (e.g., `feature-x7k`)
- Branch names with invalid characters are rejected with a helpful error message

### Source Code Management

schmux supports two modes for creating workspace directories, configurable in **Settings > Workspace > Source Code Management**:

| Mode                       | Description                               | Branch Handling                               |
| -------------------------- | ----------------------------------------- | --------------------------------------------- |
| **Git Worktree** (default) | Efficient disk usage, shares repo history | Each branch can only be used by one workspace |
| **Git (Full Clone)**       | Independent clones                        | Multiple workspaces can use the same branch   |

### Git Worktree Mode

When using worktrees (the default):

1. **First workspace for a repo**: Creates a bare clone in `~/.schmux/repos/<repo>.git`
2. **Additional workspaces**: Uses `git worktree add` from the bare clone (instant, no network)

**Worktree constraint**: Git only allows one worktree per branch. If you request a branch that's already checked out by another worktree, schmux will automatically create a unique branch name by appending a 3-character suffix (e.g., `feature/foo-x7k`) and create it from the requested branch's tip.

```
Requested "feature/foo" is already in use by workspace "myrepo-001".
Using "feature/foo-x7k" for this workspace.
```

**Why Worktrees?**

- Disk efficient: git objects shared across all workspaces for a repo
- Fast creation: no network clone for additional workspaces
- Tool compatible: VS Code, git CLI, and agents work normally

### Git (Full Clone) Mode

When using full clones:

- Each workspace is a complete, independent git clone
- Multiple workspaces can work on the same branch
- No branch conflict restrictions
- Uses more disk space (no shared objects)

### Existing Workspaces

Regardless of mode, spawning into an existing workspace:

- Skips git operations (safe for concurrent agents)
- Reuses the directory for additional sessions

### Disposal

- Blocked if workspace has uncommitted or unpushed changes
- Uses `git worktree remove` for worktrees, `rm -rf` for full clones
- No automatic git reset — you are in control

---

## Git Workflow Sync

schmux provides bidirectional linear synchronization for clean git history without merge commits.

### Sync from Main

Brings commits from `origin/main` into your current branch via iterative cherry-pick:

- **Handles both behind and diverged states**: Works whether your branch is behind or has diverged from main
- **Conflict detection**: Aborts if conflicts are detected during cherry-pick
- **Preserves local changes**: Creates a temporary WIP commit before syncing, resets after success or abort
- **Access**: Dropdown menu on the git status indicator (behind | ahead) in workspace header
- **Disabled when**: Already caught up to main

This replaces the previous "rebase ff main" action.

### Sync to Main

Pushes your branch commits directly to main via fast-forward:

- **Validation**: Requires clean workspace state (no uncommitted changes, not behind main)
- **Fast-forward only**: No merge commits, maintains linear history
- **Two workflow styles**:
  - **On-main workflow**: Push directly when workspace is already on main branch
  - **Feature branch workflow**: Set upstream to main, sync locally after push
- **Access**: Dropdown menu on git status indicator in workspace header
- **Disabled when**: Workspace has uncommitted changes or is behind main

Both actions are available from the dashboard workspace header git status dropdown.

---

## Workspace Configuration

Workspaces can have their own configuration files that extend the global config with workspace-specific settings.

### Location

Place a `.schmux/config.json` file inside any workspace directory:

```
~/schmux-workspaces/myproject-001/
├── .schmux/
│   └── config.json    # Workspace-specific config
├── src/
└── ...
```

### Supported Settings

Currently, workspace configs support:

| Setting        | Description                                          |
| -------------- | ---------------------------------------------------- |
| `quick_launch` | Quick launch presets specific to this workspace/repo |
| `fence`        | Per-repo policy for fenced (sandboxed) sessions      |

### Quick Launch

Define quick launch presets that only appear for this repository:

```json
{
  "quick_launch": [
    {
      "name": "Run Tests",
      "command": "npm test"
    },
    {
      "name": "Fix Tests",
      "target": "claude",
      "prompt": "Run the test suite and fix any failures"
    }
  ]
}
```

#### Schema

| Field        | Type   | Description                                           |
| ------------ | ------ | ----------------------------------------------------- |
| `name`       | string | Display name (required)                               |
| `command`    | string | Shell command to run directly                         |
| `target`     | string | Run target (claude, codex, model, or user-defined)    |
| `prompt`     | string | Prompt to send to the target                          |
| `persona_id` | string | Optional behavioral persona                           |
| `fence`      | bool   | Run the session fenced (sandbox + skip approvals)     |
| `kind`       | string | `"chat"` for a conversation view; omit for a terminal |

#### Rules

- **Shell command**: Set `command` to run a shell command directly
- **AI agent**: Set `target` and `prompt` to spawn an agent with a prompt
- **Either/or**: Use `command` OR `target`+`prompt`, not both
- **Fence**: Set `fence: true` to sandbox the session. Valid on both command and agent presets. Requires the `fence` binary and a `fence_mode` other than `disabled` on the machine that launches it.
- **Chat**: Set `kind: "chat"` to open a conversation view instead of a terminal. Agent presets only, and requires the `chat_sessions` setting plus a harness with a chat mode.
- **Unavailable modes fail loudly**: a preset asking for fence or chat on a machine where it is off returns a spawn error rather than running as a plain terminal session.

#### Merge Behavior

Workspace quick launch items are merged with global quick launch items:

- Items with the same name: workspace version takes precedence
- Items with unique names: both appear in the spawn dropdown

### Fence

When a session is launched with the **Fence** sandbox (the checkbox in the spawn wizard), this block controls what that repo's fenced sessions are allowed to do. Without it, a fenced session gets only a minimal universal baseline (workspace writes, git plumbing, model-endpoint domains, generic caches) — language toolchains and other extras are opt-in per repo.

```json
{
  "fence": {
    "presets": ["golang", "tmux"],
    "allowed_domains": ["mcp.posthog.com"]
  }
}
```

#### Schema

| Field             | Type     | Description                                                                            |
| ----------------- | -------- | -------------------------------------------------------------------------------------- |
| `presets`         | string[] | Named allowance bundles to enable (see below)                                          |
| `allowed_domains` | string[] | Extra network destinations the fenced session may reach (`*.example.com` wildcards ok) |

#### Presets

| Preset         | Enables                                                                                                                                                                                                                                                   |
| -------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `sentry`       | `sentry` PATH shim (`NODE_USE_ENV_PROXY=1`, `SENTRY_CLI_NO_TELEMETRY=1`); allows `sentry.io`, `us.sentry.io`, `de.sentry.io`; macOS: write `~/Library/Caches/io.sentry` and `~/Library/Caches/SentryCrash` (Sentry Cocoa's working dir and crash reports) |
| `golang`       | Go build/staticcheck caches, `GOFLAGS=-modcacherw`, Go telemetry writes                                                                                                                                                                                   |
| `tmux`         | Unix-socket creation (needed by tools/tests that spin up tmux)                                                                                                                                                                                            |
| `docker`       | Host Docker daemon socket + `DOCKER_CONFIG` redirect + Docker Hub pull domains                                                                                                                                                                            |
| `godot-editor` | Read/write the Godot editor config dir (`~/Library/Application Support/Godot`)                                                                                                                                                                            |
| `spine`        | Read/write the Spine editor state dir (`~/Library/Application Support/Spine`)                                                                                                                                                                             |
| `chromium`     | macOS Mach lookup/register grants for `org.chromium.*` (Chromium browsers, even headless)                                                                                                                                                                 |
| `macos-gui`    | macOS Mach lookup/register `*` + the `AGXDeviceUserClient` (GPU) IOKit user client (native windowed apps)                                                                                                                                                 |
| `swift`        | `swift` PATH shim adding `--disable-sandbox` to `build`/`test`/`run` (SwiftPM's nested sandbox cannot run in fence)                                                                                                                                       |
| `vercel`       | Vercel CLI proxy-compat PATH shim (Node preload + env, in the per-session launch dir) + `vercel.com`/`api.vercel.com`                                                                                                                                     |
| `netlify`      | Read/write the Netlify CLI global config dir (`~/Library/Preferences/netlify`, rewritten on every start) + `netlify` PATH shim exporting `NODE_USE_ENV_PROXY=1` + `api.netlify.com`/`api.netlifysdk.com`/`*.netlify.app`                                  |

The npm/Yarn/Bun, pip/uv, and Playwright browser cache redirects are baseline (applied to every fenced session), not presets — they are pure env-var redirects into the workspace with no security tradeoff.

Only applies when a session is fenced; ignored otherwise. Unknown preset names are skipped with a warning in the daemon log. For the full policy model, see [Fenced Sessions](fenced-sessions.md).

### Config File Watching

The daemon monitors workspace config files and reloads them automatically:

- **On startup**: All workspace configs are loaded
- **On change**: Config is reloaded when the file's modification time changes
- **Parse errors**: Logged once per change (not spammed on every poll cycle)
- **Success**: Logged when config is successfully loaded after a change

Example log output:

```
[workspace] loaded config from /path/to/workspace/.schmux/config.json
[workspace] warning: failed to parse /path/to/workspace/.schmux/config.json: invalid character...
```

### Use Cases

- **Project-specific prompts**: "Run tests", "Build docs", "Deploy to staging"
- **Team presets**: Check workspace config into git so the whole team gets the same quick launch options
- **Repo-specific targets**: Different repos may use different agents or workflows

---

## Common Modification Patterns

- **To add a new VCS backend**: implement `VCSBackend` in a new `vcs_*.go` file, register in the Manager's `backends` map.
- **To add a new VCS operation**: add to `VCSBackend` in `vcs.go`, implement in `vcs_git.go` and `vcs_sapling.go`.
- **To add a new ensure step**: add to `ensureWorkspace()` in `internal/workspace/ensure/manager.go`. All callers pick it up automatically.
- **To add a new git exclude pattern**: add to `excludePatterns` in `internal/workspace/ensure/manager.go`.
- **To change workspace locking scope**: add `LockWorkspace`/`UnlockWorkspace` calls around the operation.
- **To add a new preview detection pattern**: update the regex in `internal/dashboard/preview_autodetect.go`.
- **To change the canonical bare path convention**: update `Manager.NormalizeBarePaths` in `internal/repo/bare_paths.go` and `CreateLocalRepo` in `internal/workspace/manager.go`.
- **To add a new workspace display site** (where the workspace label/branch/ID is shown): call `workspaceDisplayLabel(ws, computedBranch?)`. If the site already has a computed branch name, pass it as the second arg.
- **To add another branch-related UI element on the spawn page**: gate it on `!isSapling` alongside the existing five sites (single-agent input, multi/advanced input, `showBranchInput` auto-set, "Create new branch from here", `validateForm` branch-required check). LLM suggesters should also short-circuit on `isSapling`.
- **To change `Workspace.Branch` persistence for a new VCS**: relax the two `branch == ""` gates (handlers_spawn.go and `Manager.GetOrCreate`) when the resolved repo's VCS matches, and substitute the necessary template value inside the backend call. Do NOT write the substituted value back to persisted state — keep the field semantically accurate.
- **To add a new local disk guard point**: call `m.ensureDiskAvailable(role, path)` at the same point in the manager, with a human-readable role label. The threshold-zero short-circuit lives in the helper, so callers don't need their own gate.
- **To change the threshold semantics or error wording**: edit `internal/disk/disk.go` (formatting + threshold check). The manager's `ensureDiskAvailable` is a thin delegator; it does not need changes.
- **To change the dashboard control for `min_free_disk_space_mib`**: edit `assets/dashboard/src/routes/config/AdvancedTab.tsx` (the control lives there, not in `WorkspacesTab.tsx`). Local digit-only edit string, commit only on blur or Enter, empty commits `0`. Server-side validation is the authoritative backstop.
- **To give a subsystem its own workspace**: register a `DedicatedRegistration` (repo URL, branch, label) for a name of your own at daemon start and on every config change, call `EnsureDedicated` to get the workspace, start your agent in it, and track the agent's session ID — never a workspace ID. The mechanism is per-name and holds many names at once, so each subsystem picks its own prefix (`client-performance`, `build-monitor/…`) and reconciles its prefix with `RegisteredDedicated` at startup. Files: `internal/workspace/dedicated.go` (the manager calls), `internal/state/state.go` (the `Dedicated` field and `FindDedicatedWorkspace`), `internal/dashboard/handlers_sessions.go` (the `dedicated` field in the sessions payload).
- **To change the dedicated-workspace mechanism**: edit `internal/workspace/dedicated.go` and `internal/workspace/dedicated_test.go`. The behaviors worth protecting are pinned by `TestGetOrCreate_SkipsDedicatedWorkspace` (an ordinary spawn never takes a named workspace), `TestEnsureDedicated_ConcurrentCallsCreateOne` (two concurrent calls make one workspace), `TestEnsureDedicated_ReusedNumberNeverReturned` (a freed number never comes back with the name), `TestRegisterDedicated_RepoChangeRemovesName` (a repo change unstamps the old workspace), and `TestUnregisterDedicated_KeepsWorkspace` (unregistering keeps the user's files).
- **To add a new disposal mode**: add a method on `internal/workspace/manager.go` next to `Dispose`, `DisposeForce`, and `DisposeForcePurge`, all of which run the shared `dispose(ctx, workspaceID, force, keepLocalBranch)`. There is no `skipRecycling` parameter any more — dispose always clears the workspace's path.
- **To add a new create path**: call `m.ensureWorkspacePathFree(workspacePath)` right after the path is computed and before the failure-cleanup `defer` is armed. It returns `workspace path already exists: <path>` and does nothing else, so the cleanup can only ever remove what the attempt made.
- **To change the remnant name**: edit `remnantMarker` in `internal/workspace/manager.go`. `internal/workspace/scan.go` skips on the same constant, so the scan stays in sync automatically.

## Gotchas

- **Workspace locking is separate from dashboard conflict resolution UI state.** The Manager owns `lockedWorkspaces` for concurrency control; the dashboard maintains `linearSyncResolveConflictStates` for frontend display. Independent concerns.
- **`repoLock` in `LinearSyncResolveConflict` is a different lock.** Repo-level mutex for serializing concurrent resolve-conflict calls. Different purpose from workspace lock.
- **Git-watcher behavior is unchanged by locking.** It still fires events and calls `UpdateGitStatus`. The lock makes `UpdateGitStatus` bail early.
- **Preview port config is write-once.** Changing `preview_port_base` or `preview_port_block_size` after allocation invalidates existing preview URLs.
- **Overlay safety check uses `.gitignore`.** If a file is not covered by `.gitignore`, the copy is skipped with a warning.
- **`NormalizeBarePaths` only runs at startup.** Not on live config reload, to avoid racing with active sessions.
- **`relocateBareRepo` resolves symlinks.** Git writes symlink-resolved absolute paths into worktree `.git` files. The utility must resolve symlinks or the string replacement silently fails.
- **Sapling `IsBranchInUse` always returns false.** Sapling workspaces are independent -- no branch reservation constraint.
- **Sapling workspaces persist `Workspace.Branch = ""` (not "main").** The substitution to `"main"` happens only at the `backend.CreateWorkspace` call boundary. Display falls through to the workspace ID. Legacy spawns that passed `branch: "main"` directly (pre-naming fix) record `Branch: "main"` and continue to render "main" — those rows are the only way the sidebar shows "main" for a sapling workspace today.
- **`workspace_label` is silently ignored in workspace-mode spawn.** Workspace-mode spawn reuses an existing workspace; renaming belongs in a dedicated endpoint. Sending it in workspace mode is a no-op, not an error. The same endpoint accepts both `branch: ""` (sapling) and the usual `branch: "name"` (git) — the server decides.
- **`min_free_disk_space_mib` is not added to `defaults/base.json`.** Omitted/zero JSON is the intended default — the threshold is off unless explicitly configured. Adding a non-zero default would silently break small-volume hosts.
- **Workspace reuse does NOT probe.** `GetOrCreateWithLabel` returning an existing workspace skips the disk check entirely. Adding the probe there would charge existing workspaces for additional sessions — wrong semantic.
- **Workspace and repo-base directories are checked independently.** They may live on different volumes. A low-volume base fails even when the workspace volume passes.
- **Negative `min_free_disk_space_mib` returns HTTP 400 from the config API.** The validation guard sits before any other config mutation, so an invalid value cannot partially apply.
- **The disk package compiles for Darwin, Linux, and Windows, but the Windows daemon is still blocked.** `internal/config/secrets.go` calls Unix-only `syscall.Flock`. Don't try to fix that here.
- **The disk check is a preflight, not a reservation.** Another process can consume space between the check and the clone. Document accordingly — don't oversell the guarantee.
- **Never edit `assets/dashboard/src/lib/types.generated.ts` by hand.** Change `internal/api/contracts/config.go` and run `go run ./cmd/gen-types`. The generated file is committed, but only as gen-types output.
- **The spawn page label placeholder is best-effort.** Concurrent spawns from other tabs/clients, gap-filling in `findNextWorkspaceNumber`, and in-flight `provisioning` workspaces that haven't broadcast yet can make the placeholder off by one or two. The daemon arbitrates the real ID; the placeholder is purely a hint.
- **A flight's stamp survives reuse.** `owner_flight_id` is written once, at flight takeoff, and never cleared; only the removal of the workspace record removes it. A reused workspace still names the flight that took off in it.
- **Every reuse tier must skip dedicated workspaces.** `GetOrCreateWithLabel` checks `w.Dedicated != ""` in both of its reuse loops. A tier added later that forgets the check would let an ordinary spawn take over a subsystem's workspace and reset the agent's work.
- **Losing a dedicated name does not clean up after it.** Replacing a name or unregistering it leaves the workspace on disk with whatever the user had in it. Nothing disposes it for them; that is deliberate.
- **`dedicated` is omitted for ordinary workspaces.** The field is `omitempty` in the sessions payload, so an ordinary workspace has no `dedicated` key at all. A client must read "absent" as "ordinary workspace", never as a workspace with an empty name.
- **`recycle_workspaces` in an existing `config.json` is ignored on load.** Config parsing does not reject unknown fields, so a config written while the flag existed still loads — the key is simply dead.
- **The retired purge endpoints return 404.** `DELETE /api/workspaces/{id}/purge`, `DELETE /api/workspaces/purge`, and `GET /api/workspaces/recyclable` were removed with the feature.
- **A leftover `"recyclable"` record is an ordinary workspace.** No code recognizes that status any more, so such a record is listed, polled, and reused like any other. `TestDispose_LeftoverRecyclableRecordIsDeleted` and `TestGetOrCreate_BranchReuse_PromotesLeftoverRecyclableRecord` in `internal/workspace` pin that behavior.
- **A remnant's `.git` file names a directory the next workspace will reuse.** `git worktree add` for the freed ID reuses `<base>/.git/worktrees/<id>`, so a remnant left with its original `.git` file points git at the new workspace's HEAD and index. Dispose renames it to `.git.disposed`.
- **A failed delete is never retried, and a remnant is never deleted automatically.** Deleting a remnant is the user's decision; the daemon only renames it aside.
- **`moveToRemnant` never replaces an existing directory.** `os.Rename` over an empty directory succeeds silently, so the helper takes the first free `-2`, `-3`, … suffix instead.
- **A directory already at a workspace path fails the spawn; it is never reused.** `create`, `CreateLocalRepo`, and `CreateFromWorkspace` refuse it. The check must stay ahead of the cleanup `defer`, or that cleanup deletes the pre-existing directory.
- **Scan adopts directories, not state records.** Any directory in the workspace root with a `.git` and a configured origin is adopted, so a remnant would reappear as a workspace. `internal/workspace/scan.go` skips names containing `.disposed-`.
