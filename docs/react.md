# Frontend Architecture

This document describes the architecture, patterns, and conventions for the schmux React frontend. It serves as a reference for developers working on the dashboard.

## Overview

The schmux frontend is a single-page application built with React 18 that provides real-time monitoring and management of AI agent tmux sessions. It communicates with a Go daemon via REST API and two WebSocket connections.

**Key characteristics:**

- Real-time session/workspace state via WebSocket (not polling)
- Live terminal streaming via WebSocket + xterm.js
- No component library -- all custom components
- TypeScript throughout
- Tests via Vitest + React Testing Library (run through `./test.sh`)

## Technology stack

### Core

| Technology   | Version | Purpose                   |
| ------------ | ------- | ------------------------- |
| React        | ^18.2.0 | UI framework              |
| React Router | ^6.22.3 | Client-side routing       |
| TypeScript   | ^5.6.3  | Type safety               |
| Vite         | ^7.3.1  | Build tool and dev server |

### Specialized

| Technology                  | Purpose                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| --------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| @xterm/xterm ^6.0.0         | Terminal emulation                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| @xterm/addon-webgl          | GPU-accelerated rendering                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| @xterm/addon-unicode11      | Full Unicode support                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| @dnd-kit/core + sortable    | Drag-and-drop tab reordering                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| react-diff-viewer-continued | Diff visualization                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| react-markdown + remark-gfm | Markdown rendering                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| mermaid                     | Mermaid diagram rendering                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| qrcode.react                | QR code generation                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| bytemd 1.22.0 + plugin-gfm  | Markdown editor with CodeMirror surface (MIT; `bytemd`, `@bytemd/react`, `@bytemd/plugin-gfm`); loaded only by the route-lazy `MarkdownPreviewPage`. `components/markdown/bytemdSchmuxPlugin.ts` is the whole schmux-side integration: image URL rewriting, cursor preservation on external replacement, toolbar keyboard/ARIA normalization. `lib/markdownDocument.ts` is the pure save/merge state machine (base, draft, one in-flight save) and `hooks/useMarkdownDocument.ts` binds it to `/ws/markdown`, the 500 ms autosave timer, and reconnection; the hook resets its state whenever the workspace or path changes because the router reuses the page element between Markdown routes. |

### Build

The dashboard is built via `go run ./cmd/build-dashboard` (never `npm run build` directly). Vite outputs to `assets/dashboard/dist/` which is embedded in the Go binary. Manual chunks split vendor, xterm, markdown, and dnd-kit into separate bundles.

## Directory structure

