import { lazy, Suspense } from 'react';
import { Routes, Route, useLocation } from 'react-router';
import AppShell from './components/AppShell';
import WorkspaceView from './components/WorkspaceView';
import FeatureRoute from './components/FeatureRoute';
import ToastProvider from './components/ToastProvider';
import ModalProvider from './components/ModalProvider';
import HelpModalProvider from './components/KeyboardHelpModal';
import KeyboardProvider from './contexts/KeyboardContext';
import { ConfigProvider } from './contexts/ConfigContext';
import { FeaturesProvider } from './contexts/FeaturesContext';
import { SessionsProvider } from './contexts/SessionsContext';
import { BuildMonitorProvider } from './contexts/BuildMonitorContext';
import { ViewedSessionsProvider } from './contexts/ViewedSessionsContext';
import { CurationProvider } from './contexts/CurationContext';
import { AuthProvider } from './contexts/AuthContext';
import AuthGateBoundary from './components/AuthGateBoundary';
import { useLocationKeyTracker } from './lib/navigation';
import { WORKSPACE_ROUTES } from './lib/workspaceRoutes';

// Eager: primary views that users hit immediately
import HomePage from './routes/HomePage';
import SessionPage from './routes/SessionPage';

// Lazy: secondary pages loaded on demand
const SpawnPage = lazy(() => import('./routes/SpawnPage'));
const TipsPage = lazy(() => import('./routes/TipsPage'));
const ConfigPage = lazy(() => import('./routes/ConfigPage'));
const LogsPage = lazy(() => import('./routes/LogsPage'));
const DiffPage = lazy(() => import('./routes/DiffPage'));
const MarkdownPreviewPage = lazy(() => import('./routes/MarkdownPreviewPage'));
const MermaidPreviewPage = lazy(() => import('./routes/MermaidPreviewPage'));
const ImagePreviewPage = lazy(() => import('./routes/ImagePreviewPage'));
const HtmlPreviewPage = lazy(() => import('./routes/HtmlPreviewPage'));
const PreviewPage = lazy(() => import('./routes/PreviewPage'));
const CommitGraphPage = lazy(() => import('./routes/CommitGraphPage'));
const CommitDetailPage = lazy(() => import('./routes/CommitDetailPage'));
const LinearSyncResolveConflictPage = lazy(() => import('./routes/LinearSyncResolveConflictPage'));
const LegacyTerminalPage = lazy(() => import('./routes/LegacyTerminalPage'));
const NotFoundPage = lazy(() => import('./routes/NotFoundPage'));
const OverlayPage = lazy(() => import('./routes/OverlayPage'));
const BuildMonitorPage = lazy(() => import('./routes/BuildMonitorPage'));
const AutolearnPage = lazy(() => import('./routes/AutolearnPage'));
const PersonasListPage = lazy(() => import('./routes/PersonasListPage'));
const PersonaCreatePage = lazy(() => import('./routes/PersonaCreatePage'));
const PersonaEditPage = lazy(() => import('./routes/PersonaEditPage'));
const StylesListPage = lazy(() => import('./routes/StylesListPage'));
const StyleCreatePage = lazy(() => import('./routes/StyleCreatePage'));
const StyleEditPage = lazy(() => import('./routes/StyleEditPage'));
const EventsPage = lazy(() => import('./routes/EventsPage'));
const RepofeedPage = lazy(() => import('./routes/RepofeedPage'));
const TimelapsePage = lazy(() => import('./routes/TimelapsePage'));
const TimelapsePlayerPage = lazy(() => import('./routes/TimelapsePlayerPage'));
const EnvironmentPage = lazy(() => import('./routes/EnvironmentPage'));
const BranchesPage = lazy(() => import('./routes/BranchesPage'));
const FlightsPage = lazy(() => import('./routes/FlightsPage'));
const FlightDetailPage = lazy(() => import('./routes/FlightDetailPage'));

