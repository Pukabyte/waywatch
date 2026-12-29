<script lang="ts" module>
	export interface PickOption {
		id: number;
		label: string;
		/** Tells options with the same label apart. */
		detail?: string;
	}
	export interface PickResult {
		items: PickOption[];
		/** More match than are listed. */
		more?: boolean;
		/** Shown under the list instead of the hint to keep typing. */
		note?: string;
	}
</script>

<script lang="ts">
	// Search-as-you-type choice of one entry from a list too long for a
	// <select>: the ARIA combobox pattern with results from the server.
	import { untrack } from 'svelte';
	import { errorText } from '../api.ts';
	import Icon from './Icon.svelte';

	interface Props {
		/** Id of the input, for its <label>. */
		id: string;
		selected?: PickOption | null;
		/** True while there is typed text that is not a choice. */
		unresolved?: boolean;
		search: (q: string, signal: AbortSignal) => Promise<PickResult>;
		onchange?: (o: PickOption | null) => void;
		/** Empty the field after a choice, to add several one by one. */
		clearOnPick?: boolean;
		placeholder?: string;
		invalid?: boolean;
		describedby?: string;
	}
	let {
		id,
		selected = $bindable(null),
		unresolved = $bindable(false),
		search,
		onchange,
		clearOnPick = false,
		placeholder = 'Type a name',
		invalid = false,
		describedby
	}: Props = $props();

	let text = $state(untrack(() => selected?.label ?? ''));
	let open = $state(false);
	let active = $state(-1);
	let result = $state<PickResult | null>(null);
	let shownFor = $state('');
	let failed = $state('');
	let loading = $state(false);
	let input: HTMLInputElement | undefined = $state();
	let popup: HTMLDivElement | undefined = $state();
	let place = $state('');
	let timer: ReturnType<typeof setTimeout> | undefined;
	let ctrl: AbortController | null = null;

	const items = $derived(result?.items ?? []);
	const optionId = (i: number) => `${id}-o${i}`;

	$effect(() => () => {
		clearTimeout(timer);
		ctrl?.abort();
	});

	async function run(q: string) {
		ctrl?.abort();
		const c = new AbortController();
		ctrl = c;
		loading = true;
		try {
			const r = await search(q, c.signal);
			if (c.signal.aborted) return;
			result = r;
			shownFor = q;
			failed = '';
			active = q && r.items.length ? 0 : -1;
		} catch (err) {
			if (c.signal.aborted) return;
			result = null;
			active = -1;
			failed = errorText(err).message;
		}
		loading = false;
	}

	function show() {
		if (open) return;
		open = true;
		void run(selected ? '' : text.trim());
	}
	function hide() {
		open = false;
		active = -1;
		clearTimeout(timer);
		ctrl?.abort();
	}

	function onInput() {
		open = true;
		// Nothing is active until the new results are in, so Enter cannot pick an old one.
		active = -1;
		ctrl?.abort();
		loading = true;
		unresolved = text.trim() !== '';
		selected = null;
		onchange?.(null);
		clearTimeout(timer);
		timer = setTimeout(() => void run(text.trim()), 200);
	}

	function pick(o: PickOption) {
		text = clearOnPick ? '' : o.label;
		unresolved = false;
		selected = clearOnPick ? null : o;
		hide();
		onchange?.(o);
	}

	function clear() {
		text = '';
		unresolved = false;
		selected = null;
		hide();
		onchange?.(null);
		input?.focus();
	}

	function move(to: number) {
		if (!items.length) return;
		active = (to + items.length) % items.length;
		requestAnimationFrame(() => document.getElementById(optionId(active))?.scrollIntoView({ block: 'nearest' }));
	}

	function onKey(e: KeyboardEvent) {
		if (e.isComposing) return;
		if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
			e.preventDefault();
			if (!open) show();
			else if (!loading) move(e.key === 'ArrowDown' ? active + 1 : active < 0 ? -1 : active - 1);
		} else if (e.key === 'Enter' && open) {
			e.preventDefault();
			if (items[active]) pick(items[active]);
		} else if (e.key === 'Escape' && open) {
			// Closes the list only, not the dialog around it.
			e.preventDefault();
			e.stopPropagation();
			hide();
		}
	}

	// The list is in the top layer, so a scrolling dialog or table cannot cut it off.
	function position() {
		if (!input) return;
		const r = input.getBoundingClientRect();
		const below = window.innerHeight - r.bottom - 12;
		const above = r.top - 12;
		const up = below < 220 && above > below;
		place =
			`left:${r.left}px;width:${r.width}px;max-height:${Math.min(320, up ? above : below)}px;` +
			(up ? `top:auto;bottom:${window.innerHeight - r.top + 4}px` : `top:${r.bottom + 4}px;bottom:auto`);
	}
	$effect(() => {
		if (!open || !popup) return;
		position();
		popup.showPopover();
		window.addEventListener('scroll', position, true);
		window.addEventListener('resize', position);
		return () => {
			window.removeEventListener('scroll', position, true);
			window.removeEventListener('resize', position);
		};
	});

	// What is typed or found can change the form around the field and move it.
	$effect(() => {
		void text;
		void result;
		if (open) untrack(position);
	});

	/** The label cut around the part that was typed. */
	function parts(label: string): [string, string, string] {
		const i = shownFor ? label.toLowerCase().indexOf(shownFor.toLowerCase()) : -1;
		return i < 0 ? [label, '', ''] : [label.slice(0, i), label.slice(i, i + shownFor.length), label.slice(i + shownFor.length)];
	}

	const status = $derived(
		!open ? '' : failed ? failed : loading || !result ? '' : items.length ? `${items.length} ${items.length === 1 ? 'match' : 'matches'} listed` : 'No matches'
	);
