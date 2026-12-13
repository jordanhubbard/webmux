import type { ProxyOptions } from 'vite';

export const DEFAULT_BACKEND_TARGET = 'http://localhost:8080';

/**
 * Normalize a user-supplied backend target into an HTTP(S) origin string.
 * Accepts full URLs ("https://sparky:8443") or bare host[:port] ("sparky:8080").
 */
export function normalizeBackendTarget(raw?: string | null): string {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return DEFAULT_BACKEND_TARGET;
  const withScheme = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(trimmed)
    ? trimmed
    : `http://${trimmed}`;
  const parsed = new URL(withScheme);
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error(`Unsupported backend protocol "${parsed.protocol}" (expected http: or https:)`);
  }
  return parsed.origin;
}

export function isLocalBackendTarget(target: string): boolean {
  const { hostname } = new URL(target);
  return hostname === 'localhost' || hostname === '127.0.0.1' || hostname === '::1' || hostname === '[::1]';
}

export function buildApiProxyConfig(rawTarget?: string | null, verifyTls = false): ProxyOptions {
  const target = normalizeBackendTarget(rawTarget);
  const remote = !isLocalBackendTarget(target);
  const targetOrigin = new URL(target).origin;

  return {
    target,
    ws: true,
    secure: verifyTls,
    // For local backends preserve browser Host so gorilla/websocket's same-origin
    // check matches Origin directly. For remote backends rewrite both Host and
    // Origin to the target origin so reverse proxies, SNI, and WS checks all pass.
    changeOrigin: remote,
    ...(remote
      ? {
          cookieDomainRewrite: '',
          configure(proxy) {
            proxy.on('proxyReq', proxyReq => {
              if (proxyReq.getHeader('origin')) {
                proxyReq.setHeader('origin', targetOrigin);
              }
            });
            proxy.on('proxyReqWs', proxyReq => {
              proxyReq.setHeader('origin', targetOrigin);
            });
          },
        }
      : {}),
  };
}
