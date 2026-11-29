import { matchRoutes } from 'react-router';

// Route patterns for the pages that render inside a workspace's header and tab
// bar. App.tsx declares its routes from these and WorkspaceView matches the
// location against them, so the two cannot drift apart.
export const WORKSPACE_ROUTES = {
  session: '/sessions/:sessionId',
  imagePreview: '/diff/:workspaceId/img/:filepath',
  markdownPreview: '/diff/:workspaceId/md/:filepath',
  mermaidPreview: '/diff/:workspaceId/mmd/:filepath',
  htmlPreview: '/diff/:workspaceId/html/:filepath',
  diff: '/diff/:workspaceId',
  preview: '/preview/:workspaceId/:previewId',
  commitGraph: '/commits/:workspaceId',
  commitDetail: '/commits/:workspaceId/:commitHash',
  resolveConflict: '/resolve-conflict/:workspaceId/:tabId',
  spawn: '/spawn',
} as const;

type WorkspacePage = keyof typeof WORKSPACE_ROUTES;

export type WorkspaceRouteMatch = {
  page: WorkspacePage;
  params: Record<string, string | undefined>;
};

const workspaceRoutes = (Object.keys(WORKSPACE_ROUTES) as WorkspacePage[]).map((page) => ({
  page,
  path: WORKSPACE_ROUTES[page],
}));

export function matchWorkspaceRoute(pathname: string): WorkspaceRouteMatch | null {
  const match = matchRoutes(workspaceRoutes, pathname)?.[0];
  return match ? { page: match.route.page, params: match.params } : null;
}
