import { resolve } from '$app/paths';

/**
 * The page path without any base path the app is served under. Waywatch itself
 * lives at the root of its host (so this returns the path unchanged); only the
 * static demo is built under a base such as /waywatch.
 */
export function appPath(pathname: string): string {
	const base = resolve('').replace(/\/$/, '');
	if (!base || !pathname.startsWith(base)) return pathname;
	return pathname.slice(base.length) || '/';
}
