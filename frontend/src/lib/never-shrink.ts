/**
 * Stops an element getting shorter as its live content comes and goes, so the
 * content below does not bounce. A width change (window resize) starts over.
 */
export function neverShrink(node: HTMLElement, enabled = true) {
	let width = 0;
	let tallest = 0;
	const observer = new ResizeObserver(() => {
		if (!enabled) return;
		if (node.offsetWidth !== width) {
			width = node.offsetWidth;
			tallest = 0;
			node.style.minHeight = '';
		}
		if (node.offsetHeight > tallest) {
			tallest = node.offsetHeight;
			node.style.minHeight = `${tallest}px`;
		}
	});
	observer.observe(node);
	return {
		update(next: boolean) {
			enabled = next;
			tallest = 0;
			node.style.minHeight = '';
		},
		destroy: () => observer.disconnect()
	};
}
