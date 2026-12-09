import test from 'node:test';
import assert from 'node:assert/strict';
import path from 'node:path';
import { privateKeyringEnvironment, withPrivateBrowserKeyring } from './private-browser-keyring.mts';

test('private browser credentials cannot inherit desktop bus routing or vault directories', () => {
  const original = {
    HOME: '/owner', WEBMUX_HOME: '/application', PATH: '/tools',
    DBUS_SESSION_BUS_ADDRESS: 'personal-bus', DBUS_STARTER_ADDRESS: 'personal-starter', DBUS_STARTER_BUS_TYPE: 'session',
    GNOME_KEYRING_CONTROL: '/personal-control', GNOME_KEYRING_PID: '123',
    XDG_DATA_HOME: '/personal-data', XDG_CONFIG_HOME: '/personal-config', XDG_CACHE_HOME: '/personal-cache',
    XDG_RUNTIME_DIR: '/personal-runtime', XDG_CURRENT_DESKTOP: 'KDE', KDE_FULL_SESSION: 'true', KDE_SESSION_VERSION: '6',
    SESSION_MANAGER: 'personal-manager', DESKTOP_STARTUP_ID: 'personal-startup', TMPDIR: '/personal-tmp',
  };
  const directory = path.resolve('private-fixture');
  const env = privateKeyringEnvironment(original, directory);
  assert.equal(env.HOME, original.HOME);
  assert.equal(env.WEBMUX_HOME, original.WEBMUX_HOME);
  assert.equal(env.PATH, original.PATH);
  for (const name of Object.keys(original)) {
    if (name.startsWith('DBUS_') || ['GNOME_KEYRING_PID', 'KDE_FULL_SESSION', 'KDE_SESSION_VERSION', 'SESSION_MANAGER', 'DESKTOP_STARTUP_ID'].includes(name)) {
      assert.equal(env[name], undefined, name);
    }
  }
  for (const name of ['XDG_DATA_HOME', 'XDG_CONFIG_HOME', 'XDG_CACHE_HOME', 'XDG_RUNTIME_DIR', 'TMPDIR', 'GNOME_KEYRING_CONTROL']) {
    const relative = path.relative(directory, env[name]!);
    assert.ok(relative && !relative.startsWith('..') && !path.isAbsolute(relative), name);
  }
  assert.equal(env.XDG_CURRENT_DESKTOP, 'GNOME');
  assert.equal(env.PLAYWRIGHT_BROWSERS_PATH, path.join(original.XDG_CACHE_HOME, 'ms-playwright'));
  assert.equal(env.GOCACHE, path.join(original.XDG_CACHE_HOME, 'go-build'));
  assert.equal(env.TEST_TELEMETRY_DIR, path.join(original.XDG_CONFIG_HOME, 'go', 'telemetry'));
  assert.equal(original.DBUS_SESSION_BUS_ADDRESS, 'personal-bus');
});

test('private vault retains an explicitly selected Go cache', () => {
  assert.equal(privateKeyringEnvironment({ GOCACHE: '/compiled/packages' }, '/fixture').GOCACHE, '/compiled/packages');
  assert.equal(privateKeyringEnvironment({ GOCACHE: 'off' }, '/fixture').GOCACHE, 'off');
});

test('private vault retains Go telemetry directory selection without changing its mode', () => {
  assert.equal(privateKeyringEnvironment({ HOME: '/owner' }, '/fixture').TEST_TELEMETRY_DIR,
    path.join('/owner', '.config', 'go', 'telemetry'));
  for (const directory of ['/selected/telemetry', './relative-telemetry']) {
    assert.equal(privateKeyringEnvironment({ TEST_TELEMETRY_DIR: directory }, '/fixture').TEST_TELEMETRY_DIR, directory);
  }
});

test('private vault preserves explicit and hermetic Playwright registries', () => {
  for (const cache of ['/installed/browsers', '0', './relative-browsers']) {
    assert.equal(privateKeyringEnvironment({ PLAYWRIGHT_BROWSERS_PATH: cache }, '/fixture').PLAYWRIGHT_BROWSERS_PATH, cache);
  }
});

test('missing native service tools refuse the fixture before application launch', async () => {
  let launched = false;
  await assert.rejects(withPrivateBrowserKeyring({ PATH: '/nonexistent-webmux-tools' }, async () => { launched = true; }),
    /requires its own encrypted Secret Service/);
  assert.equal(launched, false);
});
