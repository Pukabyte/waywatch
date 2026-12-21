// "Install app" support. Chromium-based browsers fire beforeinstallprompt
// when the web app manifest and service worker qualify; the event is kept
// so Settings can offer an Install button. Safari and Firefox never fire it:
// iOS users install through Share > Add to Home Screen, which the Settings
// text explains.

interface InstallPromptEvent extends Event {
	prompt(): Promise<void>;
	userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>;
}

class InstallState {
	/** The browser offers an install prompt right now. */
	available = $state(false);
	/** Running as an installed app already. */
	installed = $state(false);
	private event: InstallPromptEvent | null = null;
	private started = false;

	start() {
		if (this.started || typeof window === 'undefined') return;
		this.started = true;
		this.installed = isStandalone();
		window.addEventListener('beforeinstallprompt', (e) => {
			e.preventDefault(); // keep it for our own button
			this.event = e as InstallPromptEvent;
			this.available = true;
		});
		window.addEventListener('appinstalled', () => {
			this.event = null;
			this.available = false;
			this.installed = true;
		});
	}

	/** Shows the browser's install dialog. Returns whether the user accepted. */
	async install(): Promise<boolean> {
		const e = this.event;
		if (!e) return false;
		this.event = null; // a prompt event works once
		this.available = false;
		await e.prompt();
		const { outcome } = await e.userChoice;
		return outcome === 'accepted';
	}
}

export function isStandalone(): boolean {
	if (typeof window === 'undefined') return false;
	return (
		window.matchMedia?.('(display-mode: standalone)').matches ||
		(navigator as Navigator & { standalone?: boolean }).standalone === true
	);
}

export const installApp = new InstallState();
