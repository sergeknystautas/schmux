import React, { Suspense, useCallback, useMemo, useState } from 'react';
import { Outlet, useLocation } from 'react-router';
import WorkspaceHeader from './WorkspaceHeader';
import SessionTabs from './SessionTabs';
import { useSessions } from '../contexts/SessionsContext';
import { matchWorkspaceRoute } from '../lib/workspaceRoutes';
import type { PasteHandler, WorkspaceViewContext } from '../hooks/useRegisterPaste';

/**
 * Layout for every page that lives inside a workspace. The header and tab bar
 * render here, resolved from the location and the dashboard snapshot, so a
 * page that is still loading cannot hold them back. Each page owns its content.
 */
export default function WorkspaceView(): React.JSX.Element {
  const location = useLocation();
  const { workspaces, sessionsById, loading } = useSessions();
  const route = matchWorkspaceRoute(location.pathname);

  const session =
    route?.page === 'session' ? sessionsById[route.params.sessionId ?? ''] : undefined;
  const workspaceId = (() => {
    if (!route) return undefined;
    if (route.page === 'session') return session?.workspace_id;
    // Scoped spawn reads its workspace from the query once the snapshot is ready.
    if (route.page === 'spawn') {
      return loading ? undefined : new URLSearchParams(location.search).get('workspace_id');
    }
    return route.params.workspaceId;
  })();
  const workspace = workspaceId ? workspaces?.find((ws) => ws.id === workspaceId) : undefined;

  // A registration belongs to the location that was current when it was made.
  // Once the location moves on, the old page's target is no longer offered.
  const [paste, setPaste] = useState<{ locationKey: string; handler: PasteHandler } | null>(null);
  const locationKey = location.key;
  const registerPaste = useCallback(
    (handler: PasteHandler) => {
      setPaste({ locationKey, handler });
      return () => setPaste((current) => (current?.handler === handler ? null : current));
    },
    [locationKey]
  );
  const outletContext = useMemo<WorkspaceViewContext>(() => ({ registerPaste }), [registerPaste]);

  // A session route renders the chat page or the terminal page. Each is its own
  // module, so each gets its own loading boundary.
  const pageKey = session?.kind === 'chat' ? 'session:chat' : route?.page;
  const contentKey = pageKey === 'diff' ? `diff:${workspaceId}` : pageKey;
  // The tab bar used to remount with each page. Keep resetting its popovers
  // wherever a page change or spawn navigation used to do that.
  const tabBarKey = workspace
    ? [workspace.id, pageKey, route?.page === 'spawn' ? location.key : ''].join(':')
    : undefined;

  return (
    <>
      {workspace && (
        <>
          <WorkspaceHeader key={workspace.id} workspace={workspace} />
          <SessionTabs
            key={tabBarKey}
            sessions={workspace.sessions || []}
            currentSessionId={session?.id}
            workspace={workspace}
            activeSpawnTab={route?.page === 'spawn'}
            onPaste={paste?.locationKey === locationKey ? paste.handler : undefined}
          />
        </>
      )}
      <Suspense key={contentKey} fallback={null}>
        <Outlet context={outletContext} />
      </Suspense>
    </>
  );
}
