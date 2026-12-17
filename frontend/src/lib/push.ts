// Browser push notifications (Web Push) for the signed-in account: API types,
// support detection and small encoders. The service worker
// (src/service-worker/index.ts) shows the notifications; the server encrypts
// and sends them (internal/notify/push.go).

import { api } from './api.ts';

// ---------------------------------------------------------------- API types

export interface PushDevice {
	id: number;
	label: string;
	push_service: string;
	/** Hex SHA-256 of the endpoint, so a browser can find its own entry. */
	endpoint_hash: string;
	created_at: number;
	updated_at: number;
	last_success_at: number | null;
	last_error_at: number | null;
	last_error: string;
}

export interface PushStatus {
	/** An administrator created a Browser push channel. */
	available: boolean;
	reason?: string;
	enabled_channels: number;
	/** VAPID public key (base64url); the browser binds its subscription to it. */
	public_key?: string;
	max_devices: number;
	devices: PushDevice[];
}

export interface PushTestResult {
	ok: boolean;
	error?: string;
	/** The push service reported the subscription expired; it was removed. */
	removed: boolean;
}

export const PUSH_STATUS_PATH = '/api/v1/notifications/push';

// ---------------------------------------------------------------- support

export type PushUnsupportedReason = 'insecure' | 'ios-not-installed' | 'unsupported';

export interface PushEnv {
	isSecureContext: boolean;
	hasServiceWorker: boolean;
	hasPushManager: boolean;
	hasNotification: boolean;
	userAgent: string;
	/** Running as an installed (home screen) app. */
	standalone: boolean;
	maxTouchPoints: number;
}

export function currentPushEnv(): PushEnv {
	const nav = navigator as Navigator & { standalone?: boolean };
	return {
		isSecureContext: window.isSecureContext,
		hasServiceWorker: 'serviceWorker' in navigator,
		hasPushManager: 'PushManager' in window,
		hasNotification: 'Notification' in window,
		userAgent: navigator.userAgent,
		standalone: nav.standalone === true || window.matchMedia?.('(display-mode: standalone)').matches === true,
		maxTouchPoints: navigator.maxTouchPoints ?? 0
	};
}

function isIOS(env: PushEnv): boolean {
	// iPadOS reports a Mac user agent; touch support tells them apart.
	return /iPhone|iPad|iPod/.test(env.userAgent) || (/Macintosh/.test(env.userAgent) && env.maxTouchPoints > 1);
}

/** Why this browser cannot use push notifications, or null when it can. */
export function pushUnsupportedReason(env: PushEnv): PushUnsupportedReason | null {
	if (!env.isSecureContext) return 'insecure';
	if (env.hasServiceWorker && env.hasPushManager && env.hasNotification) return null;
	if (isIOS(env) && !env.standalone) return 'ios-not-installed';
	return 'unsupported';
}

export function unsupportedText(reason: PushUnsupportedReason): { title: string; body: string } {
	switch (reason) {
		case 'insecure':
			return {
				title: 'Needs a secure connection',
				body: 'Browsers only allow notifications on pages opened over HTTPS (or at http://localhost on the same computer). Open Waywatch through an https:// address to turn them on.'
			};
		case 'ios-not-installed':
			return {
				title: 'Add Waywatch to the Home Screen first',
				body: 'On iPhone and iPad (iOS 16.4 or later), notifications work only in the installed app: tap Share, then Add to Home Screen, open Waywatch from there and turn notifications on.'
			};
		default:
			return {
				title: 'Not supported by this browser',
				body: 'This browser does not support web push notifications. Recent versions of Chrome, Edge, Firefox and Safari do.'
			};
	}
}

// ---------------------------------------------------------------- encoding

/** Decodes base64url (with or without padding). */
export function base64UrlToBytes(s: string): Uint8Array<ArrayBuffer> {
	const b64 = s.replace(/=+$/, '').replace(/-/g, '+').replace(/_/g, '/');
	const bin = atob(b64 + '='.repeat((4 - (b64.length % 4)) % 4));
	const out = new Uint8Array(bin.length);
	for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
	return out;
}

export function bytesToBase64Url(b: ArrayBuffer | Uint8Array): string {
	const bytes = b instanceof Uint8Array ? b : new Uint8Array(b);
	let bin = '';
	for (const x of bytes) bin += String.fromCharCode(x);
	return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

/** Whether a subscription's applicationServerKey is the server's current key. */
export function sameKey(key: ArrayBuffer | null | undefined, publicKey: string | undefined): boolean {
	if (!key || !publicKey) return false;
	return bytesToBase64Url(key) === publicKey.replace(/=+$/, '');
}

/** Hex SHA-256 of a push endpoint, matching PushDevice.endpoint_hash. */
export async function endpointHash(endpoint: string): Promise<string> {
	const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(endpoint.trim()));
	return [...new Uint8Array(digest)].map((x) => x.toString(16).padStart(2, '0')).join('');
}

// ---------------------------------------------------------------- display

/** A short device description such as "Firefox on Linux". */
export function deviceLabel(ua: string): string {
	const browser = /Edg\//.test(ua)
		? 'Edge'
		: /OPR\/|Opera/.test(ua)
			? 'Opera'
			: /Firefox\/|FxiOS/.test(ua)
				? 'Firefox'
				: /Chrome\/|CriOS/.test(ua)
					? 'Chrome'
					: /Safari\//.test(ua)
						? 'Safari'
						: 'Browser';
	const os = /Android/.test(ua)
		? 'Android'
		: /iPhone|iPod/.test(ua)
			? 'iPhone'
			: /iPad/.test(ua)
				? 'iPad'
				: /Windows/.test(ua)
					? 'Windows'
					: /Mac OS X|Macintosh/.test(ua)
						? 'macOS'
						: /CrOS/.test(ua)
							? 'ChromeOS'
							: /Linux/.test(ua)
								? 'Linux'
								: '';
	return os ? `${browser} on ${os}` : browser;
}

/** The vendor behind a push service host, for the device list. */
export function pushServiceName(host: string): string {
	const h = host.toLowerCase();
	if (h === 'fcm.googleapis.com' || h.endsWith('.googleapis.com')) return 'Google';
	if (h.endsWith('.mozilla.com')) return 'Mozilla';
	if (h.endsWith('.push.apple.com')) return 'Apple';
	if (h.endsWith('.notify.windows.com')) return 'Microsoft';
	return h;
}

// ---------------------------------------------------------------- this browser

/** The service worker registration, if the app's worker is installed. */
export async function swRegistration(): Promise<ServiceWorkerRegistration | null> {
	if (!('serviceWorker' in navigator)) return null;
	return (await navigator.serviceWorker.getRegistration('/')) ?? null;
}

/**
 * Turns push off for this browser: removes the server's record for its
 * endpoint and unsubscribes locally. Called when signing out so a shared
 * browser stops receiving the account's notifications. Never throws.
 */
export async function disablePushOnThisDevice(): Promise<void> {
	try {
		if (!window.isSecureContext || !('PushManager' in window)) return;
		const reg = await swRegistration();
		const sub = await reg?.pushManager.getSubscription();
		if (!sub) return;
		try {
			await api.post('/api/v1/notifications/push/unsubscribe', { endpoint: sub.endpoint }, { skipAuthRedirect: true });
		} finally {
			await sub.unsubscribe();
		}
	} catch {
		/* best effort: the server also drops subscriptions the push service reports expired */
	}
}
