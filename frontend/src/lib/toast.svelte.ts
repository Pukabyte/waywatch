// Transient confirmations announced via an aria-live region.

export interface Toast {
	id: number;
	kind: 'ok' | 'bad' | 'info';
	text: string;
}

export const toasts = $state<Toast[]>([]);
let seq = 0;

export function toast(text: string, kind: Toast['kind'] = 'ok', ms = 4500): void {
	const id = ++seq;
	toasts.push({ id, kind, text });
	setTimeout(() => dismissToast(id), ms);
}

export function dismissToast(id: number): void {
	const i = toasts.findIndex((t) => t.id === id);
	if (i >= 0) toasts.splice(i, 1);
}
