<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { looksInternal, withComponent } from '../../ops.ts';
	import type { StatusPageConfig } from '../../ops-types.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from './Section.svelte';

	const loaded = new Async<StatusPageConfig>();
	let cfg = $state<StatusPageConfig | null>(null);
	let saving = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	async function load() {
		await loaded.run((signal) => api.get<StatusPageConfig>('/api/v1/status-page', { signal }));
		if (loaded.data) cfg = { ...loaded.data, components: [...(loaded.data.components ?? [])] };
	}
	onMount(() => {
		void load();
		if (!directory.list) void directory.load();
	});

	function component(id: number) {
		return cfg?.components.find((c) => c.server_id === id);
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!cfg) return;
		saving = true;
		saveError = null;
		try {
			cfg = await api.patch<StatusPageConfig>('/api/v1/status-page', cfg);
			toast(cfg.enabled ? 'Status page saved and published.' : 'Status page saved.');
		} catch (err) {
			saveError = errorText(err);
		} finally {
			saving = false;
		}
	}
</script>

<Section title="Public status page" description="An optional page anyone can open at /status, without signing in.">
	{#if loaded.error}
		<ErrorState error={loaded.error} what="the status page settings" onretry={load} />
	{:else if !cfg}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-24"></div></div>
	{:else}
		<form class="space-y-4" onsubmit={save}>
			<Notice kind="info" title="What the page shows">
				Only the servers you list, under the names you choose, their availability, maintenance windows you mark public, and incidents you mark public with their public title and public updates. It never shows viewers, activity, addresses, hostnames, URLs or internal notes.
			</Notice>

			<label class="flex items-center gap-2 text-sm font-medium text-fg">
				<input type="checkbox" class="checkbox" bind:checked={cfg.enabled} /> Publish the status page
			</label>
			{#if cfg.enabled}
				<p class="text-sm text-muted">
					Published at <a class="link" href="/status" target="_blank" rel="noopener">/status <Icon name="external" size={12} class="inline" /></a> (and as JSON at /api/v1/public/status).
				</p>
			{/if}

			<div class="grid gap-3 sm:grid-cols-2">
				<div class="sm:col-span-2">
					<label class="label" for="sp-title">Title</label>
					<input id="sp-title" class="input" bind:value={cfg.title} required maxlength="100" />
				</div>
				<div class="sm:col-span-2">
					<label class="label" for="sp-desc">Description (optional)</label>
					<input id="sp-desc" class="input" bind:value={cfg.description} maxlength="1000" />
				</div>
				<div class="sm:col-span-2">
					<label class="label" for="sp-footer">Footer (optional)</label>
					<input id="sp-footer" class="input" bind:value={cfg.footer} maxlength="300" />
				</div>
				<div>
					<label class="label" for="sp-accent">Accent colour (optional)</label>
					<div class="flex gap-2">
						<input
							class="h-8 w-10 shrink-0 cursor-pointer rounded border border-line-strong bg-sunken"
							type="color"
							aria-label="Pick accent colour"
							value={cfg.accent_color || '#3b82f6'}
							oninput={(e) => cfg && (cfg.accent_color = e.currentTarget.value)}
						/>
						<input id="sp-accent" class="input font-mono" bind:value={cfg.accent_color} placeholder="#3b82f6" pattern={'^(#[0-9a-fA-F]{6})?$'} />
					</div>
				</div>
				<div>
					<label class="label" for="sp-days">Resolved incidents shown (days)</label>
					<input id="sp-days" class="input num" type="number" min="1" max="90" bind:value={cfg.history_days} required />
				</div>
			</div>

			<fieldset class="space-y-2">
				<legend class="label">Servers on the page</legend>
				{#if directory.options.length === 0}
					<p class="text-sm text-muted">No servers configured.</p>
				{:else}
					{#each directory.options as o (o.id)}
						{@const comp = component(o.id)}
						<div class="flex flex-wrap items-center gap-3">
							<label class="flex w-48 items-center gap-2 text-sm text-fg">
								<input
									type="checkbox"
									class="checkbox"
									checked={Boolean(comp)}
									onchange={(e) => cfg && (cfg = withComponent(cfg, o.id, e.currentTarget.checked, comp?.display_name ?? ''))}
								/>
								{o.name}
							</label>
							{#if comp}
								<div class="min-w-48 flex-1">
									<label class="sr-only" for="sp-name-{o.id}">Public name for {o.name}</label>
									<input
										id="sp-name-{o.id}"
										class="input"
										value={comp.display_name}
										required
										maxlength="80"
										placeholder="Public name, e.g. Movies"
										aria-invalid={looksInternal(comp.display_name) || undefined}
										oninput={(e) => cfg && (cfg = withComponent(cfg, o.id, true, e.currentTarget.value))}
									/>
									{#if looksInternal(comp.display_name)}
										<p class="help text-warn">This looks like an address or hostname. It will be shown publicly.</p>
									{/if}
								</div>
							{/if}
						</div>
					{/each}
				{/if}
				<p class="help">The server's real name is never shown; only the public name you enter.</p>
			</fieldset>

			<label class="flex items-center gap-2 text-sm text-fg">
				<input type="checkbox" class="checkbox" bind:checked={cfg.show_uptime} /> Show uptime figures and daily bars
			</label>
			<label class="flex items-start gap-2 text-sm text-fg">
				<input type="checkbox" class="checkbox mt-0.5" bind:checked={cfg.publish_automatic} />
				<span>
					Publish automatic outage incidents of listed servers
					<span class="block text-xs text-subtle">They appear with a generic title and generic updates; error messages and evidence stay internal.</span>
				</span>
			</label>

			{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
			<div class="flex justify-end">
				<button type="submit" class="btn btn-primary" disabled={saving}>{saving ? 'Saving…' : 'Save'}</button>
			</div>
		</form>
	{/if}
</Section>