```
assets/dashboard/src/
├── main.tsx                  # Entry point: BrowserRouter + ErrorBoundary
├── App.tsx                   # Provider tree + route definitions
│
├── components/               # ~30 reusable UI components
│   ├── AppShell.tsx          # Layout wrapper (sidebar + Outlet)
│   ├── ErrorBoundary.tsx     # React error boundary
│   ├── WorkspaceView.tsx     # Shared workspace layout (header + tabs + outlet)
│   ├── SessionTabs.tsx       # Draggable session + accessory tab bar
│   ├── WorkspaceHeader.tsx   # Workspace info header
│   ├── ActionDropdown.tsx    # Quick launch + emerged actions dropdown
│   ├── PastebinDropdown.tsx  # Quick-paste text clips
│   ├── CommitHistoryDAG.tsx # SVG commit graph
│   ├── ToolsSection.tsx      # Sidebar tools nav
│   ├── EventMonitor.tsx      # Real-time event stream (dev mode)
│   ├── StreamMetricsPanel.tsx # WebSocket stream health (dev mode)
│   ├── TypingPerformance.tsx # Input latency diagnostics (dev mode)
│   └── ...                   # ModalProvider, ToastProvider, Tooltip, Icons, etc.
│
├── contexts/                 # 10 React Context providers
│   ├── ConfigContext.tsx     # Daemon config (REST, reloadable)
│   ├── FeaturesContext.tsx   # Feature flags from server
│   ├── SessionsContext.tsx   # Sessions + workspaces (WebSocket -- main state)
│   ├── ViewedSessionsContext.tsx  # "New" badge tracking (localStorage)
│   ├── KeyboardContext.tsx   # Vim-style keyboard mode + scoped shortcuts
│   ├── CurationContext.tsx   # Lore curation lifecycle
│   ├── SyncContext.tsx       # Linear sync / workspace lock state
│   ├── OverlayContext.tsx    # Overlay change events
│   ├── RemoteAccessContext.tsx # Remote access status
│   └── MonitorContext.tsx    # Monitor events
│
├── hooks/                    # 15 custom React hooks
│   ├── useSessionsWebSocket.ts  # Dashboard WebSocket + message parsing
│   ├── useTerminalStream.ts  # xterm.js lifecycle management
│   ├── useConnectionMonitor.ts  # Health check polling
│   ├── useTheme.ts           # Dark/light toggle (localStorage)
│   ├── useLocalStorage.ts    # Generic localStorage hook
│   ├── useTabOrder.ts        # Session tab drag reorder
│   ├── useRegisterPaste.ts   # Registers a session page's paste target
│   ├── useSidebarLayout.ts   # Resizable sidebar + keyboard nav
│   ├── useSync.ts            # Git sync operations
│   ├── useFloorManager.ts    # Floor manager state
│   └── ...                   # useFocusTrap, useDebouncedCallback, etc.
│
├── lib/                      # ~25 utility modules
│   ├── api.ts                # REST API wrappers (all fetch calls)
│   ├── transport.ts          # Pluggable fetch/WebSocket (for testing)
│   ├── csrf.ts               # CSRF token reading + header injection
│   ├── terminalStream.ts     # xterm.js WebSocket class
│   ├── navigation.ts         # Workspace nav + pending navigation
│   ├── workspaceRoutes.ts    # Workspace route paths (shared by App + WorkspaceView)
│   ├── types.ts              # Manual TypeScript types
│   ├── types.generated.ts    # Auto-generated from Go (DO NOT EDIT)
│   ├── gitGraphLayout.ts     # Commit DAG layout algorithm
│   ├── inputLatency.ts       # Input latency measurement
│   ├── streamDiagnostics.ts  # WebSocket stream health tracking
│   └── ...                   # tabOrder, quicklaunch, screenDiff, etc.
│
├── routes/                   # ~25 page components (one per route)
│   ├── HomePage.tsx          # Workspace list + session overview
│   ├── SessionDetailPage.tsx # Live terminal view
│   ├── SpawnPage.tsx         # Multi-step spawn wizard
│   ├── DiffPage.tsx          # Git diff viewer
│   ├── CommitGraphPage.tsx   # Interactive commit graph
│   ├── ConfigPage.tsx        # Settings editor (tabbed)
│   ├── EnvironmentPage.tsx   # System vs tmux env comparison
│   ├── TimelapsePage.tsx     # Session recording viewer
│   ├── RepofeedPage.tsx      # Cross-developer activity feed
│   └── ...                   # Personas, Lore, Overlays, etc.
│
└── styles/
    ├── global.css            # Design tokens, base styles
    └── *.module.css          # CSS Module files for page-specific styles
```

## State management

### Provider tree

Defined in `App.tsx`:

```
ConfigProvider → FeaturesProvider → ToastProvider → ModalProvider →
  SessionsProvider → ViewedSessionsProvider → KeyboardProvider → CurationProvider
```

`SessionsProvider` also populates four sub-contexts from the same WebSocket: `SyncContext`, `OverlayContext`, `RemoteAccessContext`, `MonitorContext`.

### Real-time state flow

1. `useSessionsWebSocket` connects to `/ws/dashboard` with auto-reconnect
2. Server pushes typed messages: `sessions`, `workspace_locked`, `overlay_change`, `remote_access_status`, `monitor_event`, etc.
3. `SessionsProvider` distributes state across contexts
4. Components subscribe via hooks (`useSessions()`, `useSyncState()`, etc.)

The only polling is `useConnectionMonitor` (health check) and `useFloorManager`.