</script>

<div class="relative">
	<Icon name="search" size={14} class="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-subtle" />
	<input
		bind:this={input}
		{id}
		type="text"
		role="combobox"
		class="input pr-8 pl-8"
		{placeholder}
		autocomplete="off"
		autocapitalize="none"
		spellcheck="false"
		aria-autocomplete="list"
		aria-expanded={open && items.length > 0}
		aria-controls="{id}-list"
		aria-activedescendant={open && active >= 0 ? optionId(active) : undefined}
		aria-invalid={invalid ? 'true' : undefined}
		aria-describedby={describedby}
		bind:value={text}
		oninput={onInput}
		onclick={show}
		onfocus={() => selected && input?.select()}
		onblur={hide}
		onkeydown={onKey}
	/>
	{#if text}
		<button type="button" class="absolute inset-y-0 right-0 flex w-8 items-center justify-center text-subtle hover:text-fg" onclick={clear}>
			<Icon name="close" size={13} /><span class="sr-only">Clear</span>
		</button>
	{/if}
	<p class="sr-only" role="status">{status}</p>

	{#if open}
		<!-- svelte-ignore a11y_no_static_element_interactions (keeps the focus in the input while the list is used with a pointer) -->
		<div
			bind:this={popup}
			popover="manual"
			class="fixed m-0 overflow-y-auto rounded-md border border-line-strong bg-surface p-1 text-fg shadow-[var(--ww-shadow)]"
			style={place}
			onmousedown={(e) => e.preventDefault()}
		>
			{#if failed}
				<p class="px-2.5 py-2 text-sm text-bad">{failed}</p>
			{:else if !result}
				<p class="px-2.5 py-2 text-sm text-muted">Searching…</p>
			{:else if !items.length}
				<p class="px-2.5 py-2 text-sm text-muted">{loading ? 'Searching…' : 'No matches. Check the spelling or type less of the name.'}</p>
			{:else}
				<ul id="{id}-list" role="listbox" aria-label="Matches" class={loading ? 'opacity-60' : ''}>
					{#each items as o, i (o.id)}
						{@const [before, hit, after] = parts(o.label)}
						<!-- svelte-ignore a11y_click_events_have_key_events (the input handles the keys) -->
						<li
							id={optionId(i)}
							role="option"
							aria-selected={i === active}
							class="cursor-pointer rounded px-2.5 py-1.5 text-sm {i === active ? 'bg-accent-soft' : 'hover:bg-hover'}"
							onclick={() => pick(o)}
						>
							<span class="block break-words">{before}{#if hit}<strong class="font-semibold text-accent">{hit}</strong>{/if}{after}</span>
							{#if o.detail}<span class="block truncate text-xs text-muted">{o.detail}</span>{/if}
						</li>
					{/each}
				</ul>
				{#if result.note || result.more}
					<p class="mt-1 border-t border-line px-2.5 pt-1.5 pb-1 text-xs text-muted">
						{result.note ?? `The ${items.length} closest matches. Keep typing to narrow them down.`}
					</p>
				{/if}
			{/if}
		</div>
	{/if}
</div>
