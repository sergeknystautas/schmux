import { test, expect, type Page } from './coverage-fixture';
import { seedConfig, waitForHealthy, waitForDashboardLive } from './helpers';

// A user switches from one workspace to another, or to a workspace's diff tab,
// while the destination's chat history, page code, or diff data is still
// loading. The destination workspace's header and selected tab appear first,
// and the tab's content fills in afterwards. Every gate below is released by
// the test, so the assertions depend on the order of updates, not on timing.

const TS = '2026-01-01T00:00:00Z';

type Gate = { promise: Promise<void>; release: () => void };

function gate(): Gate {
  let release: () => void = () => {};
  const promise = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { promise, release };
}

function chatSession(workspaceId: string, suffix: string, nickname: string) {
  return {
    id: `${workspaceId}-${suffix}`,
    nickname,
    target: 'claude',
    kind: 'chat',
    running: true,
    branch: 'main',
    created_at: TS,
    attach_cmd: '',
  };
}

function diffTab(workspaceId: string) {
  return {
    id: `diff-${workspaceId}`,
    kind: 'diff',
    label: 'Diff',
    route: `/diff/${workspaceId}`,
    closable: true,
    created_at: TS,
  };
}

function workspace(letter: string, extra: Record<string, unknown> = {}) {
  const id = `nav-workspace-${letter}`;
  return {
    id,
    repo: 'nav',
    branch: `nav-branch-${letter}`,
    path: `/tmp/${id}`,
    sessions: [],
    tabs: [],
    ...extra,
  };
}

const SESSION_A = 'nav-workspace-a-chat';
const SESSION_B = 'nav-workspace-b-chat';

function baseWorkspaces() {
  const a = workspace('a', {
    sessions: [chatSession('nav-workspace-a', 'chat', 'Session A')],
    tabs: [diffTab('nav-workspace-a')],
    files_changed: 1,
    lines_added: 1,
  });
  const b = workspace('b', {
    sessions: [chatSession('nav-workspace-b', 'chat', 'Session B')],
    tabs: [diffTab('nav-workspace-b')],
    files_changed: 1,
    lines_added: 1,
  });
  return [a, b];
}

function historyFor(label: string) {
  return {
    type: 'history',
    protocol: 'claude-stream-json',
    records: [{ type: 'user_message', ts: TS, id: `${label}-user`, text: `History of ${label}` }],
  };
}

type Harness = {
  /** Sends a new dashboard snapshot on the open dashboard WebSocket. */
  pushSnapshot: (workspaces: unknown[]) => void;
  chatB: Gate;
  diffCode: Gate;
  diffData: Gate;
};

async function openDashboard(page: Page, workspaces: unknown[]): Promise<Harness> {
  await waitForHealthy();
  await seedConfig();
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.addInitScript((theme) => localStorage.setItem('schmux-theme', theme), 'light');

  const harness: Harness = {
    pushSnapshot: () => {},
    chatB: gate(),
    diffCode: gate(),
    diffData: gate(),
  };

  await page.routeWebSocket('**/ws/dashboard', (ws) => {
    ws.send(JSON.stringify({ type: 'sessions', workspaces }));
    harness.pushSnapshot = (next) =>
      ws.send(JSON.stringify({ type: 'sessions', workspaces: next }));
  });

  // Workspace B's history is held until released; every other chat replays at once.
  await page.routeWebSocket('**/ws/chat/*', (ws) => {
    const sessionId = new URL(ws.url()).pathname.split('/').pop() ?? '';
    const send = () => ws.send(JSON.stringify(historyFor(sessionId)));
    if (sessionId === SESSION_B) {
      void harness.chatB.promise.then(send);
    } else {
      send();
    }
  });

  // The Diff page's code and workspace B's diff response are held until released.
  await page.route('**/DiffPage-*.js', async (route) => {
    await harness.diffCode.promise;
    await route.continue();
  });
  await page.route('**/api/diff/*', async (route) => {
    const workspaceId = new URL(route.request().url()).pathname.split('/').pop() ?? '';
    if (workspaceId === 'nav-workspace-b') await harness.diffData.promise;
    await route.fulfill({
      json: {
        workspace_id: workspaceId,
        repo: 'nav',
        branch: 'main',
        files: [
          {
            new_path: 'notes.txt',
            old_path: 'notes.txt',
            status: 'modified',
            lines_added: 1,
            lines_removed: 0,
            is_binary: false,
          },
        ],
      },
    });
  });
  await page.route('**/api/diff-file/*', (route) =>
    route.fulfill({
      json: { workspace_id: 'nav', path: 'notes.txt', old_content: 'before', new_content: 'after' },
    })
  );
  return harness;
}