### Pending navigation

When spawning a session, the UI cannot navigate immediately because the session doesn't exist in WebSocket data yet. The pending navigation system stores a target, watches WebSocket updates, and navigates automatically when the target appears.

### Imperative redirects across async ops

Some flows call `navigate(...)` imperatively after an `await` (e.g. `disposeWorkspace()` → `navigate('/')`). If the user clicks elsewhere during the await, the unconditional post-await `navigate` yanks them off whatever page they deliberately went to. The dispose-redirect guard in `lib/navigation.ts` cancels that redirect when the user has navigated in the meantime.

- **Rule**: capture `location.key` immediately before the await; after the await resolves, navigate only if `locationUnchangedSince(captured)` is true.
- **Call sites today**: `WorkspaceHeader` Dispose button, `AppShell` Shift+W, `useSync` dispose-after-push.
- **The tracker is module-scoped and owned by `App.tsx` via `useLocationKeyTracker()`**, not by the caller. A caller-local ref freezes at the pre-navigation location when the page unmounts mid-await (whose key still equals the captured one), so the predicate would falsely pass and the user would still be yanked. The app root mounts once and re-renders on every navigation.
- **Render-time assignment, not an effect**: effects flush after paint, and a dispose resolving inside that window would compare against a stale key. Render-time assignment is idempotent under StrictMode.
- **Reactive page guards are unaffected** (`SessionDetailPage`'s session-missing redirect, `CommitGraphPage`/`DiffPage`/`SpawnPage`'s `!workspace → navigate('/')` checks). They run only while their page is mounted, so they cannot fire at a user who has already navigated away.
- **Trade-off — onto a dying sibling page**: navigating to a sibling page of the disposed workspace cancels the imperative redirect; the WebSocket broadcast then drops the workspace and the mounted guard fires home within one round-trip. Accepted in exchange for the rule staying trivially simple.
- **Trade-off — Back restores the same key**: `location.key` identifies a history _entry_, so away-and-back restores the original key and the redirect fires. Correct outcome (the user is back on a dead page; the reactive guard would send them home anyway, just one broadcast later).

When adding a new imperative redirect after an `await`, capture the key before the await and gate the `navigate` call on `locationUnchangedSince(captured)`.

### Transport abstraction

All network calls go through `lib/transport.ts`. Production uses native browser APIs. Tests substitute a mock transport via `setTransport()`.

## Routing

All routes are nested under `AppShell` (sidebar + `<Outlet />`). Workspace-scoped routes nest one level deeper, under the shared `WorkspaceView` layout route (see below).

| Path                                    | Page                          |
| --------------------------------------- | ----------------------------- |
| `/`                                     | HomePage                      |
| `/sessions/:sessionId`                  | SessionPage                   |
| `/spawn`                                | SpawnPage                     |
| `/diff/:workspaceId`                    | DiffPage                      |
| `/diff/:workspaceId/md/:filepath`       | MarkdownPreviewPage           |
| `/diff/:workspaceId/mmd/:filepath`      | MermaidPreviewPage            |
| `/diff/:workspaceId/img/:filepath`      | ImagePreviewPage              |
| `/diff/:workspaceId/html/:filepath`     | HtmlPreviewPage               |
| `/commits/:workspaceId`                 | CommitGraphPage               |
| `/commits/:workspaceId/:commitHash`     | CommitDetailPage              |
| `/preview/:workspaceId/:previewId`      | PreviewPage                   |
| `/resolve-conflict/:workspaceId/:tabId` | LinearSyncResolveConflictPage |
| `/config`                               | ConfigPage                    |
| `/environment`                          | EnvironmentPage               |
| `/overlays`                             | OverlayPage                   |
| `/personas`                             | PersonasListPage              |
| `/personas/create`                      | PersonaCreatePage             |
| `/personas/:personaId`                  | PersonaEditPage               |
| `/lore`                                 | LorePage                      |
| `/events`                               | EventsPage (dev mode)         |
| `/timelapse`                            | TimelapsePage                 |
| `/repofeed`                             | RepofeedPage                  |
| `/tips`                                 | TipsPage                      |

