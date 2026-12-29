<script lang="ts">
	// The customizable Overview: a grid of widgets saved per account. In edit
	// mode widgets can be added, removed, resized, configured and reordered by
	// dragging their handle (mouse, pen or touch) or from the keyboard (arrow
	// keys on the handle, or the move buttons).
	import { onDestroy, tick, untrack, type Snippet } from 'svelte';
	import { flip } from 'svelte/animate';
	import { can, session } from '../../session.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { overviewGreeting } from '../../dashboard/greeting.ts';
	import { scope } from '../../directory.svelte.ts';
	import { live } from '../../live.svelte.ts';
	import { reduceMotion } from '../../prefs.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { errorText } from '../../api.ts';
	import { DashboardLayout } from '../../dashboard/store.svelte.ts';
	import { invalidate } from '../../dashboard/shared.svelte.ts';
	import {
		addWidget,
		CATALOG,
		cloneWidgets,
		MAX_WIDGETS,
		moveVisible,
		removeWidget,
		resizeWidget,
		sameWidgets,
		setWidgetSetting,
		SIZE_CLASS,
		phonePairs,
		SIZE_LABELS,
		type SettingValue,
		type Size,
		type WidgetItem,
		type WidgetType
	} from '../../dashboard/layout.ts';
	import { hasSettings, permitted, widgetTitle, WIDGETS } from '../../dashboard/widgets.ts';
	import { WIDGET_COMPONENTS } from './components.ts';
	import PageHeader from '../PageHeader.svelte';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import AddWidgetDialog from './AddWidgetDialog.svelte';
	import WidgetSettingsDialog from './WidgetSettingsDialog.svelte';

	let { children }: { children?: Snippet } = $props();

	const greeting = $derived(
		overviewGreeting(
			new Date(clock.now).getHours(),
			session.principal?.username ?? '',
			live.loaded && can('activity.view')
				? live.sessions.filter((s) => !scope.serverId || s.server_id === scope.serverId).length
				: null
		)
	);

	const store = new DashboardLayout();
	void store.load();

	let editing = $state(false);
	let draft = $state<WidgetItem[]>([]);
	let saving = $state(false);
	let saveError = $state<unknown>(null);

	const isVisible = (w: WidgetItem) => permitted(w.type, can);
	const items = $derived(editing ? draft : store.widgets);
	const visible = $derived(items.filter(isVisible));
	const hiddenCount = $derived(items.length - visible.length);
	const dirty = $derived(editing && !sameWidgets(draft, store.widgets));
	const full = $derived(draft.length >= MAX_WIDGETS);

	/** Titles made unique ("Top movies", "Top movies 2") so controls have distinct names. */
	const titles = $derived.by(() => {
		const seen = new Map<string, number>();
		const out: Record<string, string> = {};
		for (const w of visible) {
			const t = widgetTitle(w);
			const n = (seen.get(t) ?? 0) + 1;
			seen.set(t, n);
			out[w.key] = n === 1 ? t : `${t} ${n}`;
		}
		return out;
	});

	// ------------------------------------------------------------ live refresh

	// A finished play shows up in history widgets without polling.
	let lastFeed = untrack(() => live.feed[0]?.id ?? 0);
	$effect(() => {
		const feed = live.feed;
		const top = feed[0]?.id ?? 0;
		if (top <= lastFeed) return;
		const stopped = feed.some((e) => e.id > lastFeed && e.topic === 'play.stopped');
		lastFeed = top;
		if (stopped) invalidate('/api/v1/history');
	});

	// Server status changes can open or resolve incidents and change uptime.
	let lastRev = untrack(() => live.serversRev);
	let revTimer: ReturnType<typeof setTimeout> | null = null;
	$effect(() => {
		const rev = live.serversRev;
		if (rev === lastRev) return;
		lastRev = rev;
		if (revTimer) clearTimeout(revTimer);
		revTimer = setTimeout(() => {
			invalidate('/api/v1/incidents');
			invalidate('/api/v1/uptime');
		}, 2000);
	});

	// ------------------------------------------------------------ announcements & focus

	let announcement = $state('');
	async function announce(text: string) {
		announcement = '';
		await tick();
		announcement = text;
	}

	let grid: HTMLElement | undefined = $state();
	let customizeBtn: HTMLButtonElement | undefined = $state();
	let addBtn: HTMLButtonElement | undefined = $state();
	let editHeading: HTMLElement | undefined = $state();

	function control(key: string, which: string): HTMLElement | null {
		return grid?.querySelector<HTMLElement>(`[data-key="${key}"] [data-control="${which}"]`) ?? null;
	}

	/** Focuses a widget's control; a disabled one falls back to the drag handle. */
	async function focusControl(key: string, which = 'handle') {
		await tick();
		const el = control(key, which);
		if (el && !(el as HTMLButtonElement).disabled) el.focus();
		else control(key, 'handle')?.focus();
	}

	// ------------------------------------------------------------ edit mode

	async function startEdit() {
		draft = cloneWidgets(store.widgets);
		saveError = null;
		editing = true;
		await tick();
		editHeading?.focus();
	}

	async function stopEdit() {
		endDrag(false, true);
		editing = false;
		saveError = null;
		await tick();
		customizeBtn?.focus();
	}

	async function save() {
		saving = true;
		saveError = null;
		try {
			await store.save(draft);
			toast('Overview layout saved.');
			await stopEdit();
		} catch (err) {
			saveError = err;
		} finally {
			saving = false;
		}
	}

	function position(key: string, list = draft): number {
		return list.filter(isVisible).findIndex((w) => w.key === key);
	}

	function move(key: string, to: number, focus = 'handle') {
		const next = moveVisible(draft, isVisible, key, to);
		if (next === draft) return;
		draft = next;
		const pos = position(key, next);
		void announce(`${titles[key]} moved to position ${pos + 1} of ${visible.length}.`);
		void focusControl(key, focus);
	}

	function onHandleKey(e: KeyboardEvent, key: string) {
		const pos = position(key);
		const to = {
			ArrowUp: pos - 1,
			ArrowLeft: pos - 1,
			ArrowDown: pos + 1,
			ArrowRight: pos + 1,
			Home: 0,
			End: visible.length - 1
		}[e.key];
		if (to === undefined) return;
		e.preventDefault();
		move(key, to);
	}

	async function remove(key: string) {
		const pos = position(key);
		const title = titles[key];
		draft = removeWidget(draft, key);
		void announce(`${title} removed.`);
		await tick();
		const rest = draft.filter(isVisible);
		const next = rest[pos] ?? rest[pos - 1];
		if (next) void focusControl(next.key);
		else addBtn?.focus();
	}

	function resize(key: string, size: Size) {
		draft = resizeWidget(draft, key, size);
		void announce(`${titles[key]} is now ${SIZE_LABELS[size].toLowerCase()}.`);
	}

	// Adding
	let addOpen = $state(false);
	let added: string | null = null;
	function add(type: WidgetType) {
		const r = addWidget(draft, type, WIDGETS[type].size);
		if (!r.key) return;
		draft = r.list;
		added = r.key;
		addOpen = false;
	}
	function afterAddClosed() {
		const key = added;
		added = null;
		if (!key) return;
		// The dialog returns focus to its opener first; move it to the new widget.
		setTimeout(async () => {
			await tick();
			const el = control(key, 'handle');
			el?.scrollIntoView({ block: 'nearest', behavior: reduceMotion() ? 'auto' : 'smooth' });
			el?.focus({ preventScroll: true });
			void announce(`${titles[key]} added at the end of the overview.`);
		}, 0);
	}

	// Settings
	let settingsOpen = $state(false);
	let settingsKey = $state<string | null>(null);
	const settingsItem = $derived(draft.find((w) => w.key === settingsKey) ?? null);
	function openSettings(key: string) {
		settingsKey = key;
		settingsOpen = true;
	}
	function changeSetting(name: string, value: SettingValue | undefined) {
		if (settingsKey) draft = setWidgetSetting(draft, settingsKey, name, value);
	}

	// Confirmations (reset, default layout)
	interface Confirm {
		title: string;
		body: string;
		action: string;
		danger?: boolean;
		run: () => Promise<void>;
	}
	let confirmOpen = $state(false);
	let confirm = $state<Confirm | null>(null);
	let confirmBusy = $state(false);
	let confirmError = $state<unknown>(null);
	/** Runs once the confirmation dialog has closed and returned focus. */
	let afterConfirm: (() => void) | null = null;
	function confirmClosed() {
		const f = afterConfirm;
		afterConfirm = null;
		if (f) setTimeout(f, 0);
	}
	function ask(c: Confirm) {
		confirm = c;
		confirmError = null;
		confirmOpen = true;
	}
	async function runConfirm() {
		if (!confirm) return;
		confirmBusy = true;
		confirmError = null;
		try {
			await confirm.run();
			confirmOpen = false;
		} catch (err) {
			confirmError = err;
		} finally {
			confirmBusy = false;
		}
	}

	function askReset() {
		ask({
			title: 'Reset the overview?',
			body: store.hasDefault
				? 'Your layout is replaced by the default layout your administrator set.'
				: 'Your layout is replaced by the built-in layout.',
			action: 'Reset',
			danger: true,
			run: async () => {
				await store.reset();
				toast('Overview reset to the default layout.');
				endDrag(false, true);
				editing = false;
				saveError = null;
				// The editor (and the button that opened this dialog) is gone.
				afterConfirm = () => customizeBtn?.focus();
			}
		});
	}

	function askSaveDefault() {
		ask({
			title: 'Use this layout as the default?',
			body: 'Accounts that have not customized their overview, including new accounts, will see this layout. Widgets an account has no permission for stay hidden for it.',
			action: 'Set as default',
			run: async () => {
				await store.saveDefault(draft);
				toast('Default overview layout saved.');
			}
		});
	}

	function askClearDefault() {
		ask({
			title: 'Remove the default layout?',
			body: 'Accounts that have not customized their overview will see the built-in layout again.',
			action: 'Remove default',
			danger: true,
			run: async () => {
				await store.clearDefault();
				toast('Default overview layout removed.');
			}
		});
	}

	// While editing, the widget toolbars need the full width.
	const pairs = $derived(editing ? new Set<string>() : phonePairs(visible));

	// ------------------------------------------------------------ dragging

	let drag = $state<{ key: string; active: boolean } | null>(null);
	let dragFrom = { x: 0, y: 0, pointerId: -1, origin: [] as WidgetItem[], lastSwap: '' };
	let pointer = { x: 0, y: 0 };
	let raf = 0;

	function onHandleDown(e: PointerEvent, key: string) {
		if (!editing || drag || (e.pointerType === 'mouse' && e.button !== 0)) return;
		dragFrom = { x: e.clientX, y: e.clientY, pointerId: e.pointerId, origin: draft, lastSwap: '' };
		pointer = { x: e.clientX, y: e.clientY };
		drag = { key, active: false };
		// Listen on the window: the handle's element moves in the document as
		// widgets reorder, which would drop a pointer capture.
		window.addEventListener('pointermove', onDragMove, { passive: false });
		window.addEventListener('pointerup', onDragUp);
		window.addEventListener('pointercancel', onDragCancel);
		window.addEventListener('keydown', onDragKey, true);
	}

	function onDragMove(e: PointerEvent) {
		if (!drag || e.pointerId !== dragFrom.pointerId) return;
		pointer = { x: e.clientX, y: e.clientY };
		if (!drag.active) {
			if (Math.hypot(e.clientX - dragFrom.x, e.clientY - dragFrom.y) < 6) return;
			drag.active = true;
			raf = requestAnimationFrame(autoScroll);
		}
		e.preventDefault();
		hitTest();
	}

	/** Moves the dragged widget into the slot of the widget under the pointer. */
	function hitTest() {
		if (!drag?.active || !grid) return;
		let over: string | null = null;
		for (const cell of grid.querySelectorAll<HTMLElement>('[data-key]')) {
			const r = cell.getBoundingClientRect();
			if (pointer.x >= r.left && pointer.x <= r.right && pointer.y >= r.top && pointer.y <= r.bottom) {
				over = cell.dataset.key ?? null;
				break;
			}
		}
		if (!over || over === drag.key) {
			dragFrom.lastSwap = '';
			return;
		}
		// Wait for the pointer to leave the widget it just swapped with, so the
		// two do not trade places back and forth while they animate.
		if (over === dragFrom.lastSwap) return;
		dragFrom.lastSwap = over;
		draft = moveVisible(draft, isVisible, drag.key, position(over));
	}

	/** Scrolls while the pointer is held near the top or bottom of the window. */
	function autoScroll() {
		if (!drag?.active) return;
		const top = 56 + 64; // below the sticky page header
		const bottom = window.innerHeight - 64;
		let dy = 0;
		if (pointer.y < top) dy = -Math.ceil((top - pointer.y) / 6);
		else if (pointer.y > bottom) dy = Math.ceil((pointer.y - bottom) / 6);
		if (dy) {
			window.scrollBy(0, dy);
			hitTest();
		}
		raf = requestAnimationFrame(autoScroll);
	}

	function onDragUp(e: PointerEvent) {
		if (e.pointerId === dragFrom.pointerId) endDrag(true);
	}
	function onDragCancel(e: PointerEvent) {
		if (e.pointerId === dragFrom.pointerId) endDrag(false);
	}
	function onDragKey(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !drag) return;
		e.preventDefault();
		e.stopPropagation();
		endDrag(false);
	}

	function endDrag(commit: boolean, quiet = false) {
		window.removeEventListener('pointermove', onDragMove);
		window.removeEventListener('pointerup', onDragUp);
		window.removeEventListener('pointercancel', onDragCancel);
		window.removeEventListener('keydown', onDragKey, true);
		cancelAnimationFrame(raf);
		const d = drag;
		drag = null;
		if (!d?.active || quiet) return;
		if (!commit) {
			draft = dragFrom.origin;
			void announce('Move cancelled.');
		} else {
			void announce(`${titles[d.key]} moved to position ${position(d.key) + 1} of ${visible.length}.`);
		}
		void focusControl(d.key);
	}

	onDestroy(() => {
		endDrag(false, true);
		if (revTimer) clearTimeout(revTimer);
	});

	const flipMs = $derived(reduceMotion() ? 0 : 160);
	const placed = $derived(new Set(draft.map((w) => w.type)));
