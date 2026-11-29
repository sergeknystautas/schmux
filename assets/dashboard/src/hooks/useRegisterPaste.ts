import { useEffect } from 'react';
import { useOutletContext } from 'react-router';

export type PasteHandler = (content: string) => void;

/** What WorkspaceView offers the page rendered in its outlet. */
export type WorkspaceViewContext = {
  /** Points the tab bar's paste action at the mounted session. Returns its cleanup. */
  registerPaste: (handler: PasteHandler) => () => void;
};

/**
 * Registers a session page's paste target with the workspace view while the
 * page is mounted. `handler` must be stable. Outside a workspace view there is
 * nothing to register with.
 */
export function useRegisterPaste(handler: PasteHandler) {
  const context = useOutletContext<WorkspaceViewContext | undefined>();
  const registerPaste = context?.registerPaste;
  useEffect(() => registerPaste?.(handler), [registerPaste, handler]);
}
