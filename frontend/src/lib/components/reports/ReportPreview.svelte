<script lang="ts">
	// Shows a report preview: the email/download HTML in a sandboxed frame
	// (no scripts, no same-origin access) and the short summary chat channels get.
	import type { PreviewResult } from '../../reports.ts';
	import Notice from '../Notice.svelte';

	let { preview, busy = false }: { preview: PreviewResult; busy?: boolean } = $props();
	let view = $state<'html' | 'summary'>('html');
	const uid = `rpv-${Math.random().toString(36).slice(2, 8)}`;
</script>

<div class="space-y-3 {busy ? 'opacity-60' : ''}">
	<Notice kind="info">
		{preview.notice} Period: {preview.data.period.label} ({preview.data.period.timezone}).
	</Notice>
	<div class="flex gap-1" role="radiogroup" aria-label="Preview format">
		<button
			type="button"
			role="radio"
			aria-checked={view === 'html'}
			class="btn btn-sm {view === 'html' ? 'btn-primary' : 'btn-ghost'}"
			onclick={() => (view = 'html')}
		>
			Email and download
		</button>
		<button
			type="button"
			role="radio"
			aria-checked={view === 'summary'}
			class="btn btn-sm {view === 'summary' ? 'btn-primary' : 'btn-ghost'}"
			onclick={() => (view = 'summary')}
		>
			Chat summary
		</button>
	</div>
	{#if view === 'html'}
		<iframe
			title="Report preview"
			sandbox=""
			referrerpolicy="no-referrer"
			srcdoc={preview.html}
			class="h-[65dvh] w-full rounded-md border border-line bg-white"
		></iframe>
	{:else}
		<div class="space-y-3 rounded-md bg-sunken p-3" aria-labelledby="{uid}-s">
			<p id="{uid}-s" class="text-xs text-subtle">
				Discord gets this as an embed; Slack, Telegram, webhooks and the other channels get the same text. In-app
				notifications for reports covering several servers only link to the Reports page.
			</p>
			{#if preview.lead}<p class="text-sm break-words whitespace-pre-line text-fg">{preview.lead}</p>{/if}
			{#if preview.fields.length}
				<dl class="grid gap-x-4 gap-y-2 sm:grid-cols-2">
					{#each preview.fields as f, i (i)}
						<div class="min-w-0">
							<dt class="text-xs font-medium text-muted">{f.name}</dt>
							<dd class="text-sm break-words whitespace-pre-line text-fg">{f.value}</dd>
						</div>
					{/each}
				</dl>
			{/if}
			<details>
				<summary class="cursor-pointer text-xs text-muted">Plain text</summary>
				<pre
					class="mt-1 max-h-72 overflow-auto rounded bg-surface p-2 font-mono text-[0.6875rem] break-words whitespace-pre-wrap text-muted">{preview.text}</pre>
			</details>
		</div>
	{/if}
</div>
