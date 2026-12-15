import { ApiError, api } from './api';

export const recoveryUncertain = 'Recovery may have started. Check the terminal before continuing.';

export function recoveryID(): string {
  // Recover is also available over HTTP on trusted LAN hosts.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 15) | 64;
  bytes[8] = (bytes[8] & 63) | 128;
  const hex = Array.from(bytes, byte => byte.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export async function submitRecovery(
  sessionId: string,
  id: string,
  dispatch: () => Promise<{ outcome: string }>,
  signal?: AbortSignal,
): Promise<string> {
  try {
    return (await dispatch()).outcome;
  } catch (error) {
    if (error instanceof ApiError || signal?.aborted) throw error;
    // The original request may already be durable. Read only its receipt.
    const status = await api.getSessionRecovery(sessionId).catch(() => null);
    const receipt = status?.state?.intent;
    return receipt?.id === id ? receipt.outcome : 'uncertain';
  }
}
