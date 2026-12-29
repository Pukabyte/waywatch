<script lang="ts">
	import { tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import { ruleToggleInput, type Rule } from '../../notifications.ts';
	import { notifyData, type ManageState } from '../../notify-data.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';
	import RuleEditor from './RuleEditor.svelte';
	import Switch from './Switch.svelte';

	let { manage }: { manage: ManageState } = $props();

	const rules = $derived(notifyData.rules.data ?? []);
	const noChannels = $derived((notifyData.channels.data ?? []).length === 0);

	function serversText(r: Rule): string {
		if (r.server_ids === null) return 'All servers';
		return r.server_ids.map((id) => directory.name(id)).join(', ');
	}

	// ------------------------------------------------ edit / create
	let editOpen = $state(false);
	let editing = $state<Rule | null>(null);
	function openEditor(r: Rule | null) {
		notifyData.loadCatalogs();
		editing = r;
		editOpen = true;
	}

	// ------------------------------------------------ enable toggle
	let toggling = $state<Record<number, boolean>>({});
	async function toggle(r: Rule, enabled: boolean) {
		toggling[r.id] = true;
		try {
			await api.patch(`/api/v1/notifications/rules/${r.id}`, ruleToggleInput(r, enabled));
			toast(`Rule “${r.name}” ${enabled ? 'enabled' : 'disabled'}.`);
			await notifyData.loadRules();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			toggling[r.id] = false;
		}
	}

	// ------------------------------------------------ delete
	let deleting = $state<Rule | null>(null);
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	async function remove() {
		if (!deleting) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/notifications/rules/${deleting.id}`);
			toast(`Rule “${deleting.name}” deleted.`);
			deleteOpen = false;
			await notifyData.loadRules();
			// The deleted row's button is gone; keep keyboard focus in the section.
			await tick();
			if (document.activeElement === document.body) document.querySelector<HTMLElement>('[data-new-rule]')?.focus();
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
	const sort = new TableSort<Rule>({ name: (r) => r.name, trigger: (r) => notifyData.triggerName(r.trigger), enabled: (r) => r.enabled });
</script>

<Section title="Rules" description="Each rule sends one kind of event to one or more channels.">
	{#snippet actions()}
		{#if manage.allowed}
			<button type="button" class="btn btn-primary btn-sm" onclick={() => openEditor(null)} data-new-rule>
				<Icon name="plus" size={14} /> New rule
			</button>
		{/if}
	{/snippet}

	{#if notifyData.rules.error && !notifyData.rules.data}
		<ErrorState error={notifyData.rules.error} what="notification rules" onretry={() => notifyData.loadRules()} />
	{:else if !notifyData.rules.data}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else if rules.length === 0}
		<Empty icon="bell" title="No rules yet">
			{#if !manage.allowed}
				No notification rules are visible to your account.
			{:else if noChannels}
				Create a channel first, then add a rule to choose which events are sent to it.
			{:else}
				Add a rule to choose which events notify which channels.
			{/if}
		</Empty>
	{:else}
		<div class="relative -mx-pad overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Name</SortHeader>
						<SortHeader key="trigger" class="hidden sm:table-cell" sort={sort.current} onsort={sort.toggle}>Trigger</SortHeader>
						<SortHeader key="enabled" sort={sort.current} onsort={sort.toggle} first="desc">Enabled</SortHeader>
						<th scope="col" class="hidden sm:table-cell">Channels</th>
						<th scope="col" class="hidden sm:table-cell">Servers</th>
						<th scope="col" class="hidden sm:table-cell">Options</th>
						{#if manage.allowed}
							<th scope="col"><span class="sr-only">Actions</span></th>
						{/if}
					</tr>
				</thead>
				<tbody>
					{#each sort.apply(rules) as r (r.id)}
						<tr>
							<td class="min-w-36 font-medium">
								{r.name}
								<span class="block text-xs font-normal text-muted sm:hidden">
									{notifyData.triggerName(r.trigger)} · {r.channel_ids.map((id) => notifyData.channelName(id)).join(', ') || 'No channels'}
								</span>
							</td>
							<td class="hidden whitespace-nowrap text-muted sm:table-cell">{notifyData.triggerName(r.trigger)}</td>
							<td>
								{#if manage.allowed}
									<Switch
										checked={r.enabled}
										label="Rule {r.name} enabled"
										busy={!!toggling[r.id]}
										onchange={(v) => toggle(r, v)}
									/>
								{:else}
									<span class="text-xs {r.enabled ? 'text-fg' : 'text-subtle'}">{r.enabled ? 'On' : 'Off'}</span>
								{/if}
							</td>
							<td class="hidden sm:table-cell">
								<div class="flex max-w-xs flex-wrap gap-1">
									{#each r.channel_ids as id (id)}
										<span class="badge text-muted">{notifyData.channelName(id)}</span>
									{:else}
										<span class="text-xs text-warn">No channels</span>
									{/each}
								</div>
							</td>
							<td class="hidden max-w-[14rem] truncate text-xs text-muted sm:table-cell" title={serversText(r)}>{serversText(r)}</td>
							<td class="hidden sm:table-cell">
								<div class="flex flex-wrap gap-1">
									{#if r.bypass_quiet_hours}<span class="badge text-muted">Ignores quiet hours</span>{/if}
									{#if r.escalation}
										<span class="badge text-muted">Escalates after {r.escalation.after_minutes} min</span>
									{/if}
									{#if r.template?.title || r.template?.body || r.template?.discord}
										<span class="badge text-muted">Custom message</span>
									{/if}
								</div>
							</td>
							{#if manage.allowed}
								<td class="text-right whitespace-nowrap">
									<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(r)}>
										<Icon name="edit" size={14} /> <span class="max-sm:sr-only">Edit</span><span class="sr-only"> {r.name}</span>
									</button>
									<button
										type="button"
										class="btn btn-ghost btn-sm"
										onclick={() => {
											deleting = r;
											deleteError = null;
											deleteOpen = true;
										}}
									>
										<Icon name="trash" size={14} /> <span class="max-sm:sr-only">Delete</span><span class="sr-only"> {r.name}</span>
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
	<RuleEditor bind:open={editOpen} rule={editing} />

	<Dialog bind:open={deleteOpen} title="Delete rule?" size="sm">
		<p class="text-sm text-muted">
			“{deleting?.name}” stops notifying immediately. Its delivery log entries are kept.
		</p>
		{#if deleteError}<Notice kind="bad" class="mt-3" title={deleteError.message} hint={deleteError.hint} />{/if}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
			<button type="button" class="btn btn-danger" onclick={remove} disabled={deleteBusy} data-autofocus>
				{deleteBusy ? 'Deleting…' : 'Delete rule'}
			</button>
		{/snippet}
	</Dialog>
{/if}
