// What went wrong with single sign-on. The server only sends back a code.

const MESSAGES: Record<string, { title: string; hint: string }> = {
	expired: { title: 'The sign-in took too long.', hint: 'Start it again, and finish it in the same browser within 10 minutes.' },
	unknown: { title: 'No Waywatch account belongs to this sign-in.', hint: 'Sign in with your password and connect it under Settings → My account, or ask an administrator.' },
	taken: { title: 'This sign-in is already connected to another account.', hint: 'Each one can only belong to one Waywatch account.' },
	refused: { title: 'The sign-in was cancelled or refused.', hint: 'The sign-in service may not allow you to use Waywatch.' },
	disabled: { title: 'This account is disabled.', hint: 'Ask an administrator.' },
	unreachable: { title: 'The sign-in service did not answer.', hint: 'Try again later, or use your password.' }
};

export function ssoError(code: string | null): { title: string; hint: string } | null {
	if (!code || code === 'linked') return null;
	return MESSAGES[code] ?? { title: 'The sign-in did not work.', hint: 'The log of Waywatch says why.' };
}
