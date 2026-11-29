import { useEffect, useRef, useState } from 'react';
import { Terminal } from './Terminal';
import { api, type ConnectedServer } from '../utils/api';
import {
  absentMacBridge,
  hermesSessionId,
  macBridgeStatusText,
  macSessionTitle,
  remoteWindowSessionId,
  type MacBridgeStatus,
} from '../utils/macSession';
import './MacBridgePanel.css';

interface WindowModel {
  key: string;
  sessionId: string;
  label: string;
}

export function SessionWindow({ sessionId, label, onHide }: { sessionId: string; label: string; onHide: () => void }) {
  return <section className="remote-session-window" role="region" aria-label={label} data-testid={`session-window-${sessionId}`}>
    <header>
      <strong>{label}</strong>
      <button type="button" onClick={onHide}>Hide</button>
    </header>
    <div className="remote-session-body">
      <Terminal sessionId={sessionId} fontSize={14} state="connected" autoScroll onStateChange={() => {}} onViewerUpdate={() => {}} onFocusGained={() => {}} />
    </div>
  </section>;
}

function normalize(status: MacBridgeStatus | null | undefined): MacBridgeStatus {
  if (!status || status.contract !== 'webmux.mac.bridge.v1' || typeof status.discovered !== 'boolean' || typeof status.enabled !== 'boolean') {
    return absentMacBridge;
  }
  return { ...status, personalities: Array.isArray(status.personalities) ? status.personalities : [] };
}

export function MacBridgePanel({ peers = [] }: { peers?: ConnectedServer[] }) {
  const [status, setStatus] = useState<MacBridgeStatus>(absentMacBridge);
  const [remote, setRemote] = useState<Record<string, MacBridgeStatus>>({});
  const [windows, setWindows] = useState<WindowModel[]>([]);
  const peerKey = peers.map(peer => `${peer.id}:${peer.name}`).join(',');
  const peersRef = useRef(peers);
  peersRef.current = peers;

  useEffect(() => {
    let canceled = false;
    const load = async () => {
      try {
        const next = normalize(await api.getMacBridge());
        if (!canceled) setStatus(next);
      } catch {
        if (!canceled) setStatus(absentMacBridge);
      }
    };
    void load();
    const timer = window.setInterval(() => { void load(); }, 15000);
    return () => { canceled = true; window.clearInterval(timer); };
  }, []);

  useEffect(() => {
    if (!status.enabled || peerKey === '') {
      setRemote({});
      return;
    }
    let canceled = false;
    const listed = peersRef.current;
    void Promise.all(listed.map(async peer => {
      try {
        return [peer.id, normalize(await api.getPeerMacBridge(peer.id))] as const;
      } catch {
        return [peer.id, absentMacBridge] as const;
      }
    })).then(rows => {
      if (!canceled) setRemote(Object.fromEntries(rows));
    });
    return () => { canceled = true; };
  }, [status.enabled, peerKey]);

  const open = (windowModel: WindowModel) => {
    setWindows(current => current.some(item => item.key === windowModel.key) ? current : [...current, windowModel]);
  };
  const remotePersonalities = peers.flatMap(peer => (remote[peer.id]?.enabled ? remote[peer.id].personalities : []).map(personality => ({ peer, personality })));
  const macOff = !status.enabled;
  return <section className="mac-bridge" aria-label="mac bridge">
    <div className="mac-bridge-row">
      <p role="status">{macBridgeStatusText(status)}</p>
      {macOff && <button type="button" disabled>Open Hermes session</button>}
      {status.enabled && status.personalities.map(personality => <button type="button" key={personality.name} onClick={() => open({
        key: `local/${personality.name}`,
        sessionId: hermesSessionId(personality.id, personality.name),
        label: macSessionTitle(personality.name),
      })}>Open {personality.name}</button>)}
      {status.enabled && remotePersonalities.map(({ peer, personality }) => <button type="button" key={`${peer.id}/${personality.name}`} onClick={() => open({
        key: `${peer.id}/${personality.name}`,
        sessionId: remoteWindowSessionId(peer.id, hermesSessionId(personality.id, personality.name)),
        label: macSessionTitle(personality.name),
      })}>Open {personality.name} on {peer.name}</button>)}
      {status.enabled && status.personalities.length === 0 && remotePersonalities.length === 0 && <button type="button" disabled>Open Hermes session</button>}
    </div>
    {windows.length > 0 && <div className="mac-bridge-windows">
      {windows.map(windowModel => <SessionWindow key={windowModel.key} sessionId={windowModel.sessionId} label={windowModel.label} onHide={() => setWindows(current => current.filter(item => item.key !== windowModel.key))} />)}
    </div>}
  </section>;
}