export default function App() {
  const location = useLocation();
  useLocationKeyTracker();
  return (
    <AuthProvider>
      <AuthGateBoundary>
        <ConfigProvider>
          <FeaturesProvider>
            <ToastProvider>
              <ModalProvider>
                <HelpModalProvider>
                  <SessionsProvider>
                    <BuildMonitorProvider>
                      <ViewedSessionsProvider>
                        <KeyboardProvider>
                          <CurationProvider>
                            <Suspense fallback={null}>
                              <Routes>
                                <Route element={<AppShell />}>
                                  <Route path="/" element={<HomePage />} />
                                  <Route element={<WorkspaceView />}>
                                    <Route
                                      path={WORKSPACE_ROUTES.session}
                                      element={<SessionPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.imagePreview}
                                      element={<ImagePreviewPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.markdownPreview}
                                      element={<MarkdownPreviewPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.mermaidPreview}
                                      element={<MermaidPreviewPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.htmlPreview}
                                      element={<HtmlPreviewPage />}
                                    />
                                    <Route path={WORKSPACE_ROUTES.diff} element={<DiffPage />} />
                                    <Route
                                      path={WORKSPACE_ROUTES.preview}
                                      element={<PreviewPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.commitGraph}
                                      element={<CommitGraphPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.commitDetail}
                                      element={<CommitDetailPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.resolveConflict}
                                      element={<LinearSyncResolveConflictPage />}
                                    />
                                    <Route
                                      path={WORKSPACE_ROUTES.spawn}
                                      element={<SpawnPage key={location.key} />}
                                    />
                                  </Route>
                                  <Route path="/tips" element={<TipsPage />} />
                                  <Route path="/config" element={<ConfigPage />} />
                                  <Route path="/logs" element={<LogsPage />} />
                                  <Route path="/environment" element={<EnvironmentPage />} />
                                  <Route path="/branches" element={<BranchesPage />} />
                                  <Route path="/flights" element={<FlightsPage />} />
                                  <Route path="/flights/:flightId" element={<FlightDetailPage />} />
                                  <Route path="/overlays" element={<OverlayPage />} />
                                  <Route
                                    path="/build-monitor"
                                    element={
                                      <FeatureRoute feature="build_monitor">
                                        <BuildMonitorPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/personas"
                                    element={
                                      <FeatureRoute feature="personas">
                                        <PersonasListPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/personas/create"
                                    element={
                                      <FeatureRoute feature="personas">
                                        <PersonaCreatePage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/personas/:personaId"
                                    element={
                                      <FeatureRoute feature="personas">
                                        <PersonaEditPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/styles"
                                    element={
                                      <FeatureRoute feature="comm_styles">
                                        <StylesListPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/styles/create"
                                    element={
                                      <FeatureRoute feature="comm_styles">
                                        <StyleCreatePage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/styles/:styleId"
                                    element={
                                      <FeatureRoute feature="comm_styles">
                                        <StyleEditPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/autolearn"
                                    element={
                                      <FeatureRoute feature="autolearn">
                                        <AutolearnPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route path="/events" element={<EventsPage />} />
                                  <Route
                                    path="/timelapse"
                                    element={
                                      <FeatureRoute feature="timelapse">
                                        <TimelapsePage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/timelapse/:recordingId"
                                    element={
                                      <FeatureRoute feature="timelapse">
                                        <TimelapsePlayerPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route
                                    path="/repofeed"
                                    element={
                                      <FeatureRoute feature="repofeed">
                                        <RepofeedPage />
                                      </FeatureRoute>
                                    }
                                  />
                                  <Route path="/terminal.html" element={<LegacyTerminalPage />} />
                                  <Route path="*" element={<NotFoundPage />} />
                                </Route>
                              </Routes>
                            </Suspense>
                          </CurationProvider>
                        </KeyboardProvider>
                      </ViewedSessionsProvider>
                    </BuildMonitorProvider>
                  </SessionsProvider>
                </HelpModalProvider>
              </ModalProvider>
            </ToastProvider>
          </FeaturesProvider>
        </ConfigProvider>
      </AuthGateBoundary>
    </AuthProvider>
  );
}
