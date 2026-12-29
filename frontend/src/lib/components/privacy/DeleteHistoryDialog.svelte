<script lang="ts">
	// Selective history deletion: by server, user and date range, with a
	// preview of exactly what will go and an explicit confirmation.
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatDate, formatNumber, plural } from '../../format.ts';
	import { fromDateInput } from '../../stats.ts';
	import { changedPreview, type HistoryCounts } from '../../privacy.ts';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import SearchPicker, { type PickOption } from '../SearchPicker.svelte';
	import { searchUsers } from '../../pickers.ts';
	import { can } from '../../session.svelte.ts';

	interface Props {
		open: boolean;
		/** Initial filters, e.g. the History page's current ones. */
		serverId?: number | null;
		userId?: number | null;
		userName?: string;
		/** YYYY-MM-DD, local days; the end day is included. */
		from?: string;
		to?: string;
		ondeleted?: (done: HistoryCounts) => void;
	}
	let { open = $bindable(), serverId = null, userId = null, userName = '', from = '', to = '', ondeleted }: Props = $props();

	let fServer = $state('');
	let fUser = $state<PickOption | null>(null);
	// Typed but not chosen: counting would then cover every user.
	let userUnresolved = $state(false);
	let fFrom = $state('');
	let fTo = $state('');
	let preview = $state<HistoryCounts | null>(null);
	let counting = $state(false);
	let deleting = $state(false);
	let acknowledged = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	// Start from the caller's filters each time the dialog opens.
	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			fServer = serverId ? String(serverId) : '';
			fUser = userId ? { id: userId, label: userName || `User #${userId}` } : null;
			userUnresolved = false;
			fFrom = from;
			fTo = to;
			reset();
		}
		wasOpen = open;
	});

	function reset() {
		preview = null;
		acknowledged = false;
		error = null;
	}

	const fromMs = $derived(fromDateInput(fFrom));
	const toDay = $derived(fromDateInput(fTo));
	const rangeError = $derived(
		fromMs !== null && toDay !== null && fromMs > toDay ? 'The start date is after the end date.' : ''
	);
	const hasCriteria = $derived(Boolean(fServer) || fUser !== null || fromMs !== null || toDay !== null);

	function body() {
		return {
			server_id: fServer ? Number(fServer) : null,
			user_id: fUser?.id ?? null,
			from: fromMs,
			to: toDay !== null ? toDay + 86_400_000 : null
		};
	}

	async function count() {
		counting = true;
		reset();
		try {
			preview = await api.post<HistoryCounts>('/api/v1/privacy/history/preview', body());
		} catch (err) {
			error = errorText(err);
		} finally {
			counting = false;
		}
	}

	async function remove() {
		if (!preview) return;
		deleting = true;
		error = null;
		try {
			const done = await api.post<HistoryCounts>('/api/v1/privacy/history/delete', {
				...body(),
				confirm: true,
				expected_plays: preview.plays
			});
			toast(`Deleted ${plural(done.plays, 'play')}.`);
			open = false;
			ondeleted?.(done);
		} catch (err) {
			const fresh = changedPreview(err);
			if (fresh) {
				preview = fresh;
				acknowledged = false;
			}
			error = errorText(err);
		} finally {
			deleting = false;
		}
	}
</script>

<Dialog
	bind:open
	title="Delete history"
	description="Permanently delete finished plays, with their timelines and IP addresses."
	size="md"
>
	<form
		class="grid grid-cols-2 gap-3"
		onsubmit={(e) => {
			e.preventDefault();
			void count();
		}}
	>
		<div class="col-span-2">
			<label class="label" for="dh-server">Server</label>
			<select id="dh-server" class="select" bind:value={fServer} onchange={reset}>
				<option value="">Every server</option>
				{#each directory.options as o (o.id)}<option value={String(o.id)}>{o.name}</option>{/each}
			</select>
		</div>
		{#if open && (fUser || can('users.view'))}
			<div class="col-span-2">
				<label class="label" for="dh-user">User</label>
				<SearchPicker id="dh-user" bind:selected={fUser} bind:unresolved={userUnresolved} search={searchUsers(fServer)} placeholder="Every user" onchange={reset} describedby="dh-user-help" />
				<p id="dh-user-help" class="help">{userUnresolved ? 'Choose a user from the list, or clear the field for every user.' : 'Leave empty for every user.'}</p>
			</div>
		{/if}
		<div>
			<label class="label" for="dh-from">From (started on or after)</label>
			<input id="dh-from" class="input" type="date" bind:value={fFrom} oninput={reset} aria-invalid={rangeError ? 'true' : undefined} />
		</div>
		<div>
			<label class="label" for="dh-to">To (started on or before)</label>
			<input
				id="dh-to"
				class="input"
				type="date"
				bind:value={fTo}
				oninput={reset}
				aria-invalid={rangeError ? 'true' : undefined}
				aria-describedby={rangeError ? 'dh-range-err' : undefined}
			/>
		</div>
		{#if rangeError}<p id="dh-range-err" class="col-span-2 text-xs text-bad">{rangeError}</p>{/if}
		{#if !hasCriteria}
			<p class="col-span-2 text-xs text-subtle">Choose a server, a user or a date range.</p>
		{/if}
		<div class="col-span-2">
			<button type="submit" class="btn" disabled={!hasCriteria || userUnresolved || Boolean(rangeError) || counting}>
				{counting ? 'Counting…' : preview ? 'Count again' : 'Count matching plays'}
			</button>
		</div>
	</form>

	{#if preview}
		<div class="mt-4 rounded-md border border-line px-3 py-3 text-sm" aria-live="polite">
			{#if preview.plays === 0}
				<p class="text-muted">No finished plays match.</p>
			{:else}
				<p class="font-medium text-fg">
					{formatNumber(preview.plays)} {preview.plays === 1 ? 'play' : 'plays'}
					<span class="font-normal text-muted">
						from {plural(preview.users, 'user')}, {formatDate(preview.oldest)} to {formatDate(preview.newest)}</span
					>
				</p>
				<p class="mt-0.5 text-xs text-muted">
					{formatNumber(preview.events)} timeline events and {formatNumber(preview.with_ip)} IP addresses go with them.
					Statistics will no longer count these plays.
				</p>
			{/if}
			{#if preview.active > 0}
				<p class="mt-1 text-xs text-subtle">
					{plural(preview.active, 'play')} still in progress {preview.active === 1 ? 'is' : 'are'} kept; delete again once
					{preview.active === 1 ? 'it finishes' : 'they finish'}.
				</p>
			{/if}
		</div>
		{#if preview.plays > 0}
			<label class="mt-3 flex items-start gap-2 text-sm text-fg">
				<input type="checkbox" class="checkbox mt-0.5" bind:checked={acknowledged} />
				I understand these plays are deleted permanently. Backups taken earlier still contain them.
			</label>
		{/if}
	{/if}

	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}

	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button
			type="button"
			class="btn btn-danger"
			disabled={!preview || preview.plays === 0 || !acknowledged || deleting}
			onclick={remove}
		>
			<Icon name="trash" size={14} />
			{deleting ? 'Deleting…' : preview && preview.plays > 0 ? `Delete ${plural(preview.plays, 'play')}` : 'Delete'}
		</button>
	{/snippet}
</Dialog>
