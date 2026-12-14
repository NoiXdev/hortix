import { spawn, type ChildProcess } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer as createHttpServer, type IncomingHttpHeaders } from 'node:http';
import { createServer, type Server } from 'node:net';
import os from 'node:os';
import path from 'node:path';
import { expect, test as base, type Page, type TestInfo } from '@playwright/test';

export { expect };

/** The binary global-setup.ts builds with `make build`. */
const BINARY = path.resolve(import.meta.dirname, '..', '..', 'bin', 'hortix');

/** The public gRPC address every hub advertises; the enrollment snippet
 *  must carry it. Nothing listens there: no agent enrolls in these flows. */
const GRPC_PUBLIC_ADDR = 'hub.test:8443';

const START_TIMEOUT_MS = 15_000;
const STOP_TIMEOUT_MS = 10_000;
const START_ATTEMPTS = 3;

// The hub logs slog text lines. The setup token is the attribute of the
// WARN line internal/hubserver/services.go writes while no user exists;
// "hub listening" follows once both listeners are bound.
const TOKEN_ATTR = /\bsetup_token=("?)([^"\s]+)\1/;
const READY_MSG = /\bmsg="hub listening"/;

export interface Credentials {
  username: string;
  password: string;
}

export const ADMIN: Credentials = { username: 'admin', password: 'admin-password-e2e' };

/** A running hub of one test. */
export interface Hub {
  /** The origin the browser uses, e.g. http://127.0.0.1:54321. */
  url: string;
  /** hub.grpc_public_addr, as the enrollment snippet shows it. */
  grpcPublicAddr: string;
  /** The token the hub logged at start for the first admin. */
  setupToken: string;
  /** Creates the first admin through the API (POST /setup), for specs that
   *  do not test the setup screen. */
  createAdmin(user: Credentials): Promise<void>;
}

interface RunningHub extends Hub {
  /** The hub's output with the setup token removed. */
  log(): string;
  stop(): Promise<void>;
}

/** freePorts asks the OS for n distinct free loopback ports. They are held
 *  together until all are known, so the same port is never handed out
 *  twice; the hub may still lose one to another process before it binds,
 *  which startHub answers with a new attempt. */
async function freePorts(n: number): Promise<number[]> {
  const servers: Server[] = [];
  try {
    for (let i = 0; i < n; i++) {
      const server = createServer();
      servers.push(server);
      await new Promise<void>((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, '127.0.0.1', resolve);
      });
    }
    return servers.map((s) => {
      const addr = s.address();
      if (addr === null || typeof addr === 'string') throw new Error('free port: no TCP address');
      return addr.port;
    });
  } finally {
    await Promise.all(servers.map((s) => new Promise((resolve) => s.close(resolve))));
  }
}

/** The environment without any HORTIX_* variable of the shell running the
 *  suite, so a developer's settings never reach the test hub. */
function cleanEnv(): NodeJS.ProcessEnv {
  return Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith('HORTIX_')));
}

function exited(child: ChildProcess): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null) return Promise.resolve();
  return new Promise((resolve) => child.once('exit', () => resolve()));
}

async function stopChild(child: ChildProcess): Promise<void> {
  if (child.exitCode !== null || child.signalCode !== null) return;
  child.kill('SIGTERM');
  const timer = setTimeout(() => child.kill('SIGKILL'), STOP_TIMEOUT_MS);
  await exited(child);
  clearTimeout(timer);
}

/** startHub runs `hortix hub` on free ports with a fresh data directory and
 *  a random secret key, and returns once it listens and its setup token is
 *  known. A start that fails (a port taken in between) is tried again. */
async function startHub(): Promise<RunningHub> {
  let lastErr: unknown;
  for (let attempt = 1; attempt <= START_ATTEMPTS; attempt++) {
    try {
      return await startHubOnce();
    } catch (err) {
      lastErr = err;
    }
  }
  throw new Error(`start hub: ${String(lastErr)}`);
}

