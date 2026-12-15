// Values published by global-setup.ts through the environment.

import path from 'node:path';

function required(name: string): string {
	const v = process.env[name];
	if (!v) throw new Error(`${name} is not set; run the suite with \`pnpm test\` in e2e/ so global setup runs.`);
	return v;
}

export const env = {
	/** Base URL of the Waywatch instance under test. */
	get url() {
		return required('WAYWATCH_E2E_URL');
	},
	/** Base URL of the fake Jellyfin test fixture. */
	get fakeUrl() {
		return required('FAKE_JELLYFIN_URL');
	},
	get fakeApiKey() {
		return required('FAKE_JELLYFIN_API_KEY');
	},
	get stateDir() {
		return required('WAYWATCH_E2E_STATE');
	}
};

/** The administrator created by the first-run setup project. */
export const ADMIN = { username: 'admin', password: 'e2e-admin-passphrase' } as const;

/** Signed-in browser state of the administrator, written by the setup project. */
export const adminStatePath = () => path.join(env.stateDir, 'admin.json');

/** A short suffix that keeps names unique within and across test retries. */
export function unique(prefix: string): string {
	return `${prefix}-${Date.now().toString(36)}${Math.floor(Math.random() * 1296).toString(36)}`;
}
