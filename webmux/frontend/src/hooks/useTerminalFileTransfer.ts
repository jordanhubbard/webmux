import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { api } from '../utils/api';
import { MAX_TERMINAL_FILE_BYTES, quoteTerminalPath } from '../utils/terminalClipboard';

interface TerminalFileTransferOptions {
  sessionId: string;
  presentationOperation?: string;
  connected: () => boolean;
  getInputTarget: () => string | undefined;
  /** Insert into this terminal only. The renderer owns paste encoding and focus. */
  pasteLocal: (text: string, inputTarget: string, restoreFocus: boolean) => void;
  onError: (message: string) => void;
}

/** Own sequential host uploads without depending on a renderer or broadcast routing. */
export function useTerminalFileTransfer(options: TerminalFileTransferOptions) {
  const current = useRef(options);
  current.current = options;
  const mounted = useRef(true);
  const active = useRef<AbortController | null>(null);
  const [uploadNotice, setUploadNotice] = useState('');
  const [uploadedPaths, setUploadedPaths] = useState<string[]>([]);

  const dismissTransfers = useCallback(() => {
    setUploadNotice('');
    setUploadedPaths([]);
  }, []);

  useLayoutEffect(() => {
    mounted.current = true;
    dismissTransfers();
    return () => {
      mounted.current = false;
      active.current?.abort();
      active.current = null;
    };
  }, [options.sessionId, options.presentationOperation, dismissTransfers]);

  // Toolbar paste supplies the focus from before asynchronous clipboard decoding.
  const transferFiles = useCallback(async (files: File[], focusAtStart = document.activeElement) => {
    if (!files.length || !mounted.current) return;
    const { sessionId, connected, getInputTarget, pasteLocal, onError } = current.current;
    if (sessionId.startsWith('@')) { onError('File transfer is available in the owning server’s focused workspace.'); return; }
    if (active.current) { onError('A file transfer is already running. Wait for it to finish, then retry.'); return; }
    if (!connected()) { onError('Reconnect the terminal before transferring files.'); return; }
    if (files.length > 16) { onError('Drop or paste at most 16 files at a time.'); return; }
    if (files.some(file => file.size > MAX_TERMINAL_FILE_BYTES)) { onError('Each file must be at most 10 MiB.'); return; }

    const controller = new AbortController();
    const inputTarget = getInputTarget();
    active.current = controller;
    const isCurrent = () => mounted.current && !controller.signal.aborted
      && active.current === controller && current.current.sessionId === sessionId;
    onError('');
    setUploadedPaths([]);
    try {
      for (const [index, file] of files.entries()) {
        if (!isCurrent()) break;
        setUploadNotice(`Transferring ${index + 1}/${files.length}: ${file.name || 'clipboard image'}…`);
        const result = await api.uploadTerminalFile(sessionId, file, controller.signal);
        if (!isCurrent()) break;
        setUploadedPaths(previous => [...previous, result.path]);
        const currentTarget = getInputTarget();
        if (!currentTarget || !inputTarget) {
          throw new Error('File delivered, but the terminal disconnected. Reconnect and paste the displayed path.');
        }
        if (currentTarget !== inputTarget) {
          throw new Error('File delivered, but the terminal changed. Paste the displayed path manually.');
        }
        pasteLocal(quoteTerminalPath(result.path) + ' ', inputTarget, document.activeElement === focusAtStart);
        setUploadNotice(`Delivered ${index + 1}/${files.length} to this terminal’s host.`);
      }
    } catch (error) {
      if (isCurrent()) {
        setUploadNotice('');
        onError(error instanceof Error ? error.message : String(error));
      }
    } finally {
      // An old upload settling must not unlock a replacement session's upload.
      if (active.current === controller) active.current = null;
    }
  }, []);

  return { transferFiles, uploadNotice, uploadedPaths, dismissTransfers };
}
