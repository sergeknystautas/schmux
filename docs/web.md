# Web Dashboard

**Problem:** Some tasks are faster from a terminal; others benefit from visual UI. Tools that force you into one interface create friction when the other would be better for the job.

---

## Dashboard Purpose

Autolearn navigation and badge requests stay disabled until feature flags have
loaded and both the build's `autolearn` feature and `lore.enabled` configuration
are enabled. Turning Autolearn off clears its badge counts.

The web dashboard is for **observability and orchestration**:

- See all your sessions and workspaces at a glance
- Monitor real-time terminal output
- Spawn and manage sessions visually
- Compare results across agents via git diffs

The CLI is for **speed and scripting**:

- Quick commands from the terminal
- Scriptable operations
- JSON output for automation

---

## UX Principles

### 1. Information Density Without Chaos

- Default views are compact, scannable, sortable/filterable
- Details are on-demand via drill-in

### 2. Status Is First-Class

- Running/stopped/waiting/error visually consistent everywhere
- Real-time connection state is explicit

### 3. Destructive Actions Are Slow

- "Dispose" is always clearly destructive
- Confirmations describe _effects_, not just "Are you sure?"

### 4. URLs Are Idempotent

- All routes are bookmarkable and reloadable
- URL changes reflect current view; refreshing shows the same thing

### 5. Calm UI

- Avoid layout jump, flashing, and spammy notifications
- Background changes do not steal focus

---

## Pages

Open `http://localhost:7337` after starting the daemon.

### Home (`/`)

Dashboard home page. Workspace list and session overview at a glance.

**Features:**

- Workspace list with session counts and status
- Per-workspace status slot, first match wins: a spinner while the workspace is locked, otherwise `+N` `-N` uncommitted lines, otherwise — for a clean git workspace — commits behind/ahead of its remote branch and the GitHub build status
- Quick access to active sessions
- Real-time status updates

### Tips (`/tips`)

tmux keyboard shortcuts and quick reference.

**Features:**

- tmux key bindings reference
- Common workflows
- Quick links to other pages

### Session Detail (`/sessions/:id`)

