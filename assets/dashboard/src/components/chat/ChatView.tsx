import React, { Profiler, useEffect, useRef, useState } from 'react';
import styles from './chat.module.css';
import ChatActivity from './ChatActivity';
import ChatTranscript from './ChatTranscript';
import type { TranscriptHandle } from './ChatTranscript';
import Composer from './Composer';
import StatusBanner from './StatusBanner';
import { clientPerf } from '../../lib/clientPerf';

const onPerfRender: React.ProfilerOnRenderCallback = (id, phase, actualDuration) =>
  clientPerf.recordCommit(id, phase, actualDuration);
import type { ComposerHandle } from './Composer';
import FileDropOverlay from '../FileDropOverlay';
import { useFileDrop } from '../../hooks/useFileDrop';
import type { ChatSocketStatus } from '../../lib/chat/socket';
import type { ChatImage, Conversation } from '../../lib/chat/types';
import type { QuestionAnswer } from '../../lib/chat-answers';
import type { ChatFocus } from '../../lib/chat-focus';
import type { ChatScroll } from '../../lib/chat-scroll';
import type { ChatDraft } from '../../lib/chat-draft';

interface ChatViewProps {
  conversation: Conversation;
  status: ChatSocketStatus;
  ended: boolean;
  /** True once the history frame for the current connection has been applied. */
  historyLoaded: boolean;
  chatLoadProfiling?: boolean;
  /** Optional socket error to surface. */
  socketError: string | null;
  /** Returns true when an OPEN socket accepted the message. */
  onSend(text: string, images: ChatImage[]): boolean;
  onInterrupt(): void;
  onPermission(
    requestId: string,
    allow: boolean,
    updatedInput?: Record<string, unknown>,
    message?: string
  ): void;
  onAnswer(
    requestId: string,
    answers: Record<string, string[]>,
    input: Record<string, unknown>
  ): void;
  onAbort(requestId: string): void;
  composerRef?: React.Ref<ComposerHandle>;
  /** Same handle the terminal page uses for its Down-arrow "resume" action. */
  transcriptRef?: React.Ref<TranscriptHandle>;
  initialDraft?: ChatDraft;
  onDraftChange?(draft: ChatDraft): void;
  /** Called with the composer caret position whenever it moves. */
  onCaretChange?(position: number): void;
  initialAnswers?: Record<string, Record<string, QuestionAnswer>>;
  onAnswerChange?(requestId: string, questionId: string, answer: QuestionAnswer): void;
  onFocusChange?(focus: ChatFocus): void;
  /** Saved transcript scroll record, restored once history has loaded. */
  initialScroll?: ChatScroll | null;
  onScrollChange?(record: ChatScroll): void;
  workspaceId?: string;
  workspacePath?: string;
  workspaceResolvedPath?: string;
  onOpenWorkspaceFile?(filePath: string): void;
  /** Signed-out recovery: banner + composer lock while the login is absent. */
  signedOut: boolean;
  signedOutProtocol: string;
  onReauth: () => void;
}

const SIGNED_OUT_COPY: Record<string, string> = {
  'claude-stream-json': "Claude is signed out — messages won't reach it until you sign in again.",
  'codex-app-server': 'Codex is signed out. After signing in, restart this session.',
};

