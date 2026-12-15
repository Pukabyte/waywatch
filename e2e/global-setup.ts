// Builds and starts the real Waywatch binary (with the embedded production UI)
// and the fake Jellyfin test fixture, each run with a fresh temporary data
// directory on a free loopback port. The returned function tears both down.
//
// Environment:
//   WAYWATCH_E2E_BINARY   use this prebuilt waywatch binary instead of building one
//   WAYWATCH_E2E_KEEP     keep the temporary data directory after the run

import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import readline from 'node:readline';
import type { FullConfig } from '@playwright/test';

const e2eDir = import.meta.dirname;
const repoRoot = path.resolve(e2eDir, '..');
const exe = process.platform === 'win32' ? '.exe' : '';

/** The fixture's accepted API key (see e2e/fakejellyfin/fake.go). */
const FAKE_API_KEY = 'e2e-fixture-api-key';

export default async function globalSetup(_config: FullConfig): Promise<() => Promise<void>> {
	const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'waywatch-e2e-'));
	const binDir = path.join(tmp, 'bin');
	const dataDir = path.join(tmp, 'data');
	const stateDir = path.join(tmp, 'state');
	const logDir = path.join(tmp, 'logs');
	for (const d of [binDir, dataDir, stateDir, logDir]) fs.mkdirSync(d, { recursive: true });

	const children: ChildProcess[] = [];
	const teardown = async () => {
		await Promise.all(children.map(stop));
		const keepLogs = path.join(e2eDir, 'test-results', 'server-logs');
		fs.mkdirSync(keepLogs, { recursive: true });
		for (const f of fs.readdirSync(logDir)) fs.copyFileSync(path.join(logDir, f), path.join(keepLogs, f));
		if (!process.env.WAYWATCH_E2E_KEEP) {
			fs.rmSync(tmp, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
		} else {
			console.log(`[e2e] kept ${tmp}`);
		}
	};

	try {
		const waywatchBin = process.env.WAYWATCH_E2E_BINARY
			? path.resolve(process.env.WAYWATCH_E2E_BINARY)
			: buildWaywatch(binDir);
		const fakeBin = goBuild(binDir, 'e2e-fakejellyfin', './e2e/fakejellyfin');

		const fake = spawn(fakeBin, ['-listen', '127.0.0.1:0', '-api-key', FAKE_API_KEY], {
			stdio: ['ignore', 'pipe', 'pipe']
		});
		children.push(fake);
		fake.stderr!.pipe(fs.createWriteStream(path.join(logDir, 'fakejellyfin.log')));
		const fakeUrl = await firstLine(fake, /^FAKE_JELLYFIN_URL=(.+)$/);

		const { url } = await startWaywatch(waywatchBin, dataDir, logDir, children);

		process.env.WAYWATCH_E2E_URL = url;
		process.env.WAYWATCH_E2E_STATE = stateDir;
		process.env.FAKE_JELLYFIN_URL = fakeUrl;
		process.env.FAKE_JELLYFIN_API_KEY = FAKE_API_KEY;
		console.log(`[e2e] waywatch at ${url}, fake Jellyfin fixture at ${fakeUrl}`);
	} catch (err) {
		await teardown();
		throw err;
	}
	return teardown;
}

function buildWaywatch(binDir: string): string {
	const page = path.join(repoRoot, 'internal', 'web', 'dist', '200.html');
	if (!fs.existsSync(page)) {
		throw new Error(
			'The production UI is not built (internal/web/dist/200.html is missing). ' +
				'Run `cd frontend && pnpm install && pnpm build` (or `make e2e`) first.'
		);
	}
	return goBuild(binDir, 'e2e-waywatch', './cmd/waywatch');
}

// Binaries get e2e- names so that stopping a developer's own `waywatch`
// process by name (taskkill /IM, pkill -x) does not end a test run.
function goBuild(binDir: string, name: string, pkg: string): string {
	const out = path.join(binDir, name + exe);
	execFileSync('go', ['build', '-trimpath', '-o', out, pkg], {
		cwd: repoRoot,
		stdio: 'inherit',
		env: { ...process.env, CGO_ENABLED: '0' }
	});
	return out;
}

/** Starts Waywatch on a free port; retries if another process grabbed the port first. */
async function startWaywatch(bin: string, dataDir: string, logDir: string, children: ChildProcess[]) {
	// Settings from the developer's shell must not leak into the run.
	const env: NodeJS.ProcessEnv = {};
	for (const [k, v] of Object.entries(process.env)) if (!k.startsWith('WAYWATCH_')) env[k] = v;

	let lastError: unknown;
	for (let attempt = 1; attempt <= 3; attempt++) {
		const port = await freePort();
		const url = `http://127.0.0.1:${port}`;
		const log = fs.createWriteStream(path.join(logDir, `waywatch-${attempt}.log`));
		const child = spawn(
			bin,
			['--listen', `127.0.0.1:${port}`, '--data-dir', dataDir, '--poll-interval', '2s', '--log-level', 'debug'],
			{ env, stdio: ['ignore', 'pipe', 'pipe'] }
		);
		// end: false keeps the log open until both streams are done, so a crash
		// message on stderr is not lost when stdout closes first.
		child.stdout!.pipe(log, { end: false });
		child.stderr!.pipe(log, { end: false });
		child.on('exit', (code, signal) => log.end(`\n[e2e] waywatch exited: code=${code} signal=${signal}\n`));
		children.push(child);
		try {
			await waitHealthy(url, child);
			return { url, child };
		} catch (err) {
			lastError = err;
			await stop(child);
		}
	}
	throw new Error(`Waywatch did not start: ${String(lastError)} (see e2e/test-results/server-logs/)`);
}

async function waitHealthy(url: string, child: ChildProcess): Promise<void> {
	const deadline = Date.now() + 30_000;
	while (Date.now() < deadline) {
		if (child.exitCode !== null) throw new Error(`exited with code ${child.exitCode}`);
		try {
			const res = await fetch(`${url}/healthz`);
			if (res.ok) return;
		} catch {
			// not listening yet
		}
		await new Promise((r) => setTimeout(r, 100));
	}
	throw new Error('timed out waiting for /healthz');
}

function freePort(): Promise<number> {
	return new Promise((resolve, reject) => {
		const srv = net.createServer();
		srv.unref();
		srv.on('error', reject);
		srv.listen(0, '127.0.0.1', () => {
			const { port } = srv.address() as net.AddressInfo;
			srv.close(() => resolve(port));
		});
	});
}

function firstLine(child: ChildProcess, pattern: RegExp): Promise<string> {
	return new Promise((resolve, reject) => {
		const rl = readline.createInterface({ input: child.stdout! });
		const timer = setTimeout(() => reject(new Error('fake Jellyfin fixture did not start')), 15_000);
		rl.on('line', (line) => {
			const m = pattern.exec(line.trim());
			if (m) {
				clearTimeout(timer);
				rl.close();
				resolve(m[1]);
			}
		});
		child.once('exit', (code) => reject(new Error(`fake Jellyfin fixture exited with code ${code}`)));
	});
}

function stop(child: ChildProcess): Promise<void> {
	if (child.exitCode !== null || child.signalCode !== null) return Promise.resolve();
	return new Promise((resolve) => {
		const timer = setTimeout(() => {
			child.kill('SIGKILL');
			resolve();
		}, 10_000);
		child.once('exit', () => {
			clearTimeout(timer);
			resolve();
		});
		child.kill('SIGTERM'); // graceful on Unix; terminates the process on Windows
	});
}
