// RFC 6238 TOTP (SHA-1, 30 s steps, 6 digits), the parameters Waywatch uses,
// computed independently from the server's implementation.

import { createHmac } from 'node:crypto';

const STEP_SECONDS = 30;

function base32Decode(input: string): Buffer {
	const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';
	const clean = input.toUpperCase().replace(/[\s=]/g, '');
	let bits = 0;
	let value = 0;
	const out: number[] = [];
	for (const ch of clean) {
		const idx = alphabet.indexOf(ch);
		if (idx < 0) throw new Error(`invalid base32 character ${ch}`);
		value = (value << 5) | idx;
		bits += 5;
		if (bits >= 8) {
			out.push((value >>> (bits - 8)) & 0xff);
			bits -= 8;
		}
	}
	return Buffer.from(out);
}

/** The time step (RFC 6238 "T") for a Unix time in milliseconds. */
export function stepAt(ms: number): number {
	return Math.floor(ms / 1000 / STEP_SECONDS);
}

/** The 6-digit code for a base32 secret at a given time step (RFC 4226 HOTP). */
export function totpCode(secret: string, step: number): string {
	const counter = Buffer.alloc(8);
	counter.writeBigUInt64BE(BigInt(step));
	const mac = createHmac('sha1', base32Decode(secret)).update(counter).digest();
	const offset = mac[mac.length - 1] & 0x0f;
	const bin = (mac.readUInt32BE(offset) & 0x7fffffff) % 1_000_000;
	return bin.toString().padStart(6, '0');
}

/** Reads the secret from an otpauth:// enrollment URL. */
export function secretFromOtpauth(url: string): string {
	const secret = new URL(url).searchParams.get('secret');
	if (!secret) throw new Error(`no secret in ${url}`);
	return secret;
}
