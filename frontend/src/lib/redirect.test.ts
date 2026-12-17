import { describe, expect, it } from 'vitest';
import { safeNext } from './redirect.ts';

describe('safeNext', () => {
	it('keeps same-origin paths with query and hash', () => {
		expect(safeNext('/history?play=3#x')).toBe('/history?play=3#x');
		expect(safeNext('/users/7')).toBe('/users/7');
	});
	it('falls back to / for empty, relative and absolute targets', () => {
		for (const v of [null, '', 'history', 'https://evil.example/', 'javascript:alert(1)']) {
			expect(safeNext(v)).toBe('/');
		}
	});
	it('refuses protocol-relative forms, including obfuscated ones', () => {
		for (const v of ['//evil.example', '/\\evil.example', '/\t/evil.example', '/\n/evil.example', '/%09/x', '\\\\evil.example']) {
			const out = safeNext(v);
			expect(new URL(out, 'http://app.test').origin).toBe('http://app.test');
		}
		expect(safeNext('/\t/evil.example')).toBe('/');
	});
	it('does not loop back to login or setup', () => {
		expect(safeNext('/login?next=/x')).toBe('/');
		expect(safeNext('/setup')).toBe('/');
	});
});
