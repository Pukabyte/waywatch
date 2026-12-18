<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import type { Health } from '../../types.ts';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Logo from '../Logo.svelte';
	import Section from './Section.svelte';

	const health = new Async<Health>();
	const load = () => void health.run((signal) => api.get<Health>('/api/v1/health', { signal }));
	onMount(load);
</script>

<Section title="About">
	<div class="space-y-4">
		<div class="flex items-center gap-3">
			<Logo size={40} />
			<div>
				<p class="text-base font-semibold text-fg">Waywatch</p>
				<p class="text-sm text-muted">Every stream. Every server. One view.</p>
			</div>
		</div>

		{#if health.error}
			<ErrorState error={health.error} what="version information" onretry={load} compact />
		{:else}
			<dl class="kv">
				<dt>Version</dt>
				<dd class="num font-mono">
					{#if health.data}{health.data.version || 'unknown'}{:else}<span class="skeleton inline-block h-4 w-20 align-middle"></span>{/if}
				</dd>
				<dt>Status</dt>
				<dd>
					{#if health.data}
						{#if health.data.status === 'ok'}
							<span class="badge text-ok"><Icon name="check" size={12} /> OK</span>
						{:else}
							<span class="badge text-warn"><Icon name="alert" size={12} /> Degraded</span>
						{/if}
					{/if}
				</dd>
				<dt>API</dt>
				<dd class="space-y-1">
					<a class="link block" href={resolve('/(app)/api-docs')}>API reference</a>
					<a class="link inline-flex items-center gap-1" href="/api/v1/openapi.json" target="_blank" rel="noopener">
						OpenAPI document <Icon name="external" size={12} /><span class="sr-only">(opens in a new tab)</span>
					</a>
				</dd>
				<dt>Source</dt>
				<dd>Source-available under the PolyForm Noncommercial License 1.0.0</dd>
			</dl>
		{/if}
	</div>
</Section>
