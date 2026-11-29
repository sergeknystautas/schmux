import React from 'react';
import { describe, it, expect, vi, beforeEach } from 'vitest';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter, Outlet, useNavigate } from 'react-router';
import type { Features } from './lib/types.generated';
import type { WorkspaceResponse } from './lib/types';

// The snapshot the mocked SessionsContext serves. Tests that need workspaces
// replace `current`; every other test sees an empty dashboard.
const sessionsState = vi.hoisted(() => ({
  current: {
    workspaces: [] as unknown[],
    sessionsById: {} as Record<string, unknown>,
    loading: false,
    connected: true,
    waitForSession: () => Promise.resolve(true),
  },
}));

// Holds the lazy DiffPage module until the test releases it.
const diffModule = vi.hoisted(() => {
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { gate, release: () => release() };
});

// Mutable mock for FeaturesContext so each test can flip individual flags.
const mockFeatures: Features = {
  tunnel: true,
  github: true,
  telemetry: true,
  update: true,
  dashboardsx: true,
  model_registry: true,
  repofeed: true,
  subreddit: true,
  personas: true,
  comm_styles: true,
  autolearn: true,
  floor_manager: true,
  timelapse: true,
  build_monitor: false,
};

vi.mock('./contexts/FeaturesContext', () => ({
  useFeatures: () => ({ features: mockFeatures, loading: false }),
  FeaturesProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

// All other providers become passthroughs so App can mount without
// reaching real context machinery (API calls, websockets, etc.).
vi.mock('./contexts/ConfigContext', () => ({
  ConfigProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useConfig: () => ({ config: null, loading: false, error: null, reloadConfig: vi.fn() }),
}));
vi.mock('./contexts/SessionsContext', () => ({
  SessionsProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useSessions: () => sessionsState.current,
}));
vi.mock('./contexts/SyncContext', () => ({
  useSyncState: () => ({ workspaceLockStates: {}, linearSyncResolveConflictStates: {} }),
}));
vi.mock('./contexts/ViewedSessionsContext', () => ({
  ViewedSessionsProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
vi.mock('./contexts/CurationContext', () => ({
  CurationProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
vi.mock('./contexts/KeyboardContext', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useKeyboardMode: () => ({
    setContext: vi.fn(),
    clearContext: vi.fn(),
    registerAction: vi.fn(),
    unregisterAction: vi.fn(),
  }),
}));
vi.mock('./components/ToastProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useToast: () => ({ success: vi.fn(), error: vi.fn() }),
}));
vi.mock('./components/ModalProvider', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useModal: () => ({ alert: vi.fn(), confirm: vi.fn() }),
}));
// The header's own behavior has its own tests; here it only has to show which
// workspace the layout resolved.
vi.mock('./components/WorkspaceHeader', () => ({
  default: ({ workspace }: { workspace: { id: string } }) => (
    <div data-testid="workspace-header">{workspace.id}</div>
  ),
}));
vi.mock('./components/KeyboardHelpModal', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
vi.mock('./contexts/AuthContext', () => ({
  AuthProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useAuth: () => ({
    user: null,
    authenticated: null,
    loading: false,
    renewing: false,
    logout: vi.fn(),
  }),
}));
vi.mock('./components/AuthGateBoundary', () => ({
  default: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));

// AppShell becomes a thin Outlet so route content renders without
// pulling in the heavy sidebar.
vi.mock('./components/AppShell', () => ({
  default: () => <Outlet />,
}));

// Stub every lazy-loaded page with a deterministic testid. The
// home stub is what FeatureRoute redirects to.
function stubPage(name: string) {
  return { default: () => <div data-testid={`page-${name}`}>{name}</div> };
}
vi.mock('./routes/HomePage', () => stubPage('home'));
vi.mock('./routes/SessionDetailPage', () => stubPage('session-detail'));
vi.mock('./routes/SpawnPage', () => stubPage('spawn'));
vi.mock('./routes/TipsPage', () => stubPage('tips'));
vi.mock('./routes/ConfigPage', () => stubPage('config'));
vi.mock('./routes/DiffPage', async () => {
  await diffModule.gate;
  return stubPage('diff');
});
vi.mock('./routes/MarkdownPreviewPage', () => stubPage('md-preview'));
vi.mock('./routes/MermaidPreviewPage', () => stubPage('mmd-preview'));
vi.mock('./routes/ImagePreviewPage', () => stubPage('img-preview'));
vi.mock('./routes/PreviewPage', () => stubPage('preview'));
vi.mock('./routes/CommitGraphPage', () => stubPage('commit-graph'));
vi.mock('./routes/CommitDetailPage', () => stubPage('commit-detail'));
vi.mock('./routes/LinearSyncResolveConflictPage', () => stubPage('linear-resolve'));
vi.mock('./routes/LegacyTerminalPage', () => stubPage('legacy-terminal'));
vi.mock('./routes/NotFoundPage', () => stubPage('not-found'));
vi.mock('./routes/OverlayPage', () => stubPage('overlay'));
vi.mock('./routes/AutolearnPage', () => stubPage('autolearn'));
vi.mock('./routes/PersonasListPage', () => stubPage('personas-list'));
vi.mock('./routes/PersonaCreatePage', () => stubPage('persona-create'));
vi.mock('./routes/PersonaEditPage', () => stubPage('persona-edit'));
vi.mock('./routes/StylesListPage', () => stubPage('styles-list'));
vi.mock('./routes/StyleCreatePage', () => stubPage('style-create'));
vi.mock('./routes/StyleEditPage', () => stubPage('style-edit'));
vi.mock('./routes/EventsPage', () => stubPage('events'));
vi.mock('./routes/RepofeedPage', () => stubPage('repofeed'));
vi.mock('./routes/TimelapsePage', () => stubPage('timelapse-list'));
vi.mock('./routes/TimelapsePlayerPage', () => stubPage('timelapse-player'));
vi.mock('./routes/EnvironmentPage', () => stubPage('environment'));
vi.mock('./routes/BranchesPage', () => stubPage('branches'));
vi.mock('./routes/FlightsPage', () => stubPage('flights'));
vi.mock('./routes/FlightDetailPage', () => stubPage('flight-detail'));

import App from './App';

function renderAt(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>
  );
}

beforeEach(() => {
  // Restore all features to true between tests
  for (const k of Object.keys(mockFeatures) as Array<keyof Features>) {
    mockFeatures[k] = true;
  }
});

describe('App route guards', () => {
  // Mapping of feature-tied routes — must mirror App.tsx wiring.
  const guarded: Array<{
    path: string;
    feature: keyof Features;
    pageStub: string;
  }> = [
    { path: '/personas', feature: 'personas', pageStub: 'personas-list' },
    { path: '/personas/create', feature: 'personas', pageStub: 'persona-create' },
    { path: '/personas/abc-123', feature: 'personas', pageStub: 'persona-edit' },
    { path: '/styles', feature: 'comm_styles', pageStub: 'styles-list' },
    { path: '/styles/create', feature: 'comm_styles', pageStub: 'style-create' },
    { path: '/styles/abc-123', feature: 'comm_styles', pageStub: 'style-edit' },
    { path: '/autolearn', feature: 'autolearn', pageStub: 'autolearn' },
    { path: '/timelapse', feature: 'timelapse', pageStub: 'timelapse-list' },
    { path: '/timelapse/abc-123', feature: 'timelapse', pageStub: 'timelapse-player' },
    { path: '/repofeed', feature: 'repofeed', pageStub: 'repofeed' },
  ];

  for (const { path, feature, pageStub } of guarded) {
    it(`renders ${path} when features.${feature} is true`, async () => {
      renderAt(path);
      await waitFor(() => {
        expect(screen.getByTestId(`page-${pageStub}`)).toBeInTheDocument();
      });
    });

    it(`redirects ${path} to home when features.${feature} is false`, async () => {
      mockFeatures[feature] = false;
      renderAt(path);
      await waitFor(() => {
        expect(screen.getByTestId('page-home')).toBeInTheDocument();
      });
      expect(screen.queryByTestId(`page-${pageStub}`)).not.toBeInTheDocument();
    });
  }
});

describe('Unguarded routes', () => {
  it('renders /branches with no feature gate', async () => {
    renderAt('/branches');
    await waitFor(() => {
      expect(screen.getByTestId('page-branches')).toBeInTheDocument();
    });
  });

  it('renders /flights and /flights/:flightId with no feature gate', async () => {
    renderAt('/flights');
    await waitFor(() => {
      expect(screen.getByTestId('page-flights')).toBeInTheDocument();
    });
    cleanup();
    renderAt('/flights/fl-abc123');
    await waitFor(() => {
      expect(screen.getByTestId('page-flight-detail')).toBeInTheDocument();
    });
  });

  it('renders a Mermaid file preview', async () => {
    renderAt('/diff/ws-001/mmd/architecture.mmd');
    await waitFor(() => {
      expect(screen.getByTestId('page-mmd-preview')).toBeInTheDocument();
    });
  });
});

function makeWorkspace(id: string, sessionId: string): WorkspaceResponse {
  return {
    id,
    repo: 'git@github.com:test/repo.git',
    repo_name: 'test-repo',
    branch: `branch-${id}`,
    path: `/tmp/${id}`,
    session_count: 1,
    sessions: [
      {
        id: sessionId,
        target: 'claude',
        branch: `branch-${id}`,
        created_at: '2026-01-01T00:00:00Z',
        running: true,
        attach_cmd: `tmux attach -t ${sessionId}`,
      },
    ],
    tabs: [
      {
        id: `diff-${id}`,
        kind: 'diff',
        label: 'Diff',
        route: `/diff/${id}`,
        closable: false,
        created_at: '2026-01-01T00:00:00Z',
      },
    ],
    ahead: 0,
    behind: 0,
    lines_added: 0,
    lines_removed: 0,
    files_changed: 3,
  };
}

describe('Workspace navigation feedback', () => {
  it('shows the destination workspace and active tab before a suspended tab resolves', async () => {
    const workspaces = [makeWorkspace('ws-a', 'sess-a'), makeWorkspace('ws-b', 'sess-b')];
    sessionsState.current = {
      ...sessionsState.current,
      workspaces,
      sessionsById: Object.fromEntries(
        workspaces.flatMap((ws) => ws.sessions.map((s) => [s.id, { ...s, workspace_id: ws.id }]))
      ),
    };

    let navigate: ReturnType<typeof useNavigate> = () => {};
    function CaptureNavigate() {
      navigate = useNavigate();
      return null;
    }
    render(
      <MemoryRouter initialEntries={['/sessions/sess-a']}>
        <CaptureNavigate />
        <App />
      </MemoryRouter>
    );
    await screen.findByTestId('page-session-detail');
    expect(screen.getByTestId('workspace-header')).toHaveTextContent('ws-a');

    // Switch to the other workspace's diff tab while its module is still loading.
    await act(async () => {
      void navigate('/diff/ws-b');
    });

    expect(screen.getByTestId('workspace-header')).toHaveTextContent('ws-b');
    expect(document.querySelector('.session-tab--active')).toHaveTextContent('3 files changed');
    expect(screen.queryByTestId('page-session-detail')).not.toBeInTheDocument();
    expect(screen.queryByTestId('page-diff')).not.toBeInTheDocument();

    await act(async () => {
      diffModule.release();
    });
    expect(await screen.findByTestId('page-diff')).toBeInTheDocument();
    expect(screen.getByTestId('workspace-header')).toHaveTextContent('ws-b');
    expect(document.querySelector('.session-tab--active')).toHaveTextContent('3 files changed');
  });
});
