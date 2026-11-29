import React, { use, useCallback, useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes, useLocation, useNavigate, useParams } from 'react-router';
import WorkspaceView from './WorkspaceView';
import { useRegisterPaste } from '../hooks/useRegisterPaste';
import type { WorkspaceResponse } from '../lib/types';

// The snapshot the mocked SessionsContext serves.
const sessionsState = vi.hoisted(() => ({
  current: {
    workspaces: [] as unknown[],
    sessionsById: {} as Record<string, unknown>,
    loading: false,
    waitForSession: () => Promise.resolve(true),
  },
}));

vi.mock('../contexts/SessionsContext', () => ({
  useSessions: () => sessionsState.current,
}));
vi.mock('../contexts/SyncContext', () => ({
  useSyncState: () => ({ workspaceLockStates: {}, linearSyncResolveConflictStates: {} }),
}));
vi.mock('../contexts/ConfigContext', () => ({
  useConfig: () => ({ config: {} }),
}));
vi.mock('../contexts/KeyboardContext', () => ({
  useKeyboardMode: () => ({
    setContext: vi.fn(),
    clearContext: vi.fn(),
    registerAction: vi.fn(),
    unregisterAction: vi.fn(),
  }),
}));
vi.mock('./ToastProvider', () => ({
  useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock('./ModalProvider', () => ({
  useModal: () => ({ alert: vi.fn(), confirm: vi.fn() }),
}));
// The header's own behavior has its own tests; here it only has to show which
// workspace the layout resolved.
vi.mock('./WorkspaceHeader', () => ({
  default: ({ workspace }: { workspace: { id: string } }) => (
    <div data-testid="workspace-header">{workspace.id}</div>
  ),
}));

// A page suspends on `promise` until released. Once released it renders at once,
// including on a first render, which React would otherwise suspend for one tick.
function deferred() {
  let resolve: () => void = () => {};
  const promise = new Promise<void>((res) => {
    resolve = res;
  });
  const gate = {
    promise,
    released: false,
    release: () => {
      gate.released = true;
      resolve();
    },
  };
  return gate;
}

// Outlet pages. Each records what the tab bar's paste action reaches.
let chatPastes: string[] = [];
let terminalPastes: string[] = [];
let terminalFocuses = 0;
let terminalLoad = deferred();
let diffLoad = deferred();
let secondDiffLoad = deferred();

function ChatPage() {
  const handlePaste = useCallback((content: string) => chatPastes.push(content), []);
  useRegisterPaste(handlePaste);
  return <div data-testid="page-chat" />;
}

function TerminalPage() {
  if (!terminalLoad.released) use(terminalLoad.promise);
  const handlePaste = useCallback((content: string) => {
    terminalPastes.push(content);
    terminalFocuses += 1;
  }, []);
  useRegisterPaste(handlePaste);
  return <div data-testid="page-terminal" />;
}

function SessionPage() {
  const { sessionId } = useParams();
  const sessions = sessionsState.current.sessionsById as Record<string, { kind?: string }>;
  return sessions[sessionId ?? '']?.kind === 'chat' ? <ChatPage /> : <TerminalPage />;
}

function DiffPage() {
  const { workspaceId } = useParams();
  const [mountedWorkspaceId] = useState(workspaceId);
  const load = workspaceId === 'ws-b' ? secondDiffLoad : diffLoad;
  if (!load.released) use(load.promise);
  return <div data-testid="page-diff">{mountedWorkspaceId}</div>;
}

function SpawnPage() {
  return <div data-testid="page-spawn" />;
}

function FreshSpawnLocationKey() {
  return <SpawnPage key={useLocation().key} />;
}

let navigate: ReturnType<typeof useNavigate> = () => {};
function CaptureNavigate() {
  navigate = useNavigate();
  return null;
}

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <CaptureNavigate />
      <Routes>
        <Route element={<WorkspaceView />}>
          <Route path="/sessions/:sessionId" element={<SessionPage />} />
          <Route path="/diff/:workspaceId" element={<DiffPage />} />
          <Route path="/spawn" element={<FreshSpawnLocationKey />} />
        </Route>
        <Route path="/" element={<div data-testid="page-home" />} />
      </Routes>
    </MemoryRouter>
  );
}

function makeSession(id: string, nickname: string, kind?: 'chat') {
  return {
    id,
    nickname,
    kind,
    target: 'claude',
    branch: 'main',
    created_at: '2026-01-01T00:00:00Z',
    running: true,
    attach_cmd: `tmux attach -t ${id}`,
  };
}

function makeWorkspace(overrides: Partial<WorkspaceResponse> = {}): WorkspaceResponse {
  return {
    id: 'ws-a',
    repo: 'git@github.com:test/repo.git',
    repo_name: 'test-repo',
    branch: 'main',
    path: '/tmp/ws-a',
    session_count: 0,
    sessions: [],
    pastebin: ['pasted text'],
    ahead: 0,
    behind: 0,
    lines_added: 0,
    lines_removed: 0,
    files_changed: 0,
    ...overrides,
  };
}

function serve(workspace: WorkspaceResponse, loading = false, others: WorkspaceResponse[] = []) {
  sessionsState.current = {
    ...sessionsState.current,
    workspaces: [workspace, ...others],
    sessionsById: Object.fromEntries(
      workspace.sessions.map((s) => [s.id, { ...s, workspace_id: workspace.id }])
    ),
    loading,
  };
}

function activeTab() {
  return document.querySelector('.session-tab--active');
}

async function pasteFromPastebin() {
  await userEvent.click(screen.getByLabelText('Pastebin'));
  await userEvent.click(screen.getByRole('menuitem', { name: 'pasted text' }));
}

beforeEach(() => {
  chatPastes = [];
  terminalPastes = [];
  terminalFocuses = 0;
  terminalLoad = deferred();
  diffLoad = deferred();
  secondDiffLoad = deferred();
});

afterEach(() => {
  cleanup();
  localStorage.clear();
});

describe('WorkspaceView', () => {
  it('replaces the old diff when switching to a workspace whose diff is pending', async () => {
    serve(makeWorkspace(), false, [makeWorkspace({ id: 'ws-b' })]);
    diffLoad.release();
    renderAt('/diff/ws-a');
    expect(await screen.findByTestId('page-diff')).toHaveTextContent('ws-a');

    await act(async () => {
      void navigate('/diff/ws-b');
    });
    expect(screen.getByTestId('workspace-header')).toHaveTextContent('ws-b');
    expect(screen.queryByTestId('page-diff')).not.toBeInTheDocument();

    await act(async () => {
      secondDiffLoad.release();
    });
    expect(screen.getByTestId('page-diff')).toHaveTextContent('ws-b');
  });

  it('resolves the workspace and active tab for an encoded session link', async () => {
    serve(makeWorkspace({ sessions: [makeSession('chat-1', 'Chat One', 'chat')] }));
    renderAt('/sessions/chat-%31');

    expect(await screen.findByTestId('page-chat')).toBeInTheDocument();
    expect(screen.getByTestId('workspace-header')).toHaveTextContent('ws-a');
    expect(activeTab()).toHaveTextContent('Chat One');
  });

  it('shows one header and tab bar, with no invented highlight, for an accessory page that has no tab record', async () => {
    serve(makeWorkspace({ sessions: [makeSession('s-1', 'Agent')] }));
    diffLoad.release();
    renderAt('/diff/ws-a');

    expect(await screen.findByTestId('page-diff')).toBeInTheDocument();
    expect(screen.getAllByTestId('workspace-header')).toHaveLength(1);
    expect(document.querySelectorAll('.session-tabs')).toHaveLength(1);
    expect(activeTab()).toBeNull();
  });

  it('keeps the spawn tab selected for a form scoped to a known workspace', () => {
    serve(makeWorkspace({ sessions: [makeSession('s-1', 'Agent')] }));
    renderAt('/spawn?workspace_id=ws-a');

    expect(screen.getByTestId('workspace-header')).toHaveTextContent('ws-a');
    expect(activeTab()).toHaveTextContent('Spawning...');
    expect(screen.getByTestId('page-spawn')).toBeInTheDocument();
  });

  it('shows no workspace controls for a fresh spawn', () => {
    serve(makeWorkspace({ sessions: [makeSession('s-1', 'Agent')] }));
    renderAt('/spawn');

    expect(screen.getByTestId('page-spawn')).toBeInTheDocument();
    expect(screen.queryByTestId('workspace-header')).not.toBeInTheDocument();
    expect(document.querySelector('.session-tabs')).toBeNull();
  });

  it('waits for the snapshot before showing controls for a scoped spawn', () => {
    serve(makeWorkspace({ sessions: [makeSession('s-1', 'Agent')] }), true);
    renderAt('/spawn?workspace_id=ws-a');

    expect(screen.getByTestId('page-spawn')).toBeInTheDocument();
    expect(screen.queryByTestId('workspace-header')).not.toBeInTheDocument();
  });

  it('stops pasting into the chat composer once its terminal destination is selected, and pastes into the terminal after release', async () => {
    serve(
      makeWorkspace({
        sessions: [makeSession('chat-1', 'Chat One', 'chat'), makeSession('term-1', 'Term One')],
      })
    );
    renderAt('/sessions/chat-1');
    expect(await screen.findByTestId('page-chat')).toBeInTheDocument();
    await pasteFromPastebin();
    expect(chatPastes).toEqual(['pasted text']);

    // Switch to the terminal while its page is still loading.
    await act(async () => {
      void navigate('/sessions/term-1');
    });
    expect(screen.queryByTestId('page-chat')).not.toBeInTheDocument();
    expect(activeTab()).toHaveTextContent('Term One');
    expect(screen.getByLabelText('Pastebin')).toBeDisabled();
    expect(chatPastes).toEqual(['pasted text']);
    expect(terminalPastes).toEqual([]);

    await act(async () => {
      terminalLoad.release();
    });
    expect(await screen.findByTestId('page-terminal')).toBeInTheDocument();
    expect(activeTab()).toHaveTextContent('Term One');
    await pasteFromPastebin();
    expect(terminalPastes).toEqual(['pasted text']);
    expect(terminalFocuses).toBe(1);
    expect(chatPastes).toEqual(['pasted text']);
  });

  it('keeps the latest destination when Back returns before an earlier tab finishes loading', async () => {
    serve(makeWorkspace({ sessions: [makeSession('chat-1', 'Chat One', 'chat')] }));
    renderAt('/sessions/chat-1');
    expect(await screen.findByTestId('page-chat')).toBeInTheDocument();

    await act(async () => {
      void navigate('/diff/ws-a');
    });
    expect(screen.queryByTestId('page-chat')).not.toBeInTheDocument();
    await act(async () => {
      void navigate(-1);
    });
    expect(await screen.findByTestId('page-chat')).toBeInTheDocument();

    await act(async () => {
      diffLoad.release();
    });
    expect(screen.getByTestId('page-chat')).toBeInTheDocument();
    expect(screen.queryByTestId('page-diff')).not.toBeInTheDocument();
    expect(activeTab()).toHaveTextContent('Chat One');
  });
});
