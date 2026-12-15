<script lang="ts">
	// First-run setup: monitoring and privacy choices. Everything here can be
	// changed later in Settings → Privacy & data retention.
	import { api, errorText } from '../../api.ts';
	import {
		IP_MASKING_OPTIONS,
		IP_STORAGE_OPTIONS,
		periodLabel,
		type IpMasking,
		type IpStorage
	} from '../../privacy.ts';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		ondone: () => void;
	}
	let { ondone }: Props = $props();

	const IP_PERIODS = [0, 30, 90, 180, 365];

	let storage = $state<IpStorage>('full');
	let masking = $state<IpMasking>('hidden');
	let ipDays = $state(0);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = null;
		try {
			await api.patch('/api/v1/privacy/settings', { ip_storage: storage, ip_masking: masking });
			if (ipDays > 0) {
				// No confirmation: if history already exists, the server refuses
				// and the period has to be reviewed in Settings.
				await api.patch('/api/v1/retention', { policies: { ip_addresses: ipDays } });
			}
			ondone();
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	const option =
		'flex cursor-pointer items-start gap-2 rounded-md border px-3 py-2 text-sm transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent';
	const on = 'border-accent bg-accent-soft text-fg';
	const off = 'border-line-strong text-muted hover:bg-hover';
</script>

<section class="card p-5 sm:p-6" aria-labelledby="priv-h">
	<h1 id="priv-h" class="text-lg font-semibold">Monitoring and privacy</h1>
	<p class="mt-1 text-sm text-muted">
		Media servers report the IP address of each viewer. Choose what Waywatch keeps. Waywatch does no geolocation and
		sends no telemetry.
	</p>

	<form class="mt-5 space-y-5" onsubmit={save}>
		<fieldset>
			<legend class="label">Store client IP addresses</legend>
			<div class="grid gap-2 sm:grid-cols-3">
				{#each IP_STORAGE_OPTIONS as o (o.value)}
					<label class="{option} {storage === o.value ? on : off}">
						<input type="radio" name="setup-ip-storage" class="sr-only" value={o.value} bind:group={storage} />
						<span>
							<span class="block font-medium text-fg">{o.label}</span>
							<span class="block text-xs text-subtle">{o.help}</span>
						</span>
					</label>
				{/each}
			</div>
		</fieldset>

		<fieldset>
			<legend class="label">Accounts without the “View IP addresses” permission see</legend>
			<div class="grid gap-2 sm:grid-cols-2">
				{#each IP_MASKING_OPTIONS as o (o.value)}
					<label class="{option} {masking === o.value ? on : off}">
						<input type="radio" name="setup-ip-masking" class="sr-only" value={o.value} bind:group={masking} />
						<span>
							<span class="block font-medium text-fg">{o.label}</span>
							<span class="block text-xs text-subtle">{o.help}</span>
						</span>
					</label>
				{/each}
			</div>
		</fieldset>

		<div>
			<label class="label" for="setup-ip-days">Keep IP addresses for</label>
			<select id="setup-ip-days" class="select sm:max-w-xs" bind:value={ipDays} disabled={storage === 'none'}>
				{#each IP_PERIODS as d (d)}<option value={d}>{periodLabel(d)}</option>{/each}
			</select>
			<p class="help">Older addresses are cleared once a day; the plays themselves are kept.</p>
		</div>

		<p class="text-xs text-subtle">
			Playback history is kept forever by default. Retention for every kind of data is in Settings → Privacy &amp; data
			retention.
		</p>

		{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}

		<div class="flex flex-wrap justify-between gap-2 border-t border-line pt-4">
			<button type="button" class="btn btn-ghost btn-sm" onclick={ondone}>Skip, keep the defaults</button>
			<button type="submit" class="btn btn-primary" disabled={busy}>
				{busy ? 'Saving…' : 'Save and continue'}
				<Icon name="arrow-right" size={14} />
			</button>
		</div>
	</form>
</section>
