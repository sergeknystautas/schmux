# See the destination workspace as soon as you navigate to it

A user switches from one workspace to another, or to a workspace's diff tab,
while the destination's chat history, page code, or diff data is still
loading. The destination workspace's header and selected tab appear first, and
the tab's content fills in afterwards.

## Preconditions

- The isolated scenario daemon serves the real dashboard.
- The dashboard WebSocket replays controlled workspace snapshots:
  - workspace A and workspace B each have one chat session and a diff tab;
  - workspace C has two chat sessions with a custom tab order stored in the browser;
  - workspace D has no sessions and uncommitted changes;
  - workspace E has no sessions and no changes;
  - workspace F has a chat session and an in-progress conflict resolution tab;
  - workspace G has two chat sessions and later drops one of them.
- Workspace B's chat WebSocket holds its history until the test releases it.
- The Diff page's code and workspace B's diff response are held until the test
  releases them.
- Run in light theme with reduced motion enabled.

## Verifications

- Choosing workspace B in the sidebar while its chat history is held shows
  workspace B's header with its session tab selected and none of workspace A's
  transcript. Releasing the history shows workspace B's transcript in the
  already-selected tab.
- Choosing workspace B's diff tab while the Diff page's code is held shows
  workspace B's header with the Diff tab selected and no chat content.
  Releasing the code, then the diff response, fills in the file list in the
  same selected tab.
- Back returns to workspace B's chat tab and Forward returns to the Diff tab,
  each with its header and selected tab. Reloading the Diff tab and opening a
  session or diff link directly each show the matching workspace and tab.
- Choosing a workspace from the sidebar opens its custom-order first session,
  its in-progress conflict tab before its sessions, its diff when it has no
  sessions but has changes, and its spawn form when it has neither.
- When the open session disappears from a later snapshot, the user lands on
  the workspace's remaining session.
- A page outside a workspace, such as the spawn form without a workspace,
  shows no workspace header or tab bar.
