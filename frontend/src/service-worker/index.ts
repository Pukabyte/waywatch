/// <reference no-default-lib="true"/>
/// <reference lib="esnext" />
/// <reference lib="webworker" />
// Caches only the app shell and static build assets. API responses (anything
// under /api/) are never cached or intercepted: they always go to the network.
// Also shows browser push notifications (see the end of this file); their
// content is never stored.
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

// ---------------------------------------------------------------- push

// Payload sent by internal/notify/push.go, decrypted by the browser. Only
// what the in-app inbox shows: title, text, severity and a same-origin link.
interface PushPayload {
	title?: unknown;
	body?: unknown;
	url?: unknown;
	severity?: unknown;
	test?: unknown;
}

/** A path on this origin; anything else falls back to the start page. */
function sameOriginPath(raw: unknown): string {
	if (typeof raw === 'string') {
		try {
			const u = new URL(raw, self.location.origin);
			if (u.origin === self.location.origin) return u.pathname + u.search + u.hash;
		} catch {
			/* not a URL */
		}
	}
	return '/';
}

self.addEventListener('push', (event) => {
	let data: PushPayload = {};
	try {
		data = (event.data?.json() as PushPayload | null) ?? {};
	} catch {
		data = {};
	}
	const title = typeof data.title === 'string' && data.title.trim() ? data.title : 'Waywatch';
	// Every push must show a notification (userVisibleOnly), even if the
	// payload is unreadable.
	event.waitUntil(
		self.registration.showNotification(title, {
			body: typeof data.body === 'string' ? data.body : '',
			icon: '/icons/icon-192.png',
			lang: 'en',
			requireInteraction: data.severity === 'critical',
			data: { url: sameOriginPath(data.url) }
		})
	);
});

// Focus an open Waywatch window and show the linked page, or open one.
self.addEventListener('notificationclick', (event) => {
	event.notification.close();
	const target = new URL(sameOriginPath((event.notification.data as { url?: unknown } | null)?.url), self.location.origin).href;
	event.waitUntil(
		(async () => {
			const windows = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
			const win = windows.find((c) => new URL(c.url).origin === self.location.origin);
			if (win) {
				const focused = await win.focus();
				try {
					await focused.navigate(target);
				} catch {
					/* a window this worker does not control cannot be navigated; it is focused */
				}
				return;
			}
			await self.clients.openWindow(target);
		})()
	);
});
