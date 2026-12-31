<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatBytes, formatDateTime, relativeTime } from '../../format.ts';
	import type { Backup, BackupList } from '../../types.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from './Section.svelte';

	const list = new Async<BackupList>();
	let creating = $state(false);
	let createError = $state<{ message: string; hint: string } | null>(null);

	function load() {
		void list.run((signal) => api.get<BackupList>('/api/v1/backups', { signal }), { keep: true });
	}
	onMount(load);

	const DEFAULT_NOTE =
		'Backups hold the database only. Keep data/secret.key separately: it is needed to decrypt the stored media server API keys.';

	async function backupNow() {
		creating = true;
		createError = null;
		try {
			const b = await api.post<Backup>('/api/v1/backups', {});
			toast(`Backup ${b.name} created and verified.`);
			load();
		} catch (err) {
			createError = errorText(err);
		} finally {
			creating = false;
		}
	}

	let target = $state<Backup | null>(null);
	let delOpen = $state(false);
	let delBusy = $state(false);
	let delError = $state<{ message: string; hint: string } | null>(null);

	async function remove() {
		if (!target) return;
		delBusy = true;
		delError = null;
		try {
			await api.del(`/api/v1/backups/${encodeURIComponent(target.name)}`);
			toast(`Backup ${target.name} deleted.`);
			delOpen = false;
			load();
		} catch (err) {
			delError = errorText(err);
		} finally {
			delBusy = false;
		}
	}
	const sort = new TableSort<Backup>({ name: (b) => b.name, created: (b) => b.created_at, size: (b) => b.size_bytes }, 'created_desc');
</script>

<Section title="Backups" description="Database snapshots, checked for integrity before they are listed.">
	{#snippet actions()}
		<button type="button" class="btn btn-primary btn-sm" onclick={backupNow} disabled={creating || Boolean(list.error)}>
			<Icon name="download" size={14} />
			{creating ? 'Backing up…' : 'Back up now'}
		</button>
	{/snippet}

	<div class="space-y-4">
		{#if list.error}
			<ErrorState error={list.error} what="backups" onretry={load} />
		{:else}
			<Notice kind="warn" title="Keep the secret key safe">
				{list.data?.note || DEFAULT_NOTE}
			</Notice>

			{#if list.data?.offsite?.error}
				<Notice kind="bad" title="The last backup was not copied to the S3 storage" hint={list.data.offsite.error} />
			{/if}
			{#if createError}<Notice kind="bad" title={createError.message} hint={createError.hint} />{/if}

			{#if list.loading && !list.data}
				<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
			{:else if (list.data?.items ?? []).length === 0}
				<Empty icon="download" title="No backups yet">The first automatic backup runs within a day, or back up now.</Empty>
			{:else}
				<div class="-mx-pad overflow-x-auto">
					<table class="table">
						<thead>
							<tr>
								<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>File</SortHeader>
								<SortHeader key="created" sort={sort.current} onsort={sort.toggle} first="desc">Created</SortHeader>
								<SortHeader key="size" sort={sort.current} onsort={sort.toggle} num>Size</SortHeader>
								<th scope="col"><span class="sr-only">Actions</span></th>
							</tr>
						</thead>
						<tbody>
							{#each sort.apply(list.data?.items ?? []) as b (b.name)}
								<tr>
									<td class="font-mono text-xs break-all">{b.name}</td>
									<td class="whitespace-nowrap">
										<span class="num">{formatDateTime(b.created_at)}</span>
										<span class="text-xs text-subtle">· {relativeTime(b.created_at)}</span>
									</td>
									<td class="num text-right whitespace-nowrap">{formatBytes(b.size_bytes)}</td>
									<td class="text-right whitespace-nowrap">
										<a class="btn btn-ghost btn-sm" href="/api/v1/backups/{encodeURIComponent(b.name)}" download>
											<Icon name="download" size={14} /> Download<span class="sr-only"> {b.name}</span>
										</a>
										<button
											type="button"
											class="btn btn-ghost btn-sm"
											onclick={() => {
												target = b;
												delError = null;
												delOpen = true;
											}}
										>
											<Icon name="trash" size={14} /> Delete<span class="sr-only"> {b.name}</span>
										</button>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		{/if}

		<div class="space-y-1 text-sm text-muted">
			<p>Automatic backups run daily; the newest 7 are kept.</p>
			{#if list.data}
				<p>
					{list.data.encrypted ? 'New backups are encrypted with your backup passphrase.' : 'New backups are not encrypted.'}
					{#if list.data.offsite}
						{@const o = list.data.offsite}
						Every backup is copied to <span class="font-mono text-xs break-all text-fg">{o.target}</span>{o.uploading
							? ', and one is being copied now.'
							: o.last_at
								? `, the last one ${relativeTime(o.last_at)}.`
								: '.'}
					{:else}
						They are only stored on this server.
					{/if}
				</p>
			{/if}
			<p>
				Restoring is done offline: stop Waywatch, then run
				<code class="rounded bg-sunken px-1.5 py-0.5 font-mono text-xs text-fg">waywatch restore &lt;file&gt; --data-dir &lt;dir&gt;</code>
				and start it again.
			</p>
		</div>
	</div>
</Section>

<Dialog bind:open={delOpen} title="Delete backup?" size="sm">
	<p class="text-sm text-muted">
		<span class="font-mono text-fg">{target?.name}</span> will be permanently deleted from the server.
	</p>
	{#if delError}<Notice kind="bad" class="mt-3" title={delError.message} hint={delError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (delOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={remove} disabled={delBusy} data-autofocus>
			{delBusy ? 'Deleting…' : 'Delete backup'}
		</button>
	{/snippet}
</Dialog>