function header(page: Page, letter: string) {
  return page.locator('.app-header').filter({ hasText: `nav-branch-${letter}` });
}

function activeTab(page: Page) {
  return page.locator('.session-tab--active');
}

function sidebarWorkspace(page: Page, letter: string) {
  return page.locator('.nav-workspace__header').filter({ hasText: `nav-branch-${letter}` });
}

test.describe('Workspace navigation feedback', () => {
  test('shows the destination workspace and tab before its content loads', async ({ page }) => {
    const harness = await openDashboard(page, baseWorkspaces());
    await page.goto(`/sessions/${SESSION_A}`);
    await waitForDashboardLive(page);
    await expect(page.getByText('History of ' + SESSION_A)).toBeVisible();

    // Switch workspaces while workspace B's chat history is held.
    await sidebarWorkspace(page, 'b').click();
    await expect(page).toHaveURL(new RegExp(`/sessions/${SESSION_B}$`));
    await expect(header(page, 'b')).toBeVisible();
    await expect(activeTab(page)).toContainText('Session B');
    await expect(page.getByText('History of ' + SESSION_A)).toHaveCount(0);
    await expect(page.getByText('History of ' + SESSION_B)).toHaveCount(0);
    await expect(page.getByTestId('chat-loading-banner')).toBeVisible();

    harness.chatB.release();
    await expect(page.getByText('History of ' + SESSION_B)).toBeVisible();
    await expect(page.getByTestId('chat-loading-banner')).toHaveCount(0);
    await expect(activeTab(page)).toContainText('Session B');

    // Open the Diff tab while the page's code is held, then while its data is held.
    await page.locator('.session-tab--diff').click();
    await expect(page).toHaveURL(/\/diff\/nav-workspace-b$/);
    await expect(header(page, 'b')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');
    await expect(page.getByText('History of ' + SESSION_B)).toHaveCount(0);

    harness.diffCode.release();
    await expect(page.getByText('Loading diff...')).toBeVisible();
    await expect(header(page, 'b')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');

    harness.diffData.release();
    await expect(page.getByTestId('diff-file-list')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');
  });

  test('restores the workspace and tab for Back, Forward, reload, and direct links', async ({
    page,
  }) => {
    const harness = await openDashboard(page, baseWorkspaces());
    harness.chatB.release();
    harness.diffCode.release();
    harness.diffData.release();

    await page.goto(`/sessions/${SESSION_B}`);
    await waitForDashboardLive(page);
    await expect(page.getByText('History of ' + SESSION_B)).toBeVisible();
    await page.locator('.session-tab--diff').click();
    await expect(page.getByTestId('diff-file-list')).toBeVisible();

    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/sessions/${SESSION_B}$`));
    await expect(header(page, 'b')).toBeVisible();
    await expect(activeTab(page)).toContainText('Session B');
    await expect(page.getByText('History of ' + SESSION_B)).toBeVisible();

    await page.goForward();
    await expect(page).toHaveURL(/\/diff\/nav-workspace-b$/);
    await expect(header(page, 'b')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');
    await expect(page.getByTestId('diff-file-list')).toBeVisible();

    await page.reload();
    await expect(header(page, 'b')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');
    await expect(page.getByTestId('diff-file-list')).toBeVisible();

    await page.goto(`/sessions/${SESSION_A}`);
    await expect(header(page, 'a')).toBeVisible();
    await expect(activeTab(page)).toContainText('Session A');

    await page.goto('/diff/nav-workspace-a');
    await expect(header(page, 'a')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');
  });

  test('opens each workspace on the same destination as before', async ({ page }) => {
    const conflictRoute = '/resolve-conflict/nav-workspace-f/conflict-tab-f';
    const workspaces = [
      ...baseWorkspaces(),
      workspace('c', {
        sessions: [
          chatSession('nav-workspace-c', 'one', 'Session C1'),
          chatSession('nav-workspace-c', 'two', 'Session C2'),
        ],
      }),
      workspace('d', { lines_added: 3, files_changed: 1, tabs: [diffTab('nav-workspace-d')] }),
      workspace('e'),
      workspace('f', {
        sessions: [chatSession('nav-workspace-f', 'chat', 'Session F')],
        tabs: [
          {
            id: 'conflict-tab-f',
            kind: 'resolve-conflict',
            label: 'Conflict',
            route: conflictRoute,
            closable: false,
            meta: { hash: 'abc1234' },
            created_at: TS,
          },
        ],
        resolve_conflicts: [
          {
            type: 'linear_sync_resolve_conflict',
            workspace_id: 'nav-workspace-f',
            status: 'in_progress',
            hash: 'abc1234',
            started_at: TS,
            steps: [],
          },
        ],
      }),
    ];
    const harness = await openDashboard(page, workspaces);
    harness.chatB.release();
    harness.diffCode.release();
    harness.diffData.release();
    // Workspace C's stored tab order puts its second session first.
    await page.addInitScript(() =>
      localStorage.setItem(
        'schmux:tab-order:nav-workspace-c',
        JSON.stringify(['nav-workspace-c-two', 'nav-workspace-c-one'])
      )
    );

    await page.goto('/');
    await waitForDashboardLive(page);

    await sidebarWorkspace(page, 'c').click();
    await expect(page).toHaveURL(/\/sessions\/nav-workspace-c-two$/);
    await expect(header(page, 'c')).toBeVisible();
    await expect(activeTab(page)).toContainText('Session C2');

    await sidebarWorkspace(page, 'd').click();
    await expect(page).toHaveURL(/\/diff\/nav-workspace-d$/);
    await expect(header(page, 'd')).toBeVisible();
    await expect(activeTab(page)).toContainText('1 file changed');

    await sidebarWorkspace(page, 'e').click();
    await expect(page).toHaveURL(/\/spawn\?workspace_id=nav-workspace-e$/);
    await expect(header(page, 'e')).toBeVisible();
    await expect(activeTab(page)).toContainText('Spawning...');

    await sidebarWorkspace(page, 'f').click();
    await expect(page).toHaveURL(new RegExp(`${conflictRoute}$`));
    await expect(header(page, 'f')).toBeVisible();
    await expect(activeTab(page)).toContainText('Conflict');
  });

  test('recovers to the remaining session when the open session disappears', async ({ page }) => {
    const group = (suffixes: string[]) =>
      workspace('g', {
        sessions: suffixes.map((suffix) =>
          chatSession('nav-workspace-g', suffix, `Session ${suffix}`)
        ),
      });
    const harness = await openDashboard(page, [group(['one', 'two'])]);
    await page.goto('/sessions/nav-workspace-g-one');
    await waitForDashboardLive(page);
    await expect(activeTab(page)).toContainText('Session one');

    harness.pushSnapshot([group(['two'])]);
    await expect(page).toHaveURL(/\/sessions\/nav-workspace-g-two$/);
    await expect(header(page, 'g')).toBeVisible();
    await expect(activeTab(page)).toContainText('Session two');
  });

  test('keeps pages outside a workspace free of workspace controls', async ({ page }) => {
    await openDashboard(page, baseWorkspaces());
    await page.goto('/spawn');
    await waitForDashboardLive(page);
    await expect(page.getByText('What do you want me to do?')).toBeVisible();
    await expect(page.locator('.session-tabs')).toHaveCount(0);
    await expect(header(page, 'a')).toHaveCount(0);

    await page.goto('/tips');
    await expect(page.locator('.session-tabs')).toHaveCount(0);
  });
});
