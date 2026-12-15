// A shared one-second clock for progress interpolation and relative times.

export const clock = $state({ now: Date.now() });

let timer: ReturnType<typeof setInterval> | null = null;

export function startClock(): void {
	if (timer || typeof window === 'undefined') return;
	timer = setInterval(() => {
		clock.now = Date.now();
	}, 1000);
}
