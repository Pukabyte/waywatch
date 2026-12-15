/// <reference no-default-lib="true"/>
/// <reference lib="esnext" />
/// <reference lib="webworker" />
// Caches only the app shell and static build assets. API responses (anything
// under /api/) are never cached or intercepted: they always go to the network.
import { self } from '$app/service-worker';
import { version } from '$app/env';
import { immutable, assets } from '$app/manifest';

const CACHE = `waywatch-shell-${version}`;
const SHELL = '/';

// Manifest paths are relative to the base path, which is the site root.
const abs = (p: string) => (p.startsWith('/') ? p : `/${p}`);
const ASSETS: string[] = [
	...immutable.map((a) => abs(a.path)),
	...assets.filter((a) => !a.path.endsWith('README.txt')).map((a) => abs(a.path))
];

self.addEventListener('install', (event) => {
	event.waitUntil(
		(async () => {
			const cache = await caches.open(CACHE);
			await cache.addAll(ASSETS);
			// The SPA fallback page; any navigation can be served from it offline.
			await cache.add(new Request(SHELL, { cache: 'reload' }));
			await self.skipWaiting();
		})()
	);
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		(async () => {
			for (const key of await caches.keys()) {
				if (key !== CACHE) await caches.delete(key);
			}
			await self.clients.claim();
		})()
	);
});

self.addEventListener('fetch', (event) => {
	const req = event.request;
	if (req.method !== 'GET') return;
	const url = new URL(req.url);
	if (url.origin !== self.location.origin) return;
	if (url.pathname.startsWith('/api/') || url.pathname === '/healthz') return;

	if (ASSETS.includes(url.pathname)) {
		event.respondWith(
			(async () => {
				const cache = await caches.open(CACHE);
				return (await cache.match(url.pathname)) ?? fetch(req);
			})()
		);
		return;
	}

	if (req.mode === 'navigate') {
		// Network first so a new deployment is picked up; cached shell when offline.
		event.respondWith(
			(async () => {
				try {
					return await fetch(req);
				} catch (err) {
					const cached = await (await caches.open(CACHE)).match(SHELL);
					if (cached) return cached;
					throw err;
				}
			})()
		);
	}
});
