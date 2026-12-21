<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import {
		IP_MASKING_OPTIONS,
		IP_STORAGE_OPTIONS,
		type PrivacySettings,
		type PrivacySettingsResponse
	} from '../../privacy.ts';
	import ErrorState from '../ErrorState.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';

	const res = new Async<PrivacySettingsResponse>();
	let form = $state<PrivacySettings | null>(null);
	let saving = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	function load() {
		void res.run(async (signal) => {
			const r = await api.get<PrivacySettingsResponse>('/api/v1/privacy/settings', { signal });
			form = { ...r.settings };
			return r;
		});
	}
	onMount(load);

	const dirty = $derived(
		!!form && !!res.data && (form.ip_storage !== res.data.settings.ip_storage || form.ip_masking !== res.data.settings.ip_masking)
	);

	async function save() {
		if (!form) return;
		saving = true;
		error = null;
		try {
			const out = await api.patch<{ settings: PrivacySettings }>('/api/v1/privacy/settings', form);
			if (res.data) res.data = { ...res.data, settings: out.settings };
			toast('Privacy settings saved.');
		} catch (err) {
			error = errorText(err);
		} finally {
			saving = false;
		}
	}

	const option =
		'flex cursor-pointer items-start gap-2 rounded-md border px-3 py-2 text-sm transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent';
	const on = 'border-accent bg-accent-soft text-fg';
	const off = 'border-line-strong text-muted hover:bg-hover';
</script>

<Section title="IP addresses" description="What Waywatch keeps of client addresses and who sees them.">
	{#if res.error && !res.data}
		<ErrorState error={res.error} what="privacy settings" onretry={load} />
	{:else if !form}
		<div class="space-y-2" role="status" aria-label="Loading privacy settings">
			<div class="skeleton h-16"></div>
			<div class="skeleton h-16"></div>
		</div>
	{:else}
		<form
			class="space-y-5"
			onsubmit={(e) => {
				e.preventDefault();
				void save();
			}}
		>
			<fieldset>
				<legend class="label">When an address arrives from a media server</legend>
				<div class="grid gap-2 sm:grid-cols-3">
					{#each IP_STORAGE_OPTIONS as o (o.value)}
						<label class="{option} {form.ip_storage === o.value ? on : off}">
							<input type="radio" name="ww-ip-storage" class="sr-only" value={o.value} bind:group={form.ip_storage} />
							<span>
								<span class="block font-medium text-fg">{o.label}</span>
								<span class="block text-xs text-muted">{o.help}</span>
							</span>
						</label>
					{/each}
				</div>
				<p class="help">
					Applies to new and ongoing plays and to the live view. Addresses already stored are not changed; use the IP
					address retention period below for those.
				</p>
			</fieldset>

			<fieldset>
				<legend class="label">For accounts without the “View IP addresses” permission</legend>
				<div class="grid gap-2 sm:grid-cols-2">
					{#each IP_MASKING_OPTIONS as o (o.value)}
						<label class="{option} {form.ip_masking === o.value ? on : off}">
							<input type="radio" name="ww-ip-masking" class="sr-only" value={o.value} bind:group={form.ip_masking} />
							<span>
								<span class="block font-medium text-fg">{o.label}</span>
								<span class="block text-xs text-muted">{o.help}</span>
							</span>
						</label>
					{/each}
				</div>
				<p class="help">
					Applies everywhere an address appears: live activity, history, exports, user profiles, the audit log and the
					API.
				</p>
			</fieldset>

			{#if res.data?.geolocation}
				<Notice kind="info" title="Offline geolocation is on">
					Waywatch looks addresses up in the database file you chose, on this machine only. Nothing is sent to an outside
					service, and no telemetry is sent. Accounts without the “View IP addresses” permission see countries only, or
					nothing when addresses are hidden.
				</Notice>
			{:else}
				<Notice kind="info" title="No geolocation">
					Waywatch does not look up where an address is, neither locally nor with an outside service, and sends no
					telemetry.
				</Notice>
			{/if}

			{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}

			<div class="flex justify-end gap-2">
				<button
					type="button"
					class="btn btn-ghost"
					disabled={!dirty || saving}
					onclick={() => res.data && (form = { ...res.data.settings })}
				>
					Discard
				</button>
				<button type="submit" class="btn btn-primary" disabled={!dirty || saving}>
					{saving ? 'Saving…' : 'Save'}
				</button>
			</div>
		</form>
	{/if}
</Section>