async function startHubOnce(): Promise<RunningHub> {
  const dataDir = mkdtempSync(path.join(os.tmpdir(), 'hortix-e2e-'));
  const [httpPort, grpcPort] = await freePorts(2);
  const url = `http://127.0.0.1:${httpPort}`;
  const child = spawn(BINARY, ['hub'], {
    env: {
      ...cleanEnv(),
      HORTIX_DATA_DIR: dataDir,
      HORTIX_SECRET_KEY: randomBytes(32).toString('hex'),
      HORTIX_HUB_LISTEN: `127.0.0.1:${httpPort}`,
      HORTIX_HUB_GRPC_LISTEN: `127.0.0.1:${grpcPort}`,
      HORTIX_HUB_GRPC_PUBLIC_ADDR: GRPC_PUBLIC_ADDR,
      // The browser's origin: the setup log line links to it. Plain http
      // keeps the session cookie without Secure, as on a LAN hub.
      HORTIX_HUB_PUBLIC_URL: url,
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  // A worker that dies without teardown must not leave the hub running.
  const killOnExit = () => child.kill('SIGKILL');
  process.once('exit', killOnExit);

  let output = '';
  let setupToken = '';
  const redacted = () => (setupToken ? output.split(setupToken).join('<setup-token>') : output.replace(TOKEN_ATTR, 'setup_token=<setup-token>'));
  const cleanup = async () => {
    await stopChild(child);
    process.removeListener('exit', killOnExit);
    rmSync(dataDir, { recursive: true, force: true });
  };

  try {
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error(`no "hub listening" within ${START_TIMEOUT_MS} ms`)), START_TIMEOUT_MS);
      const onData = (chunk: Buffer) => {
        output += chunk.toString();
        setupToken ||= TOKEN_ATTR.exec(output)?.[2] ?? '';
        if (READY_MSG.test(output)) {
          clearTimeout(timer);
          if (setupToken) resolve();
          else reject(new Error('the hub logged no setup token'));
        }
      };
      child.stdout?.on('data', onData);
      child.stderr?.on('data', onData);
      child.once('error', (err) => {
        clearTimeout(timer);
        reject(err);
      });
      child.once('exit', (code, signal) => {
        clearTimeout(timer);
        reject(new Error(`the hub exited (${signal ?? code})`));
      });
    });
  } catch (err) {
    await cleanup();
    throw new Error(`${err instanceof Error ? err.message : String(err)}\n${redacted()}`, { cause: err });
  }

  return {
    url,
    grpcPublicAddr: GRPC_PUBLIC_ADDR,
    setupToken,
    log: redacted,
    stop: cleanup,
    async createAdmin(user) {
      const res = await fetch(`${url}/api/v1/setup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: setupToken, username: user.username, password: user.password }),
      });
      if (res.status !== 204) throw new Error(`create admin: ${res.status} ${await res.text()}`);
    },
  };
}

async function attachLogOnFailure(hub: RunningHub, testInfo: TestInfo): Promise<void> {
  if (testInfo.status === testInfo.expectedStatus) return;
  await testInfo.attach('hub.log', { body: hub.log(), contentType: 'text/plain' });
}

/** One request a Receiver got. */
export interface Received {
  method: string;
  path: string;
  headers: IncomingHttpHeaders;
  /** The raw body, as signed. */
  body: string;
}

/** A local HTTP endpoint that stands in for a webhook receiver. */
export interface Receiver {
  /** The base URL, e.g. http://127.0.0.1:54321; any path is accepted. */
  url: string;
  /** The requests received so far, oldest first. */
  requests: Received[];
  /** next resolves with the next request not yet handed out, waiting up to
   *  `timeoutMs` for it. */
  next(timeoutMs?: number): Promise<Received>;
}

/** startReceiver listens on a free loopback port and answers every request
 *  204, recording it. */
async function startReceiver(): Promise<Receiver & { stop(): Promise<void> }> {
  const requests: Received[] = [];
  let handedOut = 0;
  const waiters: Array<() => void> = [];
  const server = createHttpServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      requests.push({ method: req.method ?? '', path: req.url ?? '', headers: req.headers, body: Buffer.concat(chunks).toString('utf8') });
      res.writeHead(204).end();
      waiters.splice(0).forEach((wake) => wake());
    });
  });
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', resolve);
  });
  const addr = server.address();
  if (addr === null || typeof addr === 'string') throw new Error('receiver: no TCP address');
  return {
    url: `http://127.0.0.1:${addr.port}`,
    requests,
    async next(timeoutMs = 15_000) {
      const deadline = Date.now() + timeoutMs;
      while (handedOut >= requests.length) {
        const left = deadline - Date.now();
        if (left <= 0) throw new Error(`receiver: no request within ${timeoutMs} ms`);
        await new Promise<void>((resolve) => {
          const timer = setTimeout(resolve, left);
          waiters.push(() => {
            clearTimeout(timer);
            resolve();
          });
        });
      }
      return requests[handedOut++];
    },
    stop: () =>
      new Promise<void>((resolve) => {
        server.close(() => resolve());
        // The hub's HTTP client keeps its connection alive; don't wait for it.
        server.closeAllConnections();
      }),
  };
}

/**
 * test gives every test its own hub (`hub`) and points the browser at it
 * (`baseURL`), so `page.goto('/targets')` opens that hub's UI. The hub is
 * stopped and its data directory removed after the test; on a failure its
 * log, without the setup token, is attached to the report. `receiver` is a
 * local HTTP endpoint for webhook channels, started only by the tests that
 * use it.
 */
export const test = base.extend<{ hub: Hub; receiver: Receiver }>({
  // Playwright reads a fixture's dependencies from the destructuring
  // pattern; this one has none.
  // eslint-disable-next-line no-empty-pattern
  hub: async ({}, use, testInfo) => {
    const hub = await startHub();
    try {
      await use(hub);
    } finally {
      await attachLogOnFailure(hub, testInfo);
      await hub.stop();
    }
  },
  baseURL: async ({ hub }, use) => {
    await use(hub.url);
  },
  // eslint-disable-next-line no-empty-pattern
  receiver: async ({}, use) => {
    const receiver = await startReceiver();
    try {
      await use(receiver);
    } finally {
      await receiver.stop();
    }
  },
});

/** signIn fills the login form the page shows (directly or after a
 *  redirect to /login) and waits until the app has left it. */
export async function signIn(page: Page, user: Credentials): Promise<void> {
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
  await page.getByLabel('Username').fill(user.username);
  await page.getByLabel('Password').fill(user.password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page).not.toHaveURL(/\/login/);
}

/** logOut signs out through the user menu (its trigger is named by the
 *  signed-in user) and waits for the login page. */
export async function logOut(page: Page, user: Credentials): Promise<void> {
  await page.getByRole('button', { name: user.username, exact: true }).click();
  await page.getByRole('menuitem', { name: 'Log out' }).click();
  await expect(page).toHaveURL(/\/login/);
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
}
