<script lang="ts">
	import { tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { channelToggleInput, type Channel } from '../../notifications.ts';
	import { notifyData, type ManageState } from '../../notify-data.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import ServiceLogo from '../ServiceLogo.svelte';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';
	import ChannelEditor from './ChannelEditor.svelte';
	import ChannelTestDialog from './ChannelTestDialog.svelte';
	import Switch from './Switch.svelte';

	let { manage }: { manage: ManageState } = $props();

	const channels = $derived(notifyData.channels.data ?? []);
	const rules = $derived(notifyData.rules.data ?? []);

	function usedBy(id: number): string[] {
		return rules
			.filter((r) => r.channel_ids.includes(id) || (r.escalation?.channel_ids ?? []).includes(id))
			.map((r) => r.name);
	}

	function quietText(ch: Channel): string {
		const q = ch.quiet_hours;
		if (!q?.enabled) return 'Off';
		return `${q.start}–${q.end} ${q.timezone || 'UTC'}`;
	}

	// ------------------------------------------------ edit / create
	let editOpen = $state(false);
	let editing = $state<Channel | null>(null);
	function openEditor(ch: Channel | null) {
		editing = ch;
		editOpen = true;
	}

	// ------------------------------------------------ test
	let testOpen = $state(false);
	let testing = $state<Channel | null>(null);

	// ------------------------------------------------ enable toggle
	let toggling = $state<Record<number, boolean>>({});
	async function toggle(ch: Channel, enabled: boolean) {
		toggling[ch.id] = true;
		try {
			await api.patch(`/api/v1/notifications/channels/${ch.id}`, channelToggleInput(ch, enabled));
			toast(`Channel “${ch.name}” ${enabled ? 'enabled' : 'disabled'}.`);
			await notifyData.loadChannels();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			toggling[ch.id] = false;
		}
	}

	// ------------------------------------------------ delete
	let deleting = $state<Channel | null>(null);
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	async function remove() {
		if (!deleting) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/notifications/channels/${deleting.id}`);
			toast(`Channel “${deleting.name}” deleted.`);
			deleteOpen = false;
			await notifyData.loadChannels();
			// The deleted row's button is gone; keep keyboard focus in the section.
			await tick();
			if (document.activeElement === document.body) document.querySelector<HTMLElement>('[data-new-channel]')?.focus();
			void notifyData.loadRules();
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
	const sort = new TableSort<Channel>({ name: (c) => c.name, type: (c) => c.kind, enabled: (c) => c.enabled });
</script>

<Section title="Channels" description="Destinations such as Discord, email or in-app. Secret settings are stored encrypted and never shown again.">
	{#snippet actions()}
		{#if manage.allowed}
			<button type="button" class="btn btn-primary btn-sm" onclick={() => openEditor(null)} data-new-channel>
				<Icon name="plus" size={14} /> New channel
			</button>
		{/if}
	{/snippet}

	{#if notifyData.channels.error && !notifyData.channels.data}
		<ErrorState error={notifyData.channels.error} what="notification channels" onretry={() => notifyData.loadChannels()} />
	{:else if !notifyData.channels.data}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else if channels.length === 0}
		<Empty icon="send" title="No channels yet">
			{manage.allowed
				? 'Add a channel to choose where notifications go. “In-app” shows them under the bell in the header.'
				: 'No channels have been set up.'}
		</Empty>
	{:else}
		<div class="-mx-pad overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Name</SortHeader>
						<SortHeader key="type" sort={sort.current} onsort={sort.toggle}>Type</SortHeader>
						<SortHeader key="enabled" sort={sort.current} onsort={sort.toggle} first="desc">Enabled</SortHeader>
						<th scope="col">Quiet hours</th>
						<th scope="col">Saved secrets</th>
						<th scope="col">Used by</th>
						{#if manage.allowed}
							<th scope="col"><span class="sr-only">Actions</span></th>
						{/if}
					</tr>
				</thead>
				<tbody>
					{#each sort.apply(channels) as ch (ch.id)}
						{@const used = usedBy(ch.id)}
						<tr>
							<td class="font-medium">{ch.name}</td>
							<td class="whitespace-nowrap text-muted">
								<span class="flex items-center gap-2"><ServiceLogo kind={ch.kind} />{notifyData.kindName(ch.kind)}</span>
							</td>
							<td>
								{#if manage.allowed}
									<Switch
										checked={ch.enabled}
										label="Channel {ch.name} enabled"
										busy={!!toggling[ch.id]}
										onchange={(v) => toggle(ch, v)}
									/>
								{:else}
									<span class="text-xs {ch.enabled ? 'text-fg' : 'text-subtle'}">{ch.enabled ? 'On' : 'Off'}</span>
								{/if}
							</td>
							<td class="text-xs whitespace-nowrap text-muted">{quietText(ch)}</td>
							<td>
								{#if ch.secret_fields.length}
									<div class="flex flex-wrap gap-1">
										{#each ch.secret_fields as s (s)}
											<span class="badge text-muted"><Icon name="lock" size={10} />{s}</span>
										{/each}
									</div>
								{:else}
									<span class="text-subtle">—</span>
								{/if}
							</td>
							<td class="max-w-[14rem] truncate text-xs text-muted" title={used.join(', ')}>
								{used.length ? used.join(', ') : '—'}
							</td>
							{#if manage.allowed}
								<td class="text-right whitespace-nowrap">
									<button type="button" class="btn btn-ghost btn-sm" onclick={() => ((testing = ch), (testOpen = true))}>
										<Icon name="send" size={14} /> Send test<span class="sr-only"> to {ch.name}</span>
									</button>
									<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(ch)}>
										<Icon name="edit" size={14} /> Edit<span class="sr-only"> {ch.name}</span>
									</button>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={() => {
											deleting = ch;
											deleteError = null;
											deleteOpen = true;
										}}
									>
										<Icon name="trash" size={14} /> Delete<span class="sr-only"> {ch.name}</span>
									</button>
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</Section>

{#if manage.allowed}
	<ChannelEditor bind:open={editOpen} channel={editing} />
	<ChannelTestDialog bind:open={testOpen} channel={testing} />

	<Dialog bind:open={deleteOpen} title="Delete channel?" size="sm">
		{@const used = deleting ? usedBy(deleting.id) : []}
		<p class="text-sm text-muted">
			“{deleting?.name}” and its saved secrets are removed. Its delivery log entries are kept.
		</p>
		{#if used.length}
			<Notice kind="warn" class="mt-3" title="Used by {used.length} {used.length === 1 ? 'rule' : 'rules'}">
				{used.join(', ')} will no longer send to this channel.
			</Notice>
		{/if}
		{#if deleteError}<Notice kind="bad" class="mt-3" title={deleteError.message} hint={deleteError.hint} />{/if}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
			<button type="button" class="btn btn-danger" onclick={remove} disabled={deleteBusy} data-autofocus>
				{deleteBusy ? 'Deleting…' : 'Delete channel'}
			</button>
		{/snippet}
	</Dialog>
{/if}