Watch terminal output and manage a session. A session spawned with `kind: "chat"` (see [Chat sessions](#chat-sessions)) renders a conversation instead of the terminal on this same route.

**Layout:**

- Left: Live terminal via xterm.js (auto-focused on entry), resizes dynamically to fill available space
- Right: Metadata and actions, plus tabbed interface

**Terminal resizing:** The terminal viewport automatically adjusts its dimensions when the browser window is resized, maintaining proper aspect ratio and content layout.

**Workspace navigation:** Every workspace page (session, diff and file previews, web previews, commit graph and detail, conflict resolution, and the spawn form for a known workspace) renders inside one shared workspace view. Navigating to a workspace page shows the destination's workspace header and selected tab first; the tab's content fills in afterwards, even while the page's code, chat history, or diff data is still loading; a chat tab's status bar reads `Loading…` until its history arrives. Global pages and the spawn form without a workspace have no header or tab bar. The pastebin sends to the session that is open, and to nothing while the session you just chose is still loading.

**Workspace header:**

- Workspace info, branch (clickable when remote exists), ahead/behind counts
- CI status badge (empty box/pulsing/red/green, linking to the workflow run) and `PR #N` link for the branch's open PR — shown for build-monitor-enabled repos, fed by the build monitor check pass and isolated by repo + branch + remote-head SHA. Non-default branch failures are visible here but never launch automatic remediation; only current default-branch failures do.
- Line changes (+N/-M color-coded)
- Horizontal wrapping tabs for session switching

**Session tabs:**

- Switch between multiple sessions in the same workspace
- Terminal viewer area connects visually to tabs
- Shows "Stopped" instead of time for stopped sessions
- Pastebin button (icon) next to the spawn "+" button -- sends saved text clips to the active terminal (see [Pastebin](#pastebin))

**Diff tab:**

- "X files +Y/-Z" tab appears when workspace has changes
- Integrated diff view with same header structure
- Resizable file list sidebar (localStorage persistence)
- Filename prominently displayed with directory path in smaller text
- Per-file lines added/removed instead of status badge

**Actions:**

- Copy attach command (copy icon revealed when hovering the field)
- Dispose session
- Restart session (shown when the harness captured a `resume_id`, e.g. claude/opencode) — plain click confirms, then disposes and resumes the conversation in place. **Shift-click** opens a modal to toggle fence and switch to a different enabled target on the same harness (the resume id is harness-native, so cross-harness targets are excluded). When the session's own target no longer runs on its harness, the modal lists the allowed targets with none selected, and Restart stays disabled until one is picked; the chosen target/fence apply to the resumed session.
- **Shift+click "Push to branch"** opens a divergence review instead of pushing: commits that exist
  only on origin (would be overwritten) and only locally (would be pushed), then Cancel or
  **Force Push**. The force push is bound to the reviewed commits — if local HEAD or origin moved
  since the review, it fails safely instead of overwriting. A normal click that gets rejected for
  divergence tells you about the Shift shortcut. (Strictly-behind branches stay pull/merge-only —
  no force option.)
- Open diff, open workspace in VS Code
- Open Preview (prompts for target port, opens a local ephemeral proxy URL)

**Preview notes:**

- Previews are ephemeral — not persisted, auto-detected from running dev servers
- Tabs appear as `web:<port>` in the workspace tab bar
- Auto-cleaned when upstream server dies or session is disposed
- Clicking preview tab opens in-app; use modifier key (Cmd/Ctrl/Shift) for external browser

#### Chat sessions

A session spawned with `kind: "chat"` (Claude Code or Codex, requires the `chat_sessions` flag in Settings → Advanced) replaces the terminal with a conversation on the same route. The page shows a transcript (user messages right-aligned; the harness's prose as Markdown; tool calls as compact expandable rows with a one-line summary of the input and the first result line, expandable to the full input, full result, and any sub-calls; thinking as a collapsed disclosure; permission and question requests as inline answerable cards showing the same summary line as the tool row, not raw JSON), a status bar between the transcript and the composer (a stack of bars that share one component and one look: the activity bar, Session ended, the daemon's error, Signed out, and `Loading…` while the session's history has never been applied), a status row (connection, running, fenced, Restart with the same confirm and shift-click modal flow, sidebar toggle; on a fenced session, an Analyze fence button appears next to the fenced indicator when `fence_analyze.enabled` is true in Settings — clicking it spawns a fresh fenced session that summarizes the original and navigates to it), the same right-hand session sidebar as the terminal page (metadata, nickname, Dispose; no attach command), and a composer pinned to the bottom that grows with its content. Slash commands typed into the composer are expanded by the harness; built-ins that draw a panel in the terminal (`/usage`) come back as plain text, shown with its line breaks. A message sent while Codex is working is shown inside the running turn at the point it was sent; Claude shows it below the turn with a queued label until its own turn starts. The transcript fills in as the history arrives: the most recent turn renders first and older history follows above it in chunks, so the page is readable before the whole conversation has loaded.

- The composer is focused on entry, when switching tabs back (or after reconnect), and after sending — restoring the saved caret position. If focus was on a pending question card's "Other" input or option button when the tab was left, that field is refocused at the saved caret instead, with the saved selections and "Other" text restored; after the request resolves, focus moves to the composer at the end of its text. Enter sends, Shift+Enter inserts a newline. Images paste or attach and send inline.
- **Attach** also accepts non-image files, including files with no reported MIME type. They upload immediately to the workspace's internal attachments directory (50 MiB per file) and appear as removable filename chips. Send waits for attachment processing and includes the uploaded files' absolute paths in the message; their bytes do not enter the chat protocol. Drafts retain the file references across reloads and tab switches. Upload errors appear beside the composer without clearing the message. Removing a chip removes the reference from the draft, not the uploaded file. Non-image uploads currently support workspaces on the schmux server, not SSH-backed workspaces.
- Files can also be dragged anywhere in the chat pane below the session toolbar. While Attach is available, the pane shows an accent outline and a centered "Drop files to attach" prompt; dropping adds the usual image thumbnails and filename chips to the draft without sending it. When Attach is unavailable or already processing files, the pane rejects file drops without allowing browser navigation; text and link drops retain their normal browser behavior.
- Stop button interrupts the current turn only while the chat is running and connected; Escape inside the chat view does the same. The handler lives on the view's root element so a modal or another page region owns its own Escape.
- Scrolling follows the tail like the terminal: new content keeps the bottom in view until you scroll up, then the terminal's Resume button appears and the Down-arrow keyboard action ("Resume / scroll to bottom") resumes following and refocuses the input. Switching away and back (or reloading) returns you to where you were; if you were following the tail you stay at the bottom.
- The pastebin paste action inserts into the composer instead of the terminal.
- Absolute links to files inside the current local workspace render with a canonical `/jump/{workspaceId}/{filepath}` URL. An ordinary click resolves the content-specific destination through the authenticated API and navigates inside React; modified and middle clicks retain the canonical URL as the browser fallback. The Markdown renderer never selects file-type routes itself.
- Subagent activity (e.g. the Agent tool) folds into the parent tool row's expanded details as one mono line per sub-call; it never appears as the main agent's own tool call.
- When the chat runtime ends (Dispose or Restart), the open turn closes as Stopped, any queued user message clears its queued flag, and the composer's placeholder switches to "Session ended. Restart to continue."
- Codex JSON-RPC failures appear as error text in the transcript, including startup failures before the first message. The error remains in history after sending another message or reloading. A failed thread startup keeps the session in Error while messages wait in the queue; starting a turn clears that status.
- When Codex reports that a conversation already has an active writer, the transcript explains that another Codex process has the conversation open, messages will remain queued, and restarting the session alone may not resolve it. The original error is preserved under a collapsed **Technical details** disclosure.
- Terminal-only actions do not apply: copy attach command, terminal capture, tell/drag-to-paste into the terminal, timelapse. Everything shown comes from the structured conversation record over `WS /ws/chat/{id}`, never from terminal output.
- When running with `bind_address=0.0.0.0`, preview is only available to local clients on the daemon host

**Keyboard shortcuts (dashboard):**

- `Cmd+/` (or `Ctrl+/`) to enter keyboard mode
- `1-9` jump to session by index (1 = first)
- `K` then `1-9` jump to workspace by index (left nav order)
- `Cmd+Left/Right` cycle through workspace tabs (sessions, previews, diff, git)
- `Cmd+Up/Down` cycle through workspaces
- `Cmd+[` / `Cmd+]` scroll a chat session to your previous / next message, counted from where you are scrolled; `Cmd+]` past the newest returns to the latest output. Focus stays in the message box
- `W` dispose session (session detail only)
- `Shift+W` dispose workspace (workspace only)
- `V` open workspace in VS Code (workspace only)
- `D` go to diff page (workspace only)
- `G` go to git graph (workspace only)
- `N` spawn new session (context-aware)
- `Shift+N` spawn new session (always general)
- `H` go to home
- `?` show keyboard shortcuts help
- `Esc` cancel keyboard mode

**Sidebar auto-scroll:** the left sidebar keeps the active workspace in view. Scrolling the sidebar yourself (wheel, trackpad, touch, scrollbar drag, or scroll keys on a focused row) turns this off, so background updates never pull the list back. Navigating to a workspace, clicking a sidebar row, or a server/spawn-driven navigation turns it back on and scrolls the active workspace into view.

### Spawn (`/spawn`)

Single-page wizard to start new sessions. Prompt-first design for faster workflow.

**Layout:**

- **Prompt first**: Large textarea for task description at top
- **Parallel configuration**: Repo/branch selection and target configuration below
- **AI branch suggestions**: Branch name suggestions based on prompt (when creating new workspace)
- **Enter to submit**: Press Enter in branch/nickname fields to spawn

**Add Repository (inline):**

The repo dropdown includes `+ Add Repository`. It accepts either a plain project name (to `git init` a new local repo) or a git URL (to clone a remote repo). See [Add Repository via Spawn](#add-repository-via-spawn).

**When spawning into existing workspace:**

- Shows workspace context (header + tabs)
- Auto-navigates to new session after successful spawn
- **Create new branch from here** creates a separate git workspace from the current workspace's committed branch tip. In worktree mode this includes unpushed local commits; no push is required. In full-clone/regular-git mode the source branch must match `origin/<branch>`, so the control is disabled until pushed. Uncommitted changes are not copied.

**Quick launch (inline):**

- "+" button in session tabs bar opens dropdown
- Quick launch presets for one-click spawning
- "Custom..." option opens full spawn wizard

**Fence (sandbox + skip approvals):**

The spawn page shows a "Fence (sandbox + skip approvals)" toggle only when `system_capabilities.fence_available` is true and the target is local. It defaults off, is not persisted, and is hidden for remote targets. Runtime behavior is documented in [Sessions: Fenced Local Spawns](sessions.md#fenced-local-spawns).

**Attachments (Attach, paste, drop):**

Spawn attachments share the chat composer's experience via the shared `useAttachments` hook. The spawn page offers an `Attach` button (file picker), a document-level paste listener that takes over only when the clipboard carries files, and a drop zone that covers the entire form with the same `FileDropOverlay` as the chat pane. Images appear as inline thumbnails; non-image files upload immediately to the daemon staging area and appear as removable filename chips. Both kinds persist in the spawn draft across reloads and tab switches, restore on revisit, and submit with the spawn. Per-spawn limits: 5 images, 50 MiB per file. Attach and drop are disabled for remote spawns; `/resume`, `/quick`, and command targets are refused with a toast while attachments are present. The spawn button is disabled while uploads are in flight. Errors from the daemon (e.g., a swept staging id) appear inline and leave the chips and draft intact.

**Results panel:**

- Created sessions (with links)
- Failures (agent + reason + full prompt attempted)
- "Back to Sessions" CTA

### Diff (`/diff/:workspaceId`)

View git changes for a workspace.

**Features:**

- Side-by-side diff viewer
- File list loads instantly (metadata only); each file's content is fetched
  on selection and cached, so large changesets stay fast
- See what agents changed
- Compare across multiple workspaces
- Preview changed image, HTML, and Mermaid (`.mmd`) files; Mermaid previews
  keep Mermaid's light node palette in both dashboard themes (raising edge contrast in
  dark mode) and support toolbar or Ctrl/Cmd-scroll zoom, drag-to-pan, and
  double-click-to-fit, with zoom and scroll position retained per workspace file;
  rendered diagrams can be opened as standalone SVGs in a new tab
- Each preview page's file header carries the same always-visible icon row as the diff
  file header: Copy path, then Open in a new tab (HTML, image, and rendered Mermaid SVG)
  and Download. Copy path copies the workspace-relative path. Mermaid's zoom controls
  sit apart from these file actions.
- Edit Markdown (`.md`, `.mdx`) files in local workspaces at `/diff/{ws}/md/{path}`.
  The editor (ByteMD) opens in Preview mode from the file header’s single control row;
  its Write and Preview tabs expose editing and rendered content. `Cmd-\` toggles the tabs;
  reopening a file restores its selected tab, Preview scroll position, and Write cursor position.
  Edits autosave 500 ms after the last keystroke;
  the header shows `Saving…`, `Saved`, or the disconnect reason. Agent writes to the
  open file appear live; when both sides edit, the daemon merges them into one file
  and the editor shows the result, cursor kept in place. There is no conflict view.
  Files over 1 MiB, and non-UTF-8 files render read-only as before.
  The save status sits after the Copy path and Download icons in the file header.
- Download the selected file: a link next to "Copy path" in the file header saves
  the working-tree copy under its basename via `/api/file/{ws}/{path}?download=1`.
  Any extension is downloadable. Hidden for deleted files (nothing in the working
  tree).
  It is a plain same-origin `<a download>`, so the browser's download manager
  handles progress and failures; the dashboard shows no toast.
- Chat file citations use the content-agnostic `/jump/:workspaceId/:filepath` route. It
  recognizes absolute citations under both the configured workspace path and its resolved
  filesystem path, including when a parent directory is a symbolic link. It
  validates that the target is an existing regular file contained by the local workspace,
  rejects paths containing symbolic links, then redirects Markdown/MDX, Mermaid, supported
  images, and HTML to their dedicated viewers; other files open selected in the ordinary
  diff viewer.
- Chat renders unresolved file citations as plain text. It never passes a raw filesystem
  path or `file://` URL through as a link; outside-workspace and traversal paths have no
  clickable fallback. Web, email, and fragment links remain clickable.
- Schmux-managed agent instructions require workspace file citations to use an absolute
  workspace path. They prohibit agents from constructing dashboard, preview, diff, session,
  or download URLs; percent signs in filenames are URI-encoded as `%25`, and the renderer
  decodes a citation exactly once.

### Settings (`/config`)

Configure repos, run targets, models, workspace path, and pastebin entries.

**Edit mode:**

- Sticky header with "Save Changes" button (persistent while editing)
- Compact step navigation for quick section switching
- Distinction from first-run wizard: guided onboarding uses original header/footer navigation

**Features:**

- Repository management
- Run target configuration (edit modals for user-defined targets)
- Quick launch item editing (prompts for promptable targets, commands for command targets, and — when the experimental features are enabled — Fence and Chat checkboxes)
- Model secrets (for third-party models)
- Workspace overlay status
- Access control (network access + optional GitHub auth)
- Pastebin management (add/remove text entries for quick terminal pasting)

**Workspace tab:** "Workspace Path" is read-only with an Edit button. Workspace disk limits live in the Advanced tab's **Storage** section as a compact text field with numeric input mode, a `Disabled` placeholder, and the hint "Leave empty to disable. Checked before creating a new local workspace." The field commits on blur or Enter. A rejected spawn surfaces the message in the existing "Spawn Failed" alert with both the formatted available and required values (e.g. `insufficient disk space: 1.8 GiB available, 5.0 GiB required (workspace directory: /Users/example/schmux-workspaces)`).

**Repos:** the repo list is no longer part of the saved config — it lives in `state.json`, and each repo is added or removed on its own. Adding sends `POST /api/repos`, removing sends `DELETE /api/repos/{repo}` after the confirm, and the list is then read back from `GET /api/config`, sorted by name. Remove is disabled, with the detail line "In use by N workspace(s)", while any workspace uses the repo; the error dialog covers a workspace that appears after the page rendered. A failed request leaves the list as it was and reports the error in a dialog. Git repos take their name from the URL; only a sapling repo takes the name typed in the Name box.

### Preview (`/preview/:workspaceId/:previewId`)

In-app iframe for workspace dev server previews. Proxied through the daemon's preview manager. The iframe delegates `clipboard-read` and `clipboard-write`, so preview apps can use `navigator.clipboard`.

### Git Graph (`/commits/:workspaceId`)

Interactive commit graph for a workspace's git history. Workspaces backed by a `local:` repo show a "Connect to GitHub" banner above the graph (see [Connect a Local Repo to GitHub](#connect-a-local-repo-to-github)); their push controls are hidden until an origin exists.

The working-tree file checkboxes above the graph remember which files you unchecked, per workspace, in the browser's `localStorage`. Switching tabs or reloading restores them; a file that newly appears in the diff is always checked, and a file that leaves the diff is forgotten.

### Conflict Resolution (`/resolve-conflict/:workspaceId/:tabId`)

Linear sync conflict resolution progress view for a persisted resolve-conflict tab.

### Build Monitor (`/build-monitor`)

One block per monitored repo, one row per active GitHub Actions workflow. Each row shows that workflow's newest run on the default branch, whatever commit it built, with the run's short SHA. A push-triggered workflow and a scheduled one are tracked independently. The badge names GitHub's state:

| Row                                           | Badge                                 |
| --------------------------------------------- | ------------------------------------- |
| No run among the branch's newest 100 runs     | No runs                               |
| `in_progress`                                 | Running                               |
| `queued` / `waiting`                          | Queued / Waiting                      |
| `pending` / `requested`                       | Pending                               |
| `success`                                     | Passing (green)                       |
| `failure`                                     | Failing (red)                         |
| `timed_out` / `startup_failure`               | Timed out / Startup failure (red)     |
| `action_required`                             | Action required (amber)               |
| `cancelled` / `skipped` / `neutral` / `stale` | Cancelled / Skipped / Neutral / Stale |
| anything else                                 | GitHub's value, verbatim              |

Every row links its dedicated workspace by name, so the page shows which workspace a workflow's agent works in. A `failure` row links to its remediation session ("fixing in …") or offers **Launch workspace**, which opens the new remediation session once the dashboard receives it. Other red rows do not, matching what the monitor auto-remediates. A failed launch or check opens an alert dialog ("Launch Failed" / "Check Failed") with the daemon's reason (for example, insufficient disk space), not just an HTTP status. **Check now** runs a check pass immediately.

### Remote Branches (`/branches`)

Full-page list of recent branches on the configured repos' origins, read from the bare query clones the daemon keeps in sync (newest first, up to 50, default branch excluded). Each row shows the branch, its repo, how long ago it was committed, and the last commit subject; clicking a row prepares a spawn from that branch — repo, branch, and a prompt summarizing recent commits — and hands off to `/spawn`. **Refresh** fetches from origin before rebuilding the list. The Home page's Recent Branches card shows the top few of the same list and links here.

### Flights (`/flights`)

The Flights list is the manual surface for a durable unit of work. Reach it from **Flights** in the sidebar tools section (an icon link when the section is collapsed). **New flight** opens a focused form using the spawn page's prompt editor: write the task first, then adjust the compact planner, executor, and repository controls underneath. The prompt starts focused, and ⌘/Ctrl+Enter submits from any form control. Changing the planner also selects it for execution until the executor is explicitly chosen. The form saves its prompt, repository, both models, and explicit executor selection through the shared localStorage hook. Leaving, cancelling, and reloading preserve the unfinished draft. First use starts from the last enabled chat-capable model selected on `/spawn`; without a saved choice, the model controls require an explicit selection. Later flights retain their own model choices. Successful creation clears the prompt while retaining repository and models; failures keep the draft. Editing an existing flight does not change the New flight draft. Create adds the flight to the backlog and returns to the list; Cancel returns without creating it.

The flight's display label is generated by the daemon from the prompt in the background (Settings → Flights → Flight Naming); it does not block creation. Until the first name arrives, the label falls back to the flight ID. With a model set, a recent naming failure shows as `Name not generated: <reason>` directly under the flight name on the list and detail pages while the daemon retries with backoff.

The list header's **Settings** link opens `/config?tab=flights`, which groups
Flight Naming and Pilot Supervision. Pilot Supervision holds the Pilot Model — the
chat model every flight's pilot uses; flights cannot take off until it is set, and
flight forms never offer a pilot choice — and the TypeSafe key's Set, Update, and
Remove controls. Missing classification prerequisites appear in a
warning above the list with a link to the same tab.

The **Backlog** and **In the air** sections use the same dense table rows as the app's other tool pages. Backlog rows can be moved up or down (the page sends the complete new order), edited, or disposed. Their header explains the manual order. Resource inventories live on the detail page, reachable through the flight name; list rows keep the name, any naming error, repository, and last error, plus model choices for backlog flights. A backlog flight that still owns a workspace uses the full disposal consequence modal. Edit opens a plain field editor (stage, repository, planner, executor, prompt) in the app's standard form layout. Saving writes the fields directly; it does not launch sessions and preserves the flight's workspace and sessions. Every flight offers Edit.

**In the air** holds every flight whose workflow state is not `backlog`, including `completing` flights, which own their workspace until disposed. Its Status column has one line, `<Stage> · <Role> · <state> · <relative time>`, linked to the flight's detail page (`/flights/{id}`; the detail page's own copy of the line links to the session instead). There are no stacked status pills or resource inventories. The chosen session is the one waiting on the user (its nudge state is "Needs Input") if any is; otherwise it has the greatest adjusted activity timestamp, using the sidebar's rule of aging busy sessions by one hour. Stopped sessions read "Stopped", signed-out read "🪪 Signed out", busy sessions render a spinner and "Working", and idle sessions read "Idle". Other states use the nudge emoji and summary. Missing sessions read `<Stage> · <Role> session gone`, or `<Stage> · No session` without assignments; in the list both still link to the flight. Cleanup overrides activity with a single unlinked "Disposing". Otherwise a pilot stop leads the line as "Pilot stopped: <reason>" until the phase changes. A session that is working or waiting on the user is always named with its state; when it is not, the reviewer's latest classification stands in for the role and state in a few words, `<Stage> · Reviewer <state>[, tests failed], <changed the work | changed nothing>` (the full reading lives on the detail page). When two sessions tie on activity time, the line names the role the current phase supervises (Reviewer while reviewing; Commit, then Reviewer, while completing). The list shows no pilot guidance; the detail page does. Long lines truncate with their full text in the title. The header explains the order: latest activity first, working sessions ranked one hour older, flights with no activity last and newest first within that group. Equal activity times also fall back to newest created-at.

Every row offers **Edit** and **Dispose**. Disposing a flight with a workspace opens the consequence modal (which names the workspace and everything destruction will take). Disposing a flight without a workspace opens a plain Remove confirm ("Remove <flight>? Nothing has been created for it yet."). Both surfaces share one button component. A flight whose cleanup is in progress reads **Retry dispose**. The toast on success reads "<flight> disposed".

Workflow transitions are on the detail page, not the list.

No action happens on its own; session activity never advances a flight. Flight state arrives on `/ws/dashboard`, so the page does not poll.

### Flight Detail (`/flights/{flightID}`)

The title row is a breadcrumb, `Flights: <short name or ID>`, where **Flights** returns to the list; there is no separate back button. The header carries the workflow and cleanup pills, the same activity line the list shows (once the flight is out of the backlog), here linked to the session it names, an **Edit** button that opens the same prefilled form in place of the detail body (Save or Cancel returns to the detail), and the action buttons the workflow controls now expose: the workflow transitions for the flight's state (**Take off** on backlog, **Enter execution** on planning once the planner spawned, **Enter review** on executing, **Review and commit** on reviewing; nothing on completing, the last phase), plus **Dispose** in every state. The execution and review actions carry the explanation "The pilot normally advances this phase; use this action to advance manually." — the pilot advances them itself, so the buttons are overrides. **Review and commit** carries "Review the work, artifacts, and running changes, then start the commit.": it is the flight's one human review-and-commit checkpoint, and clicking it is the approval. None of them asks for confirmation, and none is gated on a reviewer classification, a missing artifact, or a pilot stop. The body answers two questions in order, "what is this work" and "how is it going", before anything else. **The work** is the user's prompt, as prose with a copy control, collapsed to its first three lines when it is longer than that (prompts run to pages); the card header is the disclosure, the same chevron toggle the sidebar panes use. **How it's going** is a card whose top edge is a progress bar (Backlog → Planning → Executing → Reviewing → Completing as dots joined by a line, phases behind the flight filled in, the current one marked; it is a picture, not a control, and nothing in it is clickable) and whose body holds, in this order, the latest failed operation's error, a "Pilot stopped" pill with the pilot's reason, the latest reviewer classification in words ("Reviewer reports: …"), the pilot's latest delivered or queued guidance ("Pilot to <Role>: <text>"), and the resources table (Role, Agent, Session, with the workspace first and a role's earlier sessions folded under an "N earlier sessions" count); all of it comes from the flight record, and none of it checks the workspace. **Story** is one chronological list, newest first, of what happened to the flight told in roles and outcomes rather than record fields: transitions ("Entered review: reviewer started"), worker turns summarized from the daemon's checks and classifier answers ("Reviewer 3: finished, tests run and passed, changed the work", with a skill-check pill), the pilot's guidance, next-reviewer requests, stops, prose replies, and rejected decisions, and any failure in words with its Retry button. A role that has had more than one session is numbered in the order the sessions started ("Reviewer 1" … "Reviewer 6"). Notifications and launch notices are the mechanism and are not entries unless their delivery failed; an empty turn is not an entry. Every entry has a Details button that opens the raw identifiers (turn, session, records, message and chat IDs), classifier answers with confidence, and the full response or message text. **Details** closes the page with the identifiers and paths: ID, repository, branch, workspace path, models, spec, plan, report (marked not yet verified until the daemon verifies it), and the created time. Disposing from the detail page uses the same consequence modal the list row uses; a flight with no workspace opens the plain Remove confirm. The page does not check whether the reviewer's summary or artifacts exist and does not link them; the reviewer's chat links them. Links go to the existing workspace and `/sessions/{sessionID}` pages; the page has no chat composer or terminal. Resources that no longer exist stay listed as unavailable history. After a successful dispose the page returns to `/flights`.

A workspace that a flight owns shows a **Flight** button between the GitHub and VS Code buttons in its workspace header. Its tooltip and accessible label name the flight (short name or ID) and its workflow state, and it opens `/flights/{flightID}`. Workspaces without a flight show no such button.

### Environment (`/environment`)

Compare system shell environment against the tmux server environment. Shows which variables are in sync, differ, or exist only on one side. Sync buttons push individual system values to the tmux server so new sessions pick up changes without restarting.

### Logs (`/logs`)

Live log viewer. The Logs page has three sources, all newest-first. Each source loads its newest 100 records on open, then auto-loads 100 older records when the bottom sentinel enters the viewport. Live appends are prepended at the top, with the scroll position preserved so reading older history isn't disrupted by incoming records.

- **Spawn** tails the central spawn log. Expand a row to see its prompt; hover the prompt to reveal its copy icon.
- **Fence** first asks you to pick a session that is currently running under the fence sandbox, then live-tails that session's blocked-operation log (raw Fence monitor lines) so you can spot rogue access and decide what to add to the repo's `fence.allowed_domains`.
- **Oneshot** tails the central oneshot log — every non-interactive LLM call the daemon makes (commit messages, intent summaries, conflict resolution, etc.) — as expandable rows showing timestamp, transport (`cli`/`api`), model, workspace, message type, and result; expand a row for the call's metadata and any error. Metadata only: prompt bodies are never recorded.

### Event Monitor (`/events`, dev mode only)

Real-time event monitor for the unified events system. Shows all events (status, failure, reflection, friction) from active sessions. Sidebar panel shows the last 5 events; full page view at `/events` provides a filterable table with type and session filters, auto-scroll, and expandable rows for raw JSON inspection.

### Client Performance (sidebar pane, dev mode only)

Enabled through the ordinary sidebar panel preferences (`ui.panels.clientPerformance`), with `client_performance.enabled` and dev mode also required. **Launch** follows Build Monitor's workspace launch pattern; the panel then shows View for the agent, recovered from its daemon-owned workspace/session association and live dashboard state after reload. **Record** appears after the agent is running and binds the capture to that session. During capture, **Stop** finishes, delivers the recording directly to that session, and opens the agent. Acceptance clears it; failure displays an error and offers Send recording to retry. **Discard** confirms before clearing. Reloading discards the in-memory recording. The chat composer has no recording-specific controls. See `docs/client-performance.md`.

### Authentication (Optional)

GitHub auth is configured in **Settings → Access**, and is gated on HTTPS — the
GitHub Authentication section is disabled until TLS is configured, because OAuth
requires a public HTTPS callback URL.

Turning it on is a single deliberate action, not a checkbox:

- With auth off, click **Set up & enable…**. The modal collects your GitHub
  OAuth **Client ID** and **Client Secret** (it shows the exact Homepage and
  Callback URLs to register at github.com/settings/developers). Clicking
  **Save & enable** stores the credentials, turns auth on, and sends your
  browser to GitHub to sign in — so you end up logged in, never staring at an
  "Unauthorized" screen.
- The backend refuses to enable auth unless TLS, the public base URL, and both
  credentials are present, so you cannot lock yourself out with an incomplete
  setup.
- With auth on, the section shows **Update credentials** and **Disable**.
  Disabling never requires re-authentication.

**Locked out?** If GitHub login fails (for example the credentials were saved but
are wrong), run `schmux auth disable` in a terminal to turn auth off and regain
access, then fix the credentials and re-enable. See the CLI reference.

Notes:

- `public_base_url` is the canonical URL used for OAuth callbacks and derived CORS origins.
- TLS cert/key paths must be configured for the daemon to start with auth enabled.
- Callback URL must be `https://<public_base_url>/auth/callback`.

---

## Real-Time Updates

### Connection Status

Always-visible pill: Connected / Reconnecting / Offline

### Update Behavior

- Show connection indicator
- Do not collapse expanded items
- Do not reorder rows while user is interacting
- Preserve scroll position in log views (unless "Follow tail" is enabled)

---

## Design system

The dashboard's visual design system — tokens (color, type, spacing, radii), component
primitives (`.btn`, `.status-pill`, `.card`, tables, forms, modals…), the page
templates, dark-mode theming, accessibility conventions, and the §6 compliance rubric —
is specified in **[dashboard-style-guide.md](dashboard-style-guide.md)**. That is the
canonical reference; don't restate token values or component specs here. (Dark-mode
preference persists to `localStorage` via the `[data-theme]` attribute.)

---

## Notifications

- **Toast**: Ephemeral feedback for completed actions (auto-dismiss)
- **Banner**: Persistent for connection loss, daemon not running
- **Inline error**: Form validation, field-level issues
- **Dialog**: Destructive confirmation, irreversible action

---

## Destructive Actions

Dispose patterns:

**Default**: Confirm dialog with explicit outcome

```
Dispose session X (agent: Y)?
Effects: Stops tracking, closes stream, tmux session deleted
```

**Higher-risk** (future: delete workspace): Typed confirmation

```
Type workspace ID to confirm: myproject-001
```

**Post-push cleanup**: After a full push to the default branch, the cleanup prompt offers **Delete remote branch**, checked by default, when the workspace's branch exists on `origin`, is not a fork branch, is not the default branch, and is a local git workspace. When an open PR is known, the label names it, because deleting the branch closes the PR. Confirming with the box checked deletes `origin/<branch>` before disposing; if that deletion fails, nothing is disposed. The local branch is removed along with the worktree.

---

## Pastebin

A built-in quick-paste feature for sending saved text clips to a terminal session.

Users save text entries (commands, code snippets, boilerplate) once, then paste them into any active session with a single click. Clicking an entry sends its content to the active terminal via WebSocket (`sendInput`) and closes the dropdown.

**UI components:**

- **Button** (`SessionTabs.tsx`): Icon button using the Pastebin SVG logo. Enabled when a session is selected; dimmed otherwise.
- **Dropdown** (`PastebinDropdown.tsx`): Reuses `ActionDropdown` CSS. Renders entries alphabetically (first line, truncated to 40 chars), plus a "manage" link to Settings. Closes on click-outside only (no Escape handler).
- **Config tab** (`PastebinTab.tsx`): Tab slug `pastebin` in the Settings page. Lists entries as multi-line textareas with add/remove controls.

**Storage:** Flat `string[]` in `~/.schmux/config.json` under `"pastebin"`. No name field, no struct wrapper -- each entry is the literal text to paste.

**Why config, not state:** Pastebin entries are user-defined presets, not runtime artifacts. They survive daemon restarts, are shared across all sessions, and are edited through the same Settings page as repos and targets.

### Repository clips

A workspace's `<workspace>/.schmux/config.json` can also declare a top-level `pastebin` array. The workspace's pastebin dropdown shows global clips first, then repository clips in file order, with exact duplicates shown once. Repository clips ride the same refresh path as `quick_launch` and `fence`: no new endpoint, no filesystem watcher, no dashboard editor — users edit `.schmux/config.json` directly. Whitespace-only entries are dropped at validation; order, indentation, and multiline content are preserved verbatim so what the user writes is exactly what gets pasted.

**Key files:**

- `internal/api/contracts/config.go` — `RepoConfig.Pastebin []string` schema field.
- `internal/workspace/config.go` — `validateWorkspacePastebin` plus the `RefreshWorkspaceConfig` / `GetWorkspaceConfig` cache and copy semantics.
- `internal/dashboard/handlers_sessions.go` — projection onto `WorkspaceResponseItem.Pastebin` inside `buildSessionsResponse`.
- `assets/dashboard/src/components/SessionTabs.tsx` — merge of `config?.pastebin` and `workspace?.pastebin` with exact dedupe (global first).

**Gotchas:**

- The cache evicts when neither `QuickLaunch` nor `Pastebin` has a valid entry — a workspace whose only valid data is `pastebin` still gets cached.
- `GetWorkspaceConfig` returns defensive copies of both slices; mutating them does not leak into the cache or into subsequent response builds.
- A missing `pastebin` field on the workspace response means no repository clips — the dropdown falls back to the global list with no special-case branch in the client.
- Trimming/whitespace rejection lives in `validateWorkspacePastebin`, not in `LoadRepoConfig`. The parser keeps raw text; the validator gates the cache.

**Common modification patterns:**

- To add another repository-scoped dropdown input: extend `contracts.RepoConfig`, add a `validateWorkspace*` validator that runs inside `RefreshWorkspaceConfig` alongside the existing ones, copy in `GetWorkspaceConfig`, project in `buildSessionsResponse`, merge in `SessionTabs`, then `go run ./cmd/gen-types`.

---

## Add Repository via Spawn

The spawn wizard accepts git URLs directly in the repository input, eliminating the need to edit `config.json` before cloning.

**Detection logic** (`isGitURL` in `internal/dashboard/repo_name.go`): matches `https://`, `http://`, `ssh://`, `git://` prefixes (with path after host) and `git@` prefix (with `:` after host). Everything else is a plain repo name.

**Routing:**

1. **Git URL** -- `repo.Manager.GetByURL` checks for duplicates. If not found, a name is generated, a new repo entry is stored through `Manager.Add` (in `state.json`), and the normal spawn flow clones via `EnsureRepoBase`.
2. **Plain name** -- creates `local:<name>` repo via `git init`, with the name reduced to the valid repo-name characters first (`my.proj` becomes `my-proj`).

**Name generation** (`repoNameFromURL` in `internal/dashboard/repo_name.go`):

1. Strip `.git` suffix, extract last path segment (repo name) and owner, lowercase both
2. Reduce both to the valid repo-name characters (ASCII letters, digits, `-` and `_`; every other character becomes `-`, cut to 128 characters, leading and trailing `-` trimmed) — `lordbalto.games` becomes `lordbalto-games`
3. Candidate = repo name (e.g., `claude-code`)
4. If collision: prepend owner truncated to 6 chars (`anthro-claude-code`)
5. If still collision: append numeric suffix (`anthro-claude-code-2`)

**Why inline in spawn:** The user's intent at spawn time is "work on this repo" -- forcing a config detour breaks flow. The repo entry persists for future spawns.

**Gotchas:**

- Config entry is registered before cloning starts. A failed clone leaves the entry in config.
- URL matching is exact-string. `https://...` and `git@...` for the same repo are treated as different entries.
- Plain names are reduced to the valid repo-name characters before use, so a `:` in a plain name never reaches the `local:` prefix sentinel.

## Connect a Local Repo to GitHub

A repo created by the plain-name spawn path (`local:<name>`) exists only on disk: no origin remote, no GitHub repository, and a config entry whose URL is the `local:` sentinel. This flow promotes it to a real remote-backed repo.

**Entry points:**

- **Workspace header** shows a `(new repo)` badge instead of the ahead/behind pair, linking to the commit graph.
- **Git graph** shows a "Connect to GitHub" banner opening the connect dialog.

Push controls (`Push to branch`, per-commit push) are hidden for these workspaces — there is nowhere to push. The backend agrees: `POST /push-commits` returns `reason: "no_origin"` rather than failing on the fetch.

**The dialog** previews a five-step plan from `GET /api/workspaces/{id}/github-connect`, marking each step Pending or Done with a `.status-pill`, and prefills the repo name and a `main` default branch. Owner (gh account + orgs), visibility, and default branch are editable. Repo creation requires an authenticated `gh` CLI; when it is missing the dialog explains that instead of offering a dead Connect button.

**The steps** (executed by `POST` in order, stopping at the first failure):

1. `set_origin` — point git origin at the target, _before_ creating it, so a crash mid-flow leaves a resumable breadcrumb
2. `create_repo` — `gh repo create`
3. `update_config` — rewrite the config entry's `local:` URL (merging into an existing entry with the same URL rather than duplicating)
4. `link_workspaces` — relink every workspace still recorded against `local:<name>`
5. `initial_push` — push `HEAD` to the chosen default branch, which becomes GitHub's default

Results render per-step (`done` / `skipped` / `failed` / `not_run`). Detection re-runs server-side on every request, so the flow is idempotent — re-running after a partial failure skips what already succeeded. On success the daemon broadcasts fresh state over `/ws/dashboard`, so the banner and badge disappear without a reload.

**Gotchas:**

- Errors stay in the dialog as persistent inline error text (never a toast) so the underlying git or `gh` output can be read and copied.
- The config entry stores the origin URL verbatim; the workspace scanner reconciles state against the on-disk origin, so the two strings must match exactly.
- `Scan` never removes `local:` workspaces. They have no origin remote, so the scanner's remote-URL probe can't see them — without the exemption a healthy workspace would be reaped, including mid-connect.