export default function ChatView({
  conversation,
  status,
  ended,
  historyLoaded,
  chatLoadProfiling = false,
  socketError,
  onSend,
  onInterrupt,
  onPermission,
  onAnswer,
  onAbort,
  composerRef,
  transcriptRef,
  initialDraft,
  onDraftChange,
  onCaretChange,
  initialAnswers,
  onAnswerChange,
  onFocusChange,
  initialScroll,
  onScrollChange,
  workspaceId,
  workspacePath,
  workspaceResolvedPath,
  onOpenWorkspaceFile,
  signedOut,
  signedOutProtocol,
  onReauth,
}: ChatViewProps) {
  const running = conversation.phase === 'running';
  const localTranscriptRef = useRef<TranscriptHandle>(null);
  const localComposerRef = useRef<ComposerHandle>(null);
  const [attachmentAvailable, setAttachmentAvailable] = useState(false);

  // True once this view has seen history applied. The socket resets
  // historyLoaded on every reconnect, and the transcript is already
  // filled then, so the flag is per view, not per socket.
  const historyAppliedRef = useRef(false);
  useEffect(() => {
    if (historyLoaded) historyAppliedRef.current = true;
  }, [historyLoaded]);
  const showLoading = !historyLoaded && !historyAppliedRef.current;

  const setTranscriptRef = (handle: TranscriptHandle | null) => {
    localTranscriptRef.current = handle;
    if (typeof transcriptRef === 'function') transcriptRef(handle);
    else if (transcriptRef)
      (transcriptRef as React.RefObject<TranscriptHandle | null>).current = handle;
  };

  const setComposerRef = (handle: ComposerHandle | null) => {
    localComposerRef.current = handle;
    if (typeof composerRef === 'function') composerRef(handle);
    else if (composerRef) (composerRef as React.RefObject<ComposerHandle | null>).current = handle;
  };

  const fileDrop = useFileDrop({
    available: attachmentAvailable,
    onFiles: (files) => localComposerRef.current?.attachFiles(files),
  });

  // Mod+[ and Mod+] scroll the transcript to the user's previous / next
  // message. They only scroll: keyboard focus (and the composer caret) never
  // moves. The listener lives on window (not the chat root) because focus is
  // often outside the chat view — on the body when the composer is disabled,
  // or in the sidebar — and on macOS Cmd+[ would go Back instead.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!e.metaKey && !e.ctrlKey) return;
      if (e.shiftKey || e.altKey) return;
      if (e.key !== '[' && e.key !== ']') return;
      // Claim the key even when the step is a no-op, so Cmd+[ never
      // navigates the browser history on the chat page.
      e.preventDefault();
      if (document.querySelector('[aria-modal="true"]')) return;
      localTranscriptRef.current?.stepUserMessage(e.key === '[' ? 'older' : 'newer');
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  // Escape interrupts the current turn when the keydown originates inside the
  // chat view. The listener lives on the root element (not window) so a modal
  // or another page region owns its own Escape. An active file drag cancels
  // its own feedback first so cancellation never reaches the chat interrupt.
  // Mod+[ and Mod+] are the exception: they step through the user's own
  // messages, so they are handled on window instead (see above).
  return (
    <div
      className={styles.chat}
      data-testid="chat-view"
      {...fileDrop.handlers}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && fileDrop.dragging) {
          e.preventDefault();
          fileDrop.cancel();
          return;
        }
        if (e.key === 'Escape' && running) {
          e.preventDefault();
          onInterrupt();
        }
      }}
    >
      {fileDrop.showOverlay ? <FileDropOverlay testId="chat-file-drop-overlay" /> : null}
      <Profiler id="chat-transcript" onRender={onPerfRender}>
        <ChatTranscript
          ref={setTranscriptRef}
          conversation={conversation}
          chatLoadProfiling={chatLoadProfiling}
          onPermission={onPermission}
          onAnswer={onAnswer}
          onAbort={onAbort}
          initialAnswers={initialAnswers}
          onAnswerChange={onAnswerChange}
          onFocusChange={onFocusChange}
          historyLoaded={historyLoaded}
          initialScroll={initialScroll}
          onScrollChange={onScrollChange}
          workspaceId={workspaceId}
          workspacePath={workspacePath}
          workspaceResolvedPath={workspaceResolvedPath}
          onOpenWorkspaceFile={onOpenWorkspaceFile}
        />
      </Profiler>
      <ChatActivity
        conversation={conversation}
        status={status}
        historyLoaded={historyLoaded}
        ended={ended}
        onInterrupt={onInterrupt}
        onJumpToTool={(toolId) => {
          localTranscriptRef.current?.focusTranscriptTool(toolId);
        }}
      />
      {ended ? (
        <StatusBanner
          tone="warning"
          role="alert"
          text="Session ended — the agent process is no longer running."
          testId="chat-ended-banner"
        />
      ) : null}
      {socketError ? (
        <StatusBanner tone="error" role="alert" text={socketError} testId="chat-send-error" />
      ) : null}
      {signedOut ? (
        <StatusBanner
          tone="warning"
          role="alert"
          text={SIGNED_OUT_COPY[signedOutProtocol] ?? SIGNED_OUT_COPY['claude-stream-json']}
          action={
            <button
              className="btn btn--sm btn--secondary"
              onClick={onReauth}
              data-testid="signed-out-reauth"
            >
              Sign in
            </button>
          }
          testId="signed-out-banner"
          actionTestId="signed-out-action"
        />
      ) : null}
      {showLoading ? (
        <StatusBanner tone="neutral" role="status" text="Loading…" testId="chat-loading-banner" />
      ) : null}
      <Composer
        ref={setComposerRef}
        workspaceId={workspaceId}
        disabled={signedOut || status !== 'connected'}
        disabledReason={signedOut ? 'Signed out — sign in to continue' : undefined}
        ended={ended}
        onSend={onSend}
        initialDraft={initialDraft}
        onDraftChange={onDraftChange}
        onCaretChange={onCaretChange}
        onAttachmentAvailabilityChange={setAttachmentAvailable}
      />
    </div>
  );
}
