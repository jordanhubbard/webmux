import { describe, it, expect } from 'vitest';
import {
  buildApiProxyConfig,
  DEFAULT_BACKEND_TARGET,
  isLocalBackendTarget,
  normalizeBackendTarget,
} from '../../webmux/frontend/proxyTarget';

describe('frontend dev backend proxy target', () => {
  it('defaults to localhost:8080 when unset or blank', () => {
    expect(normalizeBackendTarget()).toBe(DEFAULT_BACKEND_TARGET);
    expect(normalizeBackendTarget('   ')).toBe(DEFAULT_BACKEND_TARGET);
  });

  it('normalizes full URLs and bare host:port targets', () => {
    expect(normalizeBackendTarget('https://sparky.local:8443/api')).toBe('https://sparky.local:8443');
    expect(normalizeBackendTarget('sparky.local:8080')).toBe('http://sparky.local:8080');
    expect(normalizeBackendTarget('10.0.0.5:8080')).toBe('http://10.0.0.5:8080');
    expect(() => normalizeBackendTarget('ftp://sparky:21')).toThrow(/Unsupported backend protocol/);
  });

  it('preserves Host for localhost and rewrites Host/Origin for remote hosts', () => {
    expect(isLocalBackendTarget('http://localhost:8080')).toBe(true);
    expect(isLocalBackendTarget('http://127.0.0.1:8080')).toBe(true);
    expect(isLocalBackendTarget('https://sparky.local:8443')).toBe(false);

    const localCfg = buildApiProxyConfig('http://localhost:8080');
    expect(localCfg.target).toBe('http://localhost:8080');
    expect(localCfg.ws).toBe(true);
    expect(localCfg.changeOrigin).toBe(false);

    const remoteCfg = buildApiProxyConfig('https://sparky.local:8443', false);
    expect(remoteCfg.target).toBe('https://sparky.local:8443');
    expect(remoteCfg.ws).toBe(true);
    expect(remoteCfg.changeOrigin).toBe(true);
    expect(remoteCfg.secure).toBe(false);
    expect(remoteCfg.cookieDomainRewrite).toBe('');
    expect(typeof remoteCfg.configure).toBe('function');

    const strictCfg = buildApiProxyConfig('https://sparky.local:8443', true);
    expect(strictCfg.secure).toBe(true);
  });
});
