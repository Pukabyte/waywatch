<script lang="ts">
	// On/off switch with a visible text state, so it never relies on colour.
	interface Props {
		checked: boolean;
		/** Accessible name, e.g. "Enable rule Plays". */
		label: string;
		disabled?: boolean;
		busy?: boolean;
		onchange: (next: boolean) => void;
	}
	let { checked, label, disabled = false, busy = false, onchange }: Props = $props();
</script>

<button
	type="button"
	role="switch"
	aria-checked={checked}
	aria-label={label}
	aria-busy={busy || undefined}
	disabled={disabled || busy}
	onclick={() => onchange(!checked)}
	class="group inline-flex items-center gap-2 rounded-md py-0.5 text-xs font-medium text-muted disabled:cursor-not-allowed disabled:opacity-60"
>
	<span
		class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors {checked
			? 'border-transparent bg-accent'
			: 'border-line-strong bg-sunken'}"
		aria-hidden="true"
	>
		<span
			class="size-3.5 rounded-full shadow transition-transform {checked
				? 'translate-x-[1.125rem] bg-accent-fg'
				: 'translate-x-0.5 bg-subtle'}"
		></span>
	</span>
	<span aria-hidden="true" class="w-6 text-left">{checked ? 'On' : 'Off'}</span>
</button>
