import { forwardRef, lazy, Suspense, useState } from 'react';
import { GhosttyTerminal, type TerminalHandle, type TerminalProps } from '../terminal/GhosttyTerminal';

export { DEFAULT_TERMINAL_THEME, type TerminalHandle, type TerminalProps } from '../terminal/GhosttyTerminal';

const WindowsSnapshotTerminal = lazy(async () => {
  const { WindowsSnapshotTerminal } = await import('./WindowsSnapshotTerminal');
  return { default: WindowsSnapshotTerminal };
});

export const Terminal = forwardRef<TerminalHandle, TerminalProps>(function Terminal(props, ref) {
  const { sessionId, presentationOperation } = props;
  const [snapshot, setSnapshot] = useState<Pick<TerminalProps, 'sessionId' | 'presentationOperation'>>();
  if (snapshot?.sessionId === sessionId && snapshot.presentationOperation === presentationOperation) {
    return (
      <Suspense fallback={<div role="status">Opening terminal…</div>}>
        <WindowsSnapshotTerminal {...props} ref={ref} />
      </Suspense>
    );
  }
  return (
    <GhosttyTerminal
      {...props}
      ref={ref}
      onRendererUnsupported={() => setSnapshot({ sessionId, presentationOperation })}
    />
  );
});
