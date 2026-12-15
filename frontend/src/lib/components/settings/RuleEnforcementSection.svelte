<script lang="ts">
	// Global switches that let automated rules message viewers or stop streams.
	// Both are off by default; turning one on needs an explicit confirmation.
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, errorText } from '../../api.ts';
	import { formatDateTime } from '../../format.ts';
	import type { EnforcementSettings } from '../../rules.ts';
	import { can, session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import Switch from '../notifications/Switch.svelte';
	import Section from './Section.svelte';

	type Key = 'allow_messages' | 'allow_stops';
	const SWITCHES: { key: Key; title: string; detail: string; confirm: string }[] = [
		{
			key: 'allow_messages',
			title: 'Allow rules to message viewers',
			detail: 'Rules opted in to enforcement may show a message on the viewer’s screen, on servers whose provider supports it.',
			confirm: 'Allow messages'
		},
		{
			key: 'allow_stops',
			title: 'Allow rules to stop streams',
			detail: 'Rules opted in to enforcement may stop playback for the matching sessions, on servers whose provider supports it. Viewers lose their stream immediately.',
			confirm: 'Allow stopping streams'
		}
	];

	let settings = $state<EnforcementSettings | null>(null);
	let loadError = $state<unknown>(null);
	let busy = $state<Key | null>(null);
	const scoped = $derived(session.principal?.server_scope != null);

	async function load() {
		loadError = null;
		try {
			settings = await api.get<EnforcementSettings>('/api/v1/rules/settings');
		} catch (err) {
			loadError = err;
		}
	}
	onMount(() => void load());

	async function save(key: Key, value: boolean, confirm: boolean) {
		busy = key;
		try {
			settings = await api.patch<EnforcementSettings>('/api/v1/rules/settings', { [key]: value, confirm });
			toast(value ? 'Automated enforcement allowed.' : 'Automated enforcement turned off.');
			return true;
		} catch (err) {
			toast(errorText(err).message, 'bad');
			return false;
		} finally {
			busy = null;
		}
	}

	// ------------------------------------------------ confirmation
	let confirmOpen = $state(false);
	let pending = $state<(typeof SWITCHES)[number] | null>(null);
	let acknowledged = $state(false);

	function change(sw: (typeof SWITCHES)[number], next: boolean) {
		if (!next) {
			void save(sw.key, false, false);
			return;
		}
		pending = sw;
		acknowledged = false;
		confirmOpen = true;
	}

	async function confirmOn() {
		if (!pending || !acknowledged) return;
		if (await save(pending.key, true, true)) confirmOpen = false;
	}
</script>

<Section
	title="Rule enforcement"
	description="Whether automated rules may act on viewers. Both switches are off by default, and while a switch is off no rule can take that action."
>
	{#if loadError}
		<ErrorState error={loadError} what="the enforcement settings" onretry={load} />
	{:else if !settings}
		<div class="space-y-2"><div class="skeleton h-10"></div><div class="skeleton h-10"></div></div>
	{:else}
		<ul class="divide-y divide-line">
			{#each SWITCHES as sw (sw.key)}
				<li class="flex flex-wrap items-start justify-between gap-3 py-3 first:pt-0">
					<div class="min-w-0 max-w-prose">
						<p class="text-sm font-medium text-fg">{sw.title}</p>
						<p class="mt-0.5 text-xs text-muted">{sw.detail}</p>
					</div>
					<Switch
						checked={settings[sw.key]}
						label={sw.title}
						busy={busy === sw.key}
						disabled={scoped}
						onchange={(v) => change(sw, v)}
					/>
				</li>
			{/each}
		</ul>

		{#if scoped}
			<Notice kind="info" class="mt-3">Accounts restricted to specific servers cannot change these switches.</Notice>
		{/if}

		<div class="mt-4 space-y-2 text-xs text-muted">
			<p>Even with a switch on, a rule only acts when all of these hold:</p>
			<ul class="list-disc space-y-0.5 pl-5">
				<li>the rule is enabled, not in dry-run mode, and opted in to enforcement;</li>
				<li>
					the account that last saved it still holds <span class="font-mono">streams.message</span> or
					<span class="font-mono">streams.terminate</span> and can access the server;
				</li>
				<li>the server’s provider supports the action;</li>
				<li>the condition is not an observation (address counts can never act on viewers).</li>
			</ul>
			<p>Every automated message or stop is written to the audit log.</p>
			{#if settings.updated_at}
				<p class="text-subtle">
					Last changed {formatDateTime(settings.updated_at)}{settings.updated_by ? ` by ${settings.updated_by}` : ''}.
				</p>
			{/if}
			{#if can('rules.view')}
				<p><a class="text-accent hover:underline" href={resolve('rules')}>Review automated rules</a></p>
			{/if}
		</div>
	{/if}
</Section>

<Dialog bind:open={confirmOpen} title={pending ? `${pending.title}?` : ''} size="md">
	{#if pending}
		<div class="space-y-3 text-sm text-muted">
			<Notice kind="warn" title="Automated actions against viewers">
				Rules that are live and opted in to enforcement will start acting without anyone reviewing each case.
				{pending.key === 'allow_stops' ? 'A stopped stream interrupts the viewer immediately.' : ''}
			</Notice>
			<p>
				Before allowing this, test each enforcing rule with “Test now” and “Replay” on the Rules page and check its dry-run
				activity. A changing IP address, VPN or approximate location is never treated as proof of account sharing.
			</p>
			<label class="flex items-start gap-2">
				<input type="checkbox" class="checkbox mt-0.5" bind:checked={acknowledged} />
				<span>I understand that enforcing rules will act on viewers automatically.</span>
			</label>
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (confirmOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={confirmOn} disabled={!acknowledged || busy !== null}>
			{busy ? 'Saving…' : (pending?.confirm ?? 'Allow')}
		</button>
	{/snippet}
</Dialog>
