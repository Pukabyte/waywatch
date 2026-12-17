import { describe, expect, it } from 'vitest';
import {
	base64UrlToBytes,
	bytesToBase64Url,
	deviceLabel,
	endpointHash,
	pushServiceName,
	pushUnsupportedReason,
	sameKey,
	unsupportedText,
	type PushEnv
} from './push.ts';

const full: PushEnv = {
	isSecureContext: true,
	hasServiceWorker: true,
	hasPushManager: true,
	hasNotification: true,
	userAgent: 'Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0',
	standalone: false,
	maxTouchPoints: 0
};

describe('pushUnsupportedReason', () => {
	it('accepts a secure, capable browser', () => {
		expect(pushUnsupportedReason(full)).toBeNull();
	});
	it('requires a secure context first', () => {
		expect(pushUnsupportedReason({ ...full, isSecureContext: false })).toBe('insecure');
	});
	it('explains the home screen requirement on iOS', () => {
		const ios = {
			...full,
			hasPushManager: false,
			userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile Safari/604.1'
		};
		expect(pushUnsupportedReason(ios)).toBe('ios-not-installed');
		// iPadOS identifies as a Mac with touch.
		const ipad = { ...ios, userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Safari/605.1.15', maxTouchPoints: 5 };
		expect(pushUnsupportedReason(ipad)).toBe('ios-not-installed');
		expect(pushUnsupportedReason({ ...ios, standalone: true })).toBe('unsupported');
	});
	it('reports other browsers without the Push API', () => {
		expect(pushUnsupportedReason({ ...full, hasPushManager: false })).toBe('unsupported');
		expect(unsupportedText('insecure').body).toContain('HTTPS');
	});
});

describe('base64url', () => {
	it('round-trips and accepts padding', () => {
		const bytes = new Uint8Array([0, 251, 255, 62, 63, 4]);
		const s = bytesToBase64Url(bytes);
		expect(s).not.toMatch(/[+/=]/);
		expect([...base64UrlToBytes(s)]).toEqual([...bytes]);
		expect([...base64UrlToBytes(s + '==')]).toEqual([...bytes]);
	});
	it('compares subscription keys', () => {
		const key = new Uint8Array([4, 1, 2, 3]);
		expect(sameKey(key.buffer, bytesToBase64Url(key))).toBe(true);
		expect(sameKey(key.buffer, 'BAECBA')).toBe(false);
		expect(sameKey(null, 'BAECAw')).toBe(false);
	});
});

describe('endpointHash', () => {
	it('is the hex SHA-256 of the endpoint, as the server computes it', async () => {
		// sha256("abc")
		expect(await endpointHash('abc')).toBe('ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad');
	});
});

describe('display helpers', () => {
	it('describes devices', () => {
		expect(deviceLabel(full.userAgent)).toBe('Firefox on Linux');
		expect(
			deviceLabel('Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36 Edg/140.0')
		).toBe('Edge on Windows');
		expect(deviceLabel('Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/140.0 Mobile Safari/537.36')).toBe(
			'Chrome on Android'
		);
		expect(deviceLabel('curl/8')).toBe('Browser');
	});
	it('names push services', () => {
		expect(pushServiceName('fcm.googleapis.com')).toBe('Google');
		expect(pushServiceName('updates.push.services.mozilla.com')).toBe('Mozilla');
		expect(pushServiceName('web.push.apple.com')).toBe('Apple');
		expect(pushServiceName('wns2-par02p.notify.windows.com')).toBe('Microsoft');
		expect(pushServiceName('push.example.org')).toBe('push.example.org');
	});
});
