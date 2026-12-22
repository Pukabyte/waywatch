<script lang="ts">
	import { tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import {
		actionLabel,
		conditionSummary,
		ruleMode,
		ruleToggleInput,
		type AutomatedRule,
		type Catalog,
		type RuleTemplate
	} from '../../rules.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Switch from '../notifications/Switch.svelte';
	import Section from '../settings/Section.svelte';
	import RuleEditor from './RuleEditor.svelte';

	interface Props {
		catalog: Catalog;
		rules: AutomatedRule[];
		manage: { allowed: boolean; reason: string };
		onchanged: () => Promise<void>;
	}
	let { catalog, rules, manage, onchanged }: Props = $props();

	function cond(id: string) {
		return catalog.conditions.find((c) => c.id === id) ?? null;
	}

	function serversText(r: AutomatedRule): string {
		if (r.filters.server_ids === null) return 'All servers';
		return r.filters.server_ids.map((id) => directory.name(id)).join(', ');
	}

	const toneClass: Record<string, string> = {
		muted: 'text-subtle',
		info: 'text-info',
		ok: 'text-ok',
		warn: 'text-warn'
	};

	// ------------------------------------------------ edit / create
	let editOpen = $state(false);
	let editing = $state<AutomatedRule | null>(null);
	let fromTemplate = $state<RuleTemplate | null>(null);
	function openEditor(r: AutomatedRule | null, template: RuleTemplate | null = null) {
		editing = r;
		fromTemplate = template;
		editOpen = true;
	}

	// ------------------------------------------------ templates
	let templatesOpen = $state(false);
	const templates = $derived(catalog.templates ?? []);
	const templateGroups = $derived(
		[
			{ id: 'sharing', label: 'Account sharing (for review)' },
			{ id: 'playback', label: 'Playback' },
			{ id: 'server', label: 'Servers' }
		]
			.map((g) => ({ ...g, items: templates.filter((t) => t.category === g.id) }))
			.filter((g) => g.items.length > 0)
	);
	function useTemplate(t: RuleTemplate) {
		templatesOpen = false;
		openEditor(null, t);
	}

	// ------------------------------------------------ enable toggle
	let toggling = $state<Record<number, boolean>>({});
	async function toggle(r: AutomatedRule, enabled: boolean) {
		toggling[r.id] = true;
		try {
			await api.patch(`/api/v1/rules/${r.id}`, ruleToggleInput(r, enabled));
			toast(`Rule “${r.name}” ${enabled ? 'enabled' : 'disabled'}.`);
			await onchanged();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			toggling[r.id] = false;
		}
	}

	// ------------------------------------------------ delete
	let deleting = $state<AutomatedRule | null>(null);
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	async function remove() {
		if (!deleting) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/rules/${deleting.id}`);
			toast(`Rule “${deleting.name}” deleted.`);
			deleteOpen = false;
			await onchanged();
			await tick();
			if (document.activeElement === document.body) document.querySelector<HTMLElement>('[data-new-arule]')?.focus();
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
	const sort = new TableSort<AutomatedRule>({
		name: (r) => r.name,
		condition: (r) => cond(r.condition)?.name ?? r.condition,
		mode: (r) => ruleMode(r, catalog.settings).label,
		enabled: (r) => r.enabled
	});
</script>

<Section
	title="Automated rules"
	description="Each rule watches for one condition and notifies, messages the viewer or stops the stream. New rules start in dry-run mode."
>
	{#snippet actions()}
		{#if manage.allowed}
			{#if templates.length > 0}
				<button type="button" class="btn btn-sm" onclick={() => (templatesOpen = true)} data-arule-templates>
					<Icon name="zap" size={14} /> From a template
				</button>
			{/if}
			<button type="button" class="btn btn-primary btn-sm" onclick={() => openEditor(null)} data-new-arule>
				<Icon name="plus" size={14} /> New rule
			</button>
		{/if}
	{/snippet}

	{#if rules.length === 0}
		<Empty icon="zap" title="No automated rules yet">
			{#if manage.allowed}
				Add a rule, test it against current sessions or replay recent history, and watch its dry-run activity before it
				does anything.
			{:else}
				No automated rules are visible to your account.
			{/if}
		</Empty>
	{:else}
		<div class="-mx-pad overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Name</SortHeader>
						<SortHeader key="condition" sort={sort.current} onsort={sort.toggle}>Condition</SortHeader>
						<SortHeader key="mode" sort={sort.current} onsort={sort.toggle}>Mode</SortHeader>
						<th scope="col">Actions</th>
						<th scope="col">Servers</th>
						<SortHeader key="enabled" sort={sort.current} onsort={sort.toggle} first="desc">Enabled</SortHeader>
						{#if manage.allowed}
							<th scope="col"><span class="sr-only">Edit or delete</span></th>
						{/if}
					</tr>
				</thead>
				<tbody>
					{#each sort.apply(rules) as r (r.id)}
						{@const mode = ruleMode(r, catalog.settings)}
						<tr class="align-top">
							<td>
								<p class="font-medium text-fg">{r.name}</p>
								{#if r.description}<p class="mt-0.5 max-w-xs text-xs text-muted">{r.description}</p>{/if}
							</td>
							<td class="max-w-[18rem] text-xs text-muted">{conditionSummary(r, cond(r.condition))}</td>
							<td class="whitespace-nowrap">
								<span class="badge {toneClass[mode.tone]}">{mode.label}</span>
								{#if r.enforce && r.enforce_account}
									<p class="mt-1 text-xs text-subtle">Acts as {r.enforce_account}</p>
								{:else if r.enforce && r.enforce_account_id === null}
									<p class="mt-1 text-xs text-warn">Its authorizing account was deleted</p>
								{/if}
							</td>
							<td>
								<div class="flex max-w-xs flex-wrap gap-1">
									{#each r.actions as a (a.kind)}
										<span class="badge {a.kind === 'notify' ? 'text-muted' : 'text-warn'}">{actionLabel(a.kind)}</span>
									{/each}
								</div>
							</td>
							<td class="max-w-[14rem] truncate text-xs text-muted" title={serversText(r)}>{serversText(r)}</td>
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
							{#if manage.allowed}
								<td class="text-right whitespace-nowrap">
									<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEditor(r)}>
										<Icon name="edit" size={14} /> Edit<span class="sr-only"> {r.name}</span>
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
										<Icon name="trash" size={14} /> Delete<span class="sr-only"> {r.name}</span>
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
	<RuleEditor bind:open={editOpen} rule={editing} template={fromTemplate} {catalog} onsaved={() => void onchanged()} />

	<Dialog bind:open={templatesOpen} title="Start from a template" size="lg">
		<p class="text-sm text-muted">
			Templates fill in a rule you can change before saving. Each one only sends a notification, starts in dry-run mode and
			needs you to choose the channels. Nothing is created until you save.
		</p>
		{#each templateGroups as g (g.id)}
			<h3 class="mt-4 text-sm font-medium text-fg">{g.label}</h3>
			<ul class="mt-2 space-y-2">
				{#each g.items as t (t.id)}
					<li class="flex items-start justify-between gap-3 rounded-md border border-line p-3">
						<div class="min-w-0">
							<p class="font-medium text-fg">{t.name}</p>
							<p class="mt-0.5 text-xs text-muted">{t.description}</p>
							{#if t.notes}<p class="mt-1 text-xs text-subtle">{t.notes}</p>{/if}
						</div>
						<button type="button" class="btn btn-sm shrink-0" onclick={() => useTemplate(t)}>Use template</button>
					</li>
				{/each}
			</ul>
		{/each}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (templatesOpen = false)}>Close</button>
		{/snippet}
	</Dialog>

	<Dialog bind:open={deleteOpen} title="Delete rule?" size="sm">
		<p class="text-sm text-muted">“{deleting?.name}” stops immediately. Its activity log entries are kept.</p>
		{#if deleteError}<Notice kind="bad" class="mt-3" title={deleteError.message} hint={deleteError.hint} />{/if}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
			<button type="button" class="btn btn-danger" onclick={remove} disabled={deleteBusy} data-autofocus>
				{deleteBusy ? 'Deleting…' : 'Delete rule'}
			</button>
		{/snippet}
	</Dialog>
{/if}
