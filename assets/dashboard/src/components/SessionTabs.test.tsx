import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render, screen, act } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import SessionTabs from './SessionTabs';
import type { SessionResponse, WorkspaceResponse, ConfigResponse } from '../lib/types';

// ---- Context mocks ----

vi.mock('./ToastProvider', () => ({
  useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));

vi.mock('./ModalProvider', () => ({
  useModal: () => ({ alert: vi.fn(), confirm: vi.fn().mockResolvedValue(null) }),
}));

vi.mock('../contexts/SessionsContext', () => ({
  useSessions: () => ({
    waitForSession: vi.fn().mockResolvedValue(undefined),
    ackSession: vi.fn(),
  }),
}));

// Controlled per-test via mockConfig variable
let mockConfig: { config: Partial<ConfigResponse> } = { config: {} };
vi.mock('../contexts/ConfigContext', () => ({
  useConfig: () => mockConfig,
}));

// Controlled per-test via mockSyncState variable
let mockWorkspaceLockStates: Record<string, { locked: boolean }> = {};
vi.mock('../contexts/SyncContext', () => ({
  useSyncState: () => ({
    linearSyncResolveConflictStates: {},
    clearLinearSyncResolveConflictState: vi.fn(),
    workspaceLockStates: mockWorkspaceLockStates,
    syncResultEvents: [],
    clearSyncResultEvents: vi.fn(),
  }),
}));

vi.mock('../contexts/KeyboardContext', () => ({
  useKeyboardMode: () => ({
    setContext: vi.fn(),
    clearContext: vi.fn(),
    registerAction: vi.fn(),
    unregisterAction: vi.fn(),
  }),
}));

// ---- Factories ----

function makeSession(id: string, overrides: Partial<SessionResponse> = {}): SessionResponse {
  return {
    id,
    target: `target-${id}`,
    branch: 'main',
    created_at: '2026-01-01T00:00:00Z',
    running: true,
    attach_cmd: `tmux -L schmux attach -t "=${id}"`,
    ...overrides,
  };
}

function makeWorkspace(overrides: Partial<WorkspaceResponse> = {}): WorkspaceResponse {
  return {
    id: 'ws-1',
    repo: 'git@github.com:test/repo.git',
    repo_name: 'test-repo',
    branch: 'main',
    path: '/tmp/ws',
    session_count: 0,
    sessions: [],
    ahead: 0,
    behind: 0,
    lines_added: 0,
    lines_removed: 0,
    files_changed: 0,
    ...overrides,
  };
}

// ---- matchMedia helpers ----

function mockMatchMediaDesktop() {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: true,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }),
  });
}

function mockMatchMediaMobile() {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: (query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }),
  });
}

// Restore the setupTests stub after each test that overrides it
const originalMatchMedia = window.matchMedia;
afterEach(() => {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    value: originalMatchMedia,
  });
  localStorage.clear();
});

// ---- Render helper ----

async function renderTabs(
  sessions: SessionResponse[],
  workspace?: WorkspaceResponse,
  extraProps: Partial<Parameters<typeof SessionTabs>[0]> = {}
) {
  await act(async () => {
    render(
      <MemoryRouter>
        <SessionTabs sessions={sessions} workspace={workspace} {...extraProps} />
      </MemoryRouter>
    );
  });
}

// ---- Tests ----