### Workspace view layout

Every workspace-scoped page renders inside one shared layout route, `WorkspaceView` (`components/WorkspaceView.tsx`). It resolves the workspace from the location and the dashboard snapshot, renders `WorkspaceHeader` and `SessionTabs` above the page content, and puts a `Suspense` boundary around the outlet.

```
AppShell
└── WorkspaceView            # pathless layout route
    ├── WorkspaceHeader      # workspace identity, branch, diff stats
    ├── SessionTabs          # session tabs + accessory tabs
    └── Suspense → Outlet    # the selected page's content
```

Workspace route paths are declared once in `lib/workspaceRoutes.ts` (`WORKSPACE_ROUTES`) and consumed by both `App.tsx` (the route declarations) and `WorkspaceView` (`matchWorkspaceRoute`), so the two cannot drift apart. Global pages (Home, Config, Logs, Flights, …) stay outside this layout and keep their own layouts. The spawn form is declared inside the layout route, but without a workspace it shows no header or tab bar and keeps its own heading.

| File                           | Responsibility                                                                   |
| ------------------------------ | -------------------------------------------------------------------------------- |
| `components/WorkspaceView.tsx` | Resolves the workspace, renders header and tabs, isolates loading of the outlet. |
| `lib/workspaceRoutes.ts`       | Single source of truth for workspace route paths.                                |
| `hooks/useRegisterPaste.ts`    | Lets a mounted session page hand its paste target to the tab bar.                |
| `components/SessionTabs.tsx`   | Selection, tab actions, visual state, paste interaction.                         |
| `routes/*Page.tsx`             | Tab content, page-specific loading and errors.                                   |

**Ownership split**

| Concern                                              | Owner                    |
| ---------------------------------------------------- | ------------------------ |
| Workspace header, tab bar, layout                    | `WorkspaceView`          |
| Tab content, data loading, errors, session lifecycle | the selected page        |
| Which tab is selected                                | the existing destination |

Selection is derived, never stored separately: `WorkspaceView` derives the workspace and the selected tab from `useLocation()` plus `useSessions()`. Session destinations resolve through session membership, workspace-scoped spawn through its `workspace_id` query parameter, accessory pages through their route parameter. A destination with no matching accessory record keeps its existing page and highlighting behavior.

**Why the Suspense boundary sits inside the view.** The lazy page modules are imported by the routes, and the boundary used to wrap the whole dashboard shell — a suspended module hid the shell with it. Moving the boundary into the content slot lets the header and tab bar paint first and the tab's content fill in afterwards, so the destination is visible while its code, chat history, or diff data is still loading. The boundary is keyed by page type (and by workspace for diff): switching page types starts a fresh boundary, while parameter changes within a page type keep the page mounted so its session and page lifecycles continue.

**Paste dispatch.** The tab bar's pastebin button needs the mounted session's input target, which the page owns. `WorkspaceView` publishes a `registerPaste(handler)` callback through the outlet context (`hooks/useRegisterPaste.ts`); a session page registers its handler on mount and unregisters on cleanup. The button stays disabled while no handler is registered, so a paste goes to nothing rather than to the session the user just left. Registrations are scoped to `location.key`, so a superseded destination cannot receive a paste.

**Navigation compatibility.** The shared view changes when the destination appears, never where it points:

| Entry or action                          | Required result                                                                                                                                        |
| ---------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Open a workspace from the nav helper     | The in-progress conflict tab when present; otherwise the first session in tab order; otherwise diff when there are changes, workspace spawn otherwise. |
| Fulfill a pending workspace navigation   | That path's first session in snapshot order, then its diff or spawn fallback.                                                                          |
| Open a session or accessory tab directly | That exact tab, preserving nested accessory matches and the most-specific active-tab rule.                                                             |
| Create a session or accessory tab        | The existing readiness gate and destination. Workspace chrome renders once navigation has selected a destination and the workspace is known.           |
| Close the active accessory tab           | The first session or Home. Closing an inactive accessory tab keeps the selection.                                                                      |
| The selected session disappears          | The existing snapshot gate and recovery order, including the helper's return destination, workspace recovery, and Home.                                |
| Reload, Back, Forward                    | The same workspace and selected tab, restored from the destination and the current snapshot.                                                           |

