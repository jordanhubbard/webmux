// Personality names are whatever mac reported. Host names are not a lookup key.

export interface MacBridgePersonality {
  id: string;
  name: string;
  host?: string;
}

export interface MacBridgeStatus {
  contract: string;
  discovered: boolean;
  enabled: boolean;
  host?: string;
  detail?: string;
  connection?: string;
  personalities: MacBridgePersonality[];
}

export const absentMacBridge: MacBridgeStatus = {
  contract: 'webmux.mac.bridge.v1',
  discovered: false,
  enabled: false,
  personalities: [],
};

export function macBridgeStatusText(status: MacBridgeStatus): string {
  if (status.connection && status.detail) return status.detail;
  if (!status.discovered && !status.detail) return 'mac not discovered';
  if (!status.discovered) return status.detail || 'mac not discovered';
  if (!status.enabled) return status.detail || 'mac discovered, not enabled';
  return 'mac discovered and enabled';
}

export function macSessionTitle(personality: string): string {
  return `mac session · ${personality}`;
}

const sessionToken = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/;

export function hermesSessionId(id: string, name: string): string {
  if (sessionToken.test(id)) return id;
  const fromName = name.toLowerCase().replace(/[^a-z0-9_-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 63);
  if (sessionToken.test(fromName)) return fromName;
  return 'hermes';
}

// Peer windows talk to that webmux directly. The id is never a mac URL.
export function remoteWindowSessionId(peerId: string, sessionId: string): string {
  return `@${peerId}/${sessionId}`;
}