describe('SessionTabs', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    localStorage.clear();
    mockWorkspaceLockStates = {};
    mockConfig = { config: {} };
  });

  describe('DndContext — desktop + unlocked + workspace present', () => {
    it('renders sortable items with aria-roledescription when desktop, unlocked, workspace present', async () => {
      mockMatchMediaDesktop();
      const sessions = [makeSession('s1'), makeSession('s2')];
      const workspace = makeWorkspace({ sessions });

      await renderTabs(sessions, workspace);

      // dnd-kit adds aria-roledescription="sortable" to SortableContext items
      const sortableItems = screen.getAllByRole('button', {
        // The SortableSessionTab sets role="button" and dnd-kit adds aria-roledescription
      });

      // At least the session tabs should be present
      expect(sortableItems.length).toBeGreaterThan(0);

      // dnd-kit adds aria-roledescription="sortable" to useSortable items
      const sortableElements = document.querySelectorAll('[aria-roledescription="sortable"]');
      expect(sortableElements.length).toBe(2);
    });
  });

  describe('signed-out indicator', () => {
    it('shows the signed-out line in the nudge row for a signed-out chat session', async () => {
      mockMatchMediaDesktop();
      const sessions = [makeSession('s1', { kind: 'chat', signed_out: true })];
      await renderTabs(sessions, makeWorkspace({ sessions }));
      expect(screen.getByText('🪪 Signed out')).toBeInTheDocument();
    });

    it('shows no indicator when the flag is clear', async () => {
      mockMatchMediaDesktop();
      const sessions = [makeSession('s1', { kind: 'chat', signed_out: false })];
      await renderTabs(sessions, makeWorkspace({ sessions }));
      expect(screen.queryByText('🪪 Signed out')).not.toBeInTheDocument();
    });

    it('replaces the nudge text while signed out', async () => {
      mockMatchMediaDesktop();
      const sessions = [
        makeSession('s1', {
          kind: 'chat',
          signed_out: true,
          nudge_state: 'Needs Input',
          nudge_summary: 'waiting for your choice',
        }),
      ];
      await renderTabs(sessions, makeWorkspace({ sessions }));
      expect(screen.getByText('🪪 Signed out')).toBeInTheDocument();
      expect(screen.queryByText(/⛔️/)).not.toBeInTheDocument();
    });
  });

  describe('DndContext — NOT rendered when isLocked', () => {
    it('does not render sortable attributes when workspace is locked', async () => {
      mockMatchMediaDesktop();

      // Set the lock state for workspace ws-1 via the mutable variable read by the mock
      mockWorkspaceLockStates = { 'ws-1': { locked: true } };

      const sessions = [makeSession('s1'), makeSession('s2')];
      const workspace = makeWorkspace({ sessions });

      await renderTabs(sessions, workspace);

      const sortableElements = document.querySelectorAll('[aria-roledescription="sortable"]');
      expect(sortableElements.length).toBe(0);
    });
  });

  describe('DndContext — NOT rendered on mobile viewport', () => {
    it('does not render sortable attributes when matchMedia returns mobile (matches: false)', async () => {
      // setupTests.ts provides a matchMedia mock where matches: false by default
      // so no override needed here — just use the default mobile stub
      mockMatchMediaMobile();

      const sessions = [makeSession('s1'), makeSession('s2')];
      const workspace = makeWorkspace({ sessions });

      await renderTabs(sessions, workspace);

      const sortableElements = document.querySelectorAll('[aria-roledescription="sortable"]');
      expect(sortableElements.length).toBe(0);
    });
  });

  describe('DndContext — NOT rendered without workspace', () => {
    it('does not render sortable attributes when no workspace prop is provided', async () => {
      mockMatchMediaDesktop();

      const sessions = [makeSession('s1'), makeSession('s2')];

      // No workspace passed
      await renderTabs(sessions, undefined);

      const sortableElements = document.querySelectorAll('[aria-roledescription="sortable"]');
      expect(sortableElements.length).toBe(0);
    });
  });

  describe('Non-session elements are outside SortableContext', () => {
    it('Spawning tab (activeSpawnTab) does not have sortable attributes', async () => {
      mockMatchMediaDesktop();
      const sessions = [makeSession('s1')];
      const workspace = makeWorkspace({ sessions });

      await renderTabs(sessions, workspace, { activeSpawnTab: true });

      // The Spawning... tab should be rendered
      const spawningTab = screen.getByText('Spawning...');
      expect(spawningTab).toBeInTheDocument();

      // Its parent element should NOT have aria-roledescription="sortable"
      const spawningContainer = spawningTab.closest('[aria-roledescription="sortable"]');
      expect(spawningContainer).toBeNull();
    });

    it('Add button does not have sortable attributes', async () => {
      mockMatchMediaDesktop();
      const sessions = [makeSession('s1')];
      const workspace = makeWorkspace({ sessions });

      await renderTabs(sessions, workspace);

      const addButton = screen.getByLabelText('Spawn new session');
      expect(addButton).toBeInTheDocument();

      // The add button itself should NOT have aria-roledescription="sortable"
      expect(addButton.getAttribute('aria-roledescription')).not.toBe('sortable');

      // Nor any ancestor
      const sortableAncestor = addButton.closest('[aria-roledescription="sortable"]');
      expect(sortableAncestor).toBeNull();
    });
  });

  describe('xterm title display', () => {
    it('shows xterm_title when no nickname is set', async () => {
      mockMatchMediaMobile();
      const sessions = [makeSession('s1', { xterm_title: 'claude > Working' })];
      await renderTabs(sessions);

      expect(screen.getByText('claude > Working')).toBeInTheDocument();
    });

    it('prefers nickname over xterm_title', async () => {
      mockMatchMediaMobile();
      const sessions = [
        makeSession('s1', { nickname: 'my-agent', xterm_title: 'claude > Working' }),
      ];
      await renderTabs(sessions);

      expect(screen.getByText('my-agent')).toBeInTheDocument();
      expect(screen.queryByText('claude > Working')).not.toBeInTheDocument();
    });

    it('falls back to target when neither nickname nor xterm_title is set', async () => {
      mockMatchMediaMobile();
      const sessions = [makeSession('s1')];
      await renderTabs(sessions);

      expect(screen.getByText('target-s1')).toBeInTheDocument();
    });

    it('shows xterm_title in sortable tabs (desktop)', async () => {
      mockMatchMediaDesktop();
      const sessions = [makeSession('s1', { xterm_title: 'agent status' })];
      const workspace = makeWorkspace({ sessions });
      await renderTabs(sessions, workspace);

      expect(screen.getByText('agent status')).toBeInTheDocument();
    });
  });

  describe('resolve-conflict tab badges', () => {
    it('shows in-progress spinner from workspace resolve_conflicts state', async () => {
      mockMatchMediaMobile();
      const workspace = makeWorkspace({
        tabs: [
          {
            id: 'sys-resolve-conflict-abcdef1',
            kind: 'resolve-conflict',
            label: 'Conflict abcdef1',
            route: '/resolve-conflict/ws-1/sys-resolve-conflict-abcdef1',
            closable: false,
            meta: { hash: 'abcdef1' },
            created_at: new Date().toISOString(),
          },
        ],
        resolve_conflicts: [
          {
            type: 'linear_sync_resolve_conflict',
            workspace_id: 'ws-1',
            status: 'in_progress',
            hash: 'abcdef1',
            started_at: new Date().toISOString(),
            steps: [],
          },
        ],
      });

      await renderTabs([], workspace);

      expect(document.querySelector('.spinner.spinner--small')).not.toBeNull();
    });
  });

  describe('Accessory tabs respect workspace lock', () => {
    function workspaceWithDiffAndConflictTab(): WorkspaceResponse {
      return makeWorkspace({
        id: 'ws-1',
        lines_added: 4,
        lines_removed: 2,
        files_changed: 3,
        tabs: [
          {
            id: 'sys-diff',
            kind: 'diff',
            label: 'diff',
            route: '/diff/ws-1',
            closable: false,
            created_at: new Date().toISOString(),
          },
          {
            id: 'sys-resolve-conflict-abcdef1',
            kind: 'resolve-conflict',
            label: 'Conflict abcdef1',
            route: '/resolve-conflict/ws-1/sys-resolve-conflict-abcdef1',
            closable: true,
            meta: { hash: 'abcdef1' },
            created_at: new Date().toISOString(),
          },
        ],
      });
    }

    it('disables accessory tabs via tabIndex=-1 and disabled class when workspace is locked (desktop)', async () => {
      mockMatchMediaDesktop();
      mockWorkspaceLockStates = { 'ws-1': { locked: true } };
      const workspace = workspaceWithDiffAndConflictTab();

      await renderTabs([], workspace);

      const accessoryTabs = document.querySelectorAll('.session-tab--diff');
      expect(accessoryTabs.length).toBe(2);
      accessoryTabs.forEach((tab) => {
        expect(tab.getAttribute('tabindex')).toBe('-1');
        expect(tab.className).toContain('session-tab--disabled');
      });
    });

    it('disables accessory tabs when workspace is locked (mobile)', async () => {
      mockMatchMediaMobile();
      mockWorkspaceLockStates = { 'ws-1': { locked: true } };
      const workspace = workspaceWithDiffAndConflictTab();

      await renderTabs([], workspace);

      const accessoryTabs = document.querySelectorAll('.session-tab--diff');
      expect(accessoryTabs.length).toBe(2);
      accessoryTabs.forEach((tab) => {
        expect(tab.getAttribute('tabindex')).toBe('-1');
        expect(tab.className).toContain('session-tab--disabled');
      });
    });

    it('leaves accessory tabs enabled when workspace is not locked', async () => {
      mockMatchMediaDesktop();
      const workspace = workspaceWithDiffAndConflictTab();

      await renderTabs([], workspace);

      const accessoryTabs = document.querySelectorAll('.session-tab--diff');
      expect(accessoryTabs.length).toBe(2);
      accessoryTabs.forEach((tab) => {
        expect(tab.getAttribute('tabindex')).toBe('0');
        expect(tab.className).not.toContain('session-tab--disabled');
      });
    });
  });

  describe('Tab order from localStorage', () => {
    it('renders session tabs in custom order from localStorage', async () => {
      mockMatchMediaDesktop();
      // Store order: c, b, a
      localStorage.setItem('schmux:tab-order:ws-1', JSON.stringify(['c', 'b', 'a']));

      const sessionA = makeSession('a', { nickname: 'Alpha' });
      const sessionB = makeSession('b', { nickname: 'Bravo' });
      const sessionC = makeSession('c', { nickname: 'Charlie' });
      const sessions = [sessionA, sessionB, sessionC];
      const workspace = makeWorkspace({ id: 'ws-1', sessions });

      await renderTabs(sessions, workspace);

      const tabs = document.querySelectorAll('[aria-roledescription="sortable"]');
      expect(tabs).toHaveLength(3);

      // Verify order: Charlie (c), Bravo (b), Alpha (a)
      const tabNames = Array.from(tabs).map((tab) => {
        const nameEl = tab.querySelector('.session-tab__name');
        return nameEl?.textContent ?? '';
      });
      expect(tabNames).toEqual(['Charlie', 'Bravo', 'Alpha']);
    });
  });

  describe('Pastebin dropdown — global + repo clips', () => {
    async function openPastebinMenu() {
      const user = userEvent.setup();
      const button = screen.getByLabelText('Pastebin');
      await user.click(button);
    }

    function menuItems(): string[] {
      const items = document.querySelectorAll('[role="menuitem"]');
      return Array.from(items).map((item) => {
        const label = item.querySelector('span');
        return label?.textContent ?? '';
      });
    }

    it('shows global clips followed by repository clips', async () => {
      mockConfig = {
        config: { pastebin: ['global one', 'global two'] },
      };
      const sessions = [makeSession('s1')];
      const workspace = makeWorkspace({
        sessions,
        pastebin: ['repo one', 'repo two'],
      });

      await renderTabs(sessions, workspace, { currentSessionId: 's1', onPaste: vi.fn() });
      await openPastebinMenu();

      expect(menuItems()).toEqual(['global one', 'global two', 'repo one', 'repo two']);
    });

    it('dedupes exact duplicate clips across global and repo', async () => {
      mockConfig = {
        config: { pastebin: ['shared', 'only global'] },
      };
      const sessions = [makeSession('s1')];
      const workspace = makeWorkspace({
        sessions,
        pastebin: ['shared', 'only repo'],
      });

      await renderTabs(sessions, workspace, { currentSessionId: 's1', onPaste: vi.fn() });
      await openPastebinMenu();

      expect(menuItems()).toEqual(['shared', 'only global', 'only repo']);
    });

    it('falls back to global-only behavior when workspace has no pastebin field', async () => {
      mockConfig = {
        config: { pastebin: ['global one', 'global two'] },
      };
      const sessions = [makeSession('s1')];
      const workspace = makeWorkspace({ sessions }); // no pastebin field

      await renderTabs(sessions, workspace, { currentSessionId: 's1', onPaste: vi.fn() });
      await openPastebinMenu();

      expect(menuItems()).toEqual(['global one', 'global two']);
    });

    it('passes the exact multiline repository clip content to onPaste', async () => {
      const user = userEvent.setup();
      mockConfig = { config: { pastebin: [] } };
      const multiline = '  first line\n    indented second line\nlast';
      const sessions = [makeSession('s1')];
      const workspace = makeWorkspace({
        sessions,
        pastebin: [multiline],
      });
      const onPaste = vi.fn();

      await renderTabs(sessions, workspace, {
        currentSessionId: 's1',
        onPaste,
      });
      await openPastebinMenu();

      // The visible menu label is the first line (truncated); click it.
      await user.click(screen.getByText('first line'));

      expect(onPaste).toHaveBeenCalledTimes(1);
      expect(onPaste).toHaveBeenCalledWith(multiline);
    });
  });
});
