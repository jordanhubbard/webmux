import net, { type ListenOptions, type Server } from 'node:net';

export interface PlaywrightPort { port: number; source: 'explicit' | 'allocated' }

type Reserve = (options: ListenOptions) => Promise<Server>;

export async function reserveFixturePort(options: ListenOptions): Promise<Server> {
  const server = net.createServer(socket => socket.destroy());
  return new Promise((resolve, reject) => {
    const failed = (error: Error) => reject(error);
    server.once('error', failed);
    server.once('listening', () => { server.off('error', failed); resolve(server); });
    server.listen(options);
  });
}

// Allocate only an unselected default. An explicit port retains Playwright's
// original occupied-listener refusal. Release the probe before Playwright's own
// availability check; a later bind race still fails rather than borrowing a server.
export async function selectPlaywrightPort(env: NodeJS.ProcessEnv, reserve: Reserve = reserveFixturePort): Promise<PlaywrightPort> {
  if (env.WEBMUX_E2E_PORT !== undefined && env.WEBMUX_E2E_PORT !== '') {
    const port = Number(env.WEBMUX_E2E_PORT);
    if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('WEBMUX_E2E_PORT must select an integer port from 1 through 65535');
    return { port, source: 'explicit' };
  }
  let server: Server;
  try {
    // Reserve both address families together where the OS supports dual stack.
    server = await reserve({ port: 0, host: '::', ipv6Only: false, exclusive: true });
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (!['EAFNOSUPPORT', 'EPROTONOSUPPORT', 'EADDRNOTAVAIL'].includes(code ?? '')) throw error;
    server = await reserve({ port: 0, host: '0.0.0.0', exclusive: true });
  }
  try {
    const address = server.address();
    if (address === null || typeof address === 'string' || address.port < 1 || address.port > 65535) throw new Error('Browser fixture did not allocate a TCP port');
    return { port: address.port, source: 'allocated' };
  } finally {
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
  }
}