**Common modification patterns**

- To add a workspace page: add its path to `WORKSPACE_ROUTES`, declare the route under the `WorkspaceView` route group in `App.tsx`, and let the page render only its content — the shared view already supplies the header and tab bar.
- To let a page own the paste target: call `useRegisterPaste(handler)` with a stable handler.
- To change which tab is highlighted: change the selection rule in `SessionTabs` or the derivation in `WorkspaceView` — do not add a separate selection state.

## WebSocket connections

| Endpoint                   | Direction       | Purpose                                                               |
| -------------------------- | --------------- | --------------------------------------------------------------------- |
| `/ws/dashboard`            | Server → client | Session/workspace state, sync events, overlay changes, curator events |
| `/ws/terminal/{id}`        | Bidirectional   | Terminal I/O for a single session                                     |
| `/ws/markdown/{ws}/{path}` | Bidirectional   | Markdown editor: whole-document saves in, whole-document pushes out   |

## Architecture decisions

- **React Context over state management library.** Contexts are split to minimize re-renders. Complexity does not warrant Redux/Zustand.
- **WebSocket, not polling.** Session/workspace state arrives via `/ws/dashboard`. Instant updates, no unnecessary network traffic.
- **Class-based TerminalStream.** xterm.js has an imperative API with complex lifecycle. A class wrapper in `lib/terminalStream.ts` encapsulates this; `useTerminalStream` bridges to React.
- **No UI component library.** Total control over look and feel, smaller bundle, no lock-in.
- **CSS over CSS-in-JS.** Design tokens in CSS custom properties. No runtime CSS generation.
- **Pluggable transport.** `lib/transport.ts` allows tests to substitute mock fetch/WebSocket without mocking globals.
- **One shared workspace view, not a header per page.** Rendering `WorkspaceHeader` and `SessionTabs` inside each page made the destination wait for the page's code, chat history, or diff data before anything appeared. `WorkspaceView` owns the chrome and the page owns its content, so the destination is visible while it loads. The trade-off: pages must not render their own header, and the tab bar's reset behavior now comes from its `key` instead of a page remount.
- **Selection is derived from the destination, not stored.** The shared view computes the workspace and the selected tab from the location and the dashboard snapshot. A separate mutable selection state would drift from the URL and break reload, Back, and Forward.

## Gotchas

- **Never edit `types.generated.ts`.** Edit Go structs in `internal/api/contracts/`, then run `go run ./cmd/gen-types`.
- **Never call `window.fetch()` or `new WebSocket()` directly.** Use `transport.fetch()` and `transport.createWebSocket()` so tests can intercept.
- **Never run npm/vite directly.** Build via `go run ./cmd/build-dashboard`. Test via `./test.sh`.
- **Session/workspace state comes from WebSocket, not REST.** Don't add polling for data that's already broadcast.
- **Derived state belongs in render, not useEffect.** Compute derived values during render, not via `useEffect` + `setState`.
- **A workspace page must not render `WorkspaceHeader` or `SessionTabs`.** `WorkspaceView` already renders them; a page that renders its own produces two tab bars.
- **Add workspace route paths to `WORKSPACE_ROUTES`.** `App.tsx` declares the routes and `WorkspaceView` matches the location against the same table — a path added to only one of them silently loses the header and tab bar.
- **The tab bar's `key` controls when its popovers reset.** `tabBarKey` is `[workspaceId, pageKey, location.key-for-spawn]`; it reproduces the remounts that page-level rendering used to cause. Change it only alongside a deliberate change to when the tab bar may keep its state.
- **Don't move the `Suspense` boundary back up to the dashboard shell.** That is what made a loading page hide the whole dashboard.
- **The pastebin is disabled without a registered paste target.** That is deliberate: it means "the session you just chose is still loading", not "the feature is broken".
