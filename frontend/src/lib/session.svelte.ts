// Authenticated principal, CSRF token and permission checks. The backend
// enforces every permission; the UI only hides what the caller cannot do.

import { forgetAll } from './async.svelte.ts';
import { goto } from '$app/navigation';
import { resolve } from '$app/paths';
import { api, ApiError, setCsrfToken, setUnauthorizedHandler } from './api.ts';
import { disablePushOnThisDevice } from './push.ts';
import type { MeResponse, Permission, Principal, SetupStatus } from './types.ts';

export const session = $state({
	principal: null as Principal | null,
	version: '',
	ssoName: '',
	ready: false,
	/** Password accepted; a second factor is still required. */
	mfaPending: false
});

let haveCsrf = false;

/**
 * Permissions whose routes act on every server at once. The backend refuses
 * them to accounts restricted to specific servers, whatever their role.
 */
const GLOBAL_PERMISSIONS: readonly Permission[] = ['accounts.manage', 'audit.view', 'settings.manage'];

export function can(perm: Permission): boolean {
	const p = session.principal;
	if (!p || p.mfa_pending) return false;
	if (p.server_scope && GLOBAL_PERMISSIONS.includes(perm)) return false;
	return p.permissions.includes('*') || p.permissions.includes(perm);
}

export function applyMe(me: MeResponse): void {
	session.principal = me.account;
	session.mfaPending = Boolean(me.account?.mfa_pending);
	setCsrfToken(me.csrf_token);
	haveCsrf = Boolean(me.csrf_token);
}

export function clearSession(): void {
	forgetAll();
	session.principal = null;
	session.mfaPending = false;
	setCsrfToken('');
	haveCsrf = false;
}

export type BootResult = 'ok' | 'login' | 'setup' | 'mfa';

/** Decides where the user belongs: setup wizard, login, or the app. */
export async function bootstrap(): Promise<BootResult> {
	// Asked together, so opening the app takes one round trip instead of two.
	const status = api.get<SetupStatus>('/api/v1/setup/status', { skipAuthRedirect: true });
	const me = api.get<MeResponse>('/api/v1/auth/me', { skipAuthRedirect: true });
	me.catch(() => {}); // Handled below, unless setup comes first.
	try {
		const st = await status;
		session.version = st.version;
		session.ssoName = st.sso_name ?? '';
		if (st.setup_required) return 'setup';
	} catch {
		// Fall through: /auth/me decides.
	}
	try {
		applyMe(await me);
		return session.mfaPending ? 'mfa' : 'ok';
	} catch (err) {
		if (err instanceof ApiError && err.status === 401) {
			return err.code === 'mfa_required' ? 'mfa' : 'login';
		}
		throw err;
	}
}

let redirecting = false;

/** Global 401 handler: go to /setup or /login, remembering the page. */
async function handleUnauthorized(code: string): Promise<void> {
	if (redirecting) return;
	redirecting = true;
	try {
		const here = location.pathname + location.search;
		if (code === 'mfa_required') {
			// Keep the CSRF token from login so the verification step can post.
			session.mfaPending = true;
			if (!here.startsWith('/login')) {
				await goto(resolve('/login') + '?step=mfa&next=' + encodeURIComponent(here), {
					replace: true
				});
			}
			return;
		}
		clearSession();
		let setup = false;
		try {
			setup = (
				await api.get<SetupStatus>('/api/v1/setup/status', { skipAuthRedirect: true })
			).setup_required;
		} catch {
			/* ignore */
		}
		if (setup) {
			await goto(resolve('/setup'), { replace: true });
		} else if (!here.startsWith('/login')) {
			await goto(resolve('/login') + '?next=' + encodeURIComponent(here), { replace: true });
		}
	} finally {
		redirecting = false;
	}
}

setUnauthorizedHandler((_path, code) => void handleUnauthorized(code));

/** Whether a CSRF token from a login response is held (needed for MFA verify). */
export function hasCsrf(): boolean {
	return haveCsrf;
}

/** Gets the CSRF token of a sign-in that waits for its code, after a reload or single sign-on. */
export async function resumeMfa(): Promise<boolean> {
	const { csrf_token } = await api.get<{ csrf_token: string }>('/api/v1/auth/totp/pending', { skipAuthRedirect: true });
	setCsrfToken(csrf_token);
	return (haveCsrf = Boolean(csrf_token));
}

export async function logout(): Promise<void> {
	if (import.meta.env.VITE_DEMO === '1') {
		const { toast } = await import('./toast.svelte.ts');
		toast('This is a demo: there is nothing to sign out of.', 'info');
		return;
	}
	try {
		// A shared browser must not keep receiving this account's notifications.
		await disablePushOnThisDevice();
		await api.post('/api/v1/auth/logout', {}, { skipAuthRedirect: true });
	} finally {
		clearSession();
		await goto(resolve('/login'), { replace: true });
	}
}

/** Only allow same-site relative redirect targets after login. */
export { safeNext } from './redirect.ts';
