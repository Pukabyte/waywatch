<script lang="ts">
	// Sends a labelled test message to a channel now and shows the outcome.
	import { resolve } from '$app/paths';
	import { api, ApiError, errorText } from '../../api.ts';
	import type { Channel, TestResult } from '../../notifications.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		channel: Channel | null;
	}
	let { open = $bindable(), channel }: Props = $props();

	let trigger = $state('');
	let busy = $state(false);
	let result = $state<TestResult | null>(null);
	let failure = $state<{ message: string; hint: string } | null>(null);

	const available = $derived(notifyData.triggerList.filter((t) => t.available));

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			trigger = '';
			result = null;
			failure = null;
		}
		wasOpen = open;
	});

	async function send() {
		if (!channel) return;
		busy = true;
		result = null;
		failure = null;
		try {
			result = await api.post<TestResult>(
				`/api/v1/notifications/channels/${channel.id}/test`,
				trigger ? { trigger } : {}
			);
		} catch (err) {
			const t = errorText(err);
			if (err instanceof ApiError && err.status === 429) {
				failure = {
					message: t.message,
					hint: `Test messages are limited to 6 per minute per channel.${err.retryAfter ? ` Try again in ${err.retryAfter} s.` : ''}`
				};
			} else {
				failure = t;
			}
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="Send a test message" description={channel ? `To “${channel.name}” (${notifyData.kindName(channel.kind)})` : ''} size="md">
	<div class="space-y-4">
		<div>
			<label class="label" for="test-trigger">Message</label>
			<select id="test-trigger" class="select" bind:value={trigger}>
				<option value="">Generic test message</option>
				{#each available as t (t.id)}
					<option value={t.id}>Sample “{t.name}” notification</option>
				{/each}
			</select>
			<p class="help">Sent once, right away, without retries, and marked as a test. Samples use made-up data, not real users.</p>
		</div>

		{#if !channel?.enabled}
			<Notice kind="info">This channel is disabled. Test messages are still sent.</Notice>
		{/if}

		{#if result}
			{#if result.ok}
				<Notice kind="ok" title="Delivered">
					{#if channel?.kind === 'inapp'}
						It appears under the bell in the header.
					{:else if channel?.kind === 'browser_push'}
						Sent to the browsers that turned on notifications. The notes below say how many received it.
					{:else}
						The service accepted “{result.title}”. Check that it arrived and looks right.
					{/if}
				</Notice>
			{:else}
				<Notice kind="bad" title="Delivery failed">
					<span class="font-mono text-xs break-words">{result.error}</span>
				</Notice>
			{/if}
			{#if result.notes.length}
				<ul class="list-disc space-y-0.5 pl-5 text-xs text-muted">
					{#each result.notes as n, i (i)}<li>{n}</li>{/each}
				</ul>
			{/if}
			<p class="text-xs text-subtle">
				Logged as delivery #{result.delivery_id}.
				<a class="link" href={resolve('notifications') + '?tab=log'} onclick={() => (open = false)}>Open the delivery log</a>
			</p>
		{/if}
		{#if failure}<Notice kind="bad" title={failure.message} hint={failure.hint} />{/if}
	</div>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Close</button>
		<button type="button" class="btn btn-primary" onclick={send} disabled={busy || !channel}>
			<Icon name="send" size={14} />
			{busy ? 'Sending…' : result ? 'Send again' : 'Send test'}
		</button>
	{/snippet}
</Dialog>
