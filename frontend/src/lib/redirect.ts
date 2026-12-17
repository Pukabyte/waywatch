// Validation of the post-login redirect target (?next=). Only same-origin
// paths are allowed. Browsers drop tabs and newlines from URLs and treat a
// backslash like a slash, so "/\t/evil.example" or "/\\evil.example" would
// become a protocol-relative URL; parsing against a fixed origin catches
// every such form.

const BASE = 'http://waywatch.invalid';

/** Returns next as a same-origin path, or '/' when it is unsafe or empty. */
export function safeNext(next: string | null): string {
	if (!next || !next.startsWith('/')) return '/';
	let u: URL;
	try {
		u = new URL(next, BASE);
	} catch {
		return '/';
	}
	if (u.origin !== BASE) return '/';
	const path = u.pathname + u.search + u.hash;
	if (path.startsWith('//') || path.startsWith('/login') || path.startsWith('/setup')) return '/';
	return path;
}