</script>

<PageHeader title="Overview" description={greeting}>
	{#snippet actions()}
		{#if !editing}
			<button type="button" class="btn" bind:this={customizeBtn} onclick={startEdit} disabled={!store.loaded}>
				<Icon name="layout" size={14} /> Customize
			</button>
		{/if}
	{/snippet}
</PageHeader>

<p class="sr-only" aria-live="polite">{announcement}</p>

{#if store.loadError && !editing}
	<Notice kind="warn" class="mb-gutter" title="Your saved layout could not be loaded">
		{errorText(store.loadError).message} The default layout is shown.
		<button type="button" class="link" onclick={() => store.load()}>Try again</button>
	</Notice>
{/if}

{@render children?.()}

{#if editing}
	<section
		class="card sticky top-16 z-20 mb-gutter flex flex-wrap items-center gap-x-3 gap-y-2 border-line-strong bg-surface px-pad py-3 shadow-[var(--ww-shadow)]"
		aria-labelledby="dash-edit-t"
	>
		<div class="min-w-0 flex-1 basis-64">
			<h2 id="dash-edit-t" class="text-sm font-semibold text-fg outline-none" tabindex="-1" bind:this={editHeading}>
				Customizing the overview
			</h2>
			<p id="dash-edit-help" class="text-xs text-muted">
				Drag a widget by its handle, or focus the handle and use the arrow keys. Changes are kept when you save.
				{#if hiddenCount}{hiddenCount === 1 ? 'One widget' : `${hiddenCount} widgets`} you have no permission to view
					{hiddenCount === 1 ? 'stays' : 'stay'} in your layout, hidden.{/if}
			</p>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			<button type="button" class="btn btn-sm" bind:this={addBtn} onclick={() => (addOpen = true)} disabled={full}>
				<Icon name="plus" size={14} /> Add widget
			</button>
			<button type="button" class="btn btn-sm" onclick={askReset}>
				<Icon name="refresh" size={14} /> Reset to default
			</button>
			{#if can('settings.manage')}
				<button type="button" class="btn btn-sm" onclick={askSaveDefault}>Set as default for everyone</button>
				{#if store.hasDefault}
					<button type="button" class="btn btn-sm btn-ghost" onclick={askClearDefault}>Remove default</button>
				{/if}
			{/if}
			<span class="mx-1 hidden h-5 w-px bg-line sm:block" aria-hidden="true"></span>
			<button type="button" class="btn btn-sm" onclick={stopEdit} disabled={saving}>Cancel</button>
			<button type="button" class="btn btn-sm btn-primary" onclick={save} disabled={saving || !dirty}>
				<Icon name="check" size={14} /> {saving ? 'Saving…' : 'Save'}
			</button>
		</div>
		{#if saveError}
			<p class="basis-full text-sm text-bad" role="alert">
				Could not save the layout: {errorText(saveError).message}
			</p>
		{/if}
	</section>
{/if}

{#if !store.loaded}
	<div class="grid grid-cols-1 gap-gutter sm:grid-cols-2 xl:grid-cols-4" aria-hidden="true">
		{#each [0, 1, 2, 3] as i (i)}<div class="card card-pad"><div class="skeleton h-14"></div></div>{/each}
	</div>
{:else if visible.length === 0}
	<div class="card">
		{#if editing}
			<Empty icon="layout" title="No widgets">
				Add widgets to build your overview.
				{#snippet action()}<button type="button" class="btn btn-primary" onclick={() => (addOpen = true)}>Add widget</button>{/snippet}
			</Empty>
		{:else}
			<Empty icon="layout" title="Nothing on your overview">
				{items.length ? 'Your layout only has widgets you have no permission to view.' : 'Your overview has no widgets.'}
				Select Customize to add some.
			</Empty>
		{/if}
	</div>
{/if}

<div
	bind:this={grid}
	class="grid grid-cols-2 gap-gutter xl:grid-cols-4 {drag?.active ? 'cursor-grabbing select-none' : ''}"
	role={editing && visible.length ? 'list' : undefined}
	aria-label={editing && visible.length ? 'Overview widgets' : undefined}
	hidden={!store.loaded}
>
	{#each store.loaded ? visible : [] as w, i (w.key)}
		{@const Widget = WIDGET_COMPONENTS[w.type]}
		{@const title = titles[w.key]}
		<div
			data-key={w.key}
			role={editing ? 'listitem' : undefined}
			class="flex min-w-0 flex-col {pairs.has(w.key) ? 'col-span-1' : SIZE_CLASS[w.size]} {editing
				? 'rounded-card outline-1 outline-offset-4 outline-line-strong outline-dashed'
				: ''} {drag?.active && drag.key === w.key ? 'z-10 opacity-80 outline-2 outline-accent outline-solid' : ''}"
			animate:flip={{ duration: flipMs }}
		>
			{#if editing}
				<div class="mb-2 flex flex-wrap items-center gap-1" role="group" aria-label="{title} widget">
					<button
						type="button"
						class="btn btn-sm btn-icon cursor-grab touch-none"
						data-control="handle"
						aria-label="Move {title}"
						aria-describedby="dash-edit-help"
						onpointerdown={(e) => onHandleDown(e, w.key)}
						onkeydown={(e) => onHandleKey(e, w.key)}
					>
						<Icon name="grip" size={16} strokeWidth={3} />
					</button>
					<!-- The widget's own heading sits right below; the controls are named for it. -->
					<span class="flex-1"></span>
					<button
						type="button"
						class="btn btn-ghost btn-sm btn-icon"
						data-control="up"
						aria-label="Move {title} earlier"
						title="Move earlier"
						disabled={i === 0}
						onclick={() => move(w.key, i - 1, 'up')}
					>
						<Icon name="arrow-up" size={14} />
					</button>
					<button
						type="button"
						class="btn btn-ghost btn-sm btn-icon"
						data-control="down"
						aria-label="Move {title} later"
						title="Move later"
						disabled={i === visible.length - 1}
						onclick={() => move(w.key, i + 1, 'down')}
					>
						<Icon name="arrow-down" size={14} />
					</button>
					{#if CATALOG.widgets[w.type].sizes.length > 1}
						<select
							class="select w-auto py-0.5 text-xs"
							aria-label="Size of {title}"
							value={w.size}
							onchange={(e) => resize(w.key, (e.currentTarget as HTMLSelectElement).value as Size)}
						>
							{#each CATALOG.widgets[w.type].sizes as sz (sz)}<option value={sz}>{SIZE_LABELS[sz]}</option>{/each}
						</select>
					{/if}
					{#if hasSettings(w.type)}
						<button
							type="button"
							class="btn btn-ghost btn-sm btn-icon"
							data-control="settings"
							aria-label="Settings for {title}"
							title="Settings"
							onclick={() => openSettings(w.key)}
						>
							<Icon name="settings" size={14} />
						</button>
					{/if}
					<button
						type="button"
						class="btn btn-ghost btn-sm btn-icon hover:text-bad"
						data-control="remove"
						aria-label="Remove {title}"
						title="Remove"
						onclick={() => remove(w.key)}
					>
						<Icon name="trash" size={14} />
					</button>
				</div>
			{/if}
			<div class="min-h-0 flex-1" inert={editing}>
				<Widget item={w} {title} />
			</div>
		</div>
	{/each}
</div>

<AddWidgetDialog bind:open={addOpen} {placed} {full} onadd={add} onclose={afterAddClosed} />

<WidgetSettingsDialog
	bind:open={settingsOpen}
	item={settingsItem}
	title={settingsKey ? (titles[settingsKey] ?? '') : ''}
	onchange={changeSetting}
/>

<Dialog bind:open={confirmOpen} title={confirm?.title ?? ''} size="sm" onclose={confirmClosed}>
	<p class="text-sm text-muted">{confirm?.body}</p>
	{#if confirmError}
		<p class="mt-3 text-sm text-bad" role="alert">{errorText(confirmError).message}</p>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn" data-autofocus onclick={() => (confirmOpen = false)} disabled={confirmBusy}>Cancel</button>
		<button
			type="button"
			class="btn {confirm?.danger ? 'btn-danger' : 'btn-primary'}"
			onclick={runConfirm}
			disabled={confirmBusy}
		>
			{confirm?.action}
		</button>
	{/snippet}
</Dialog>
