<script lang="ts" module>
	export type ActionKind = 'message' | 'stop';
</script>

<script lang="ts">
	// Message and stop dialogs for a live session. The backend re-checks the
	// permission and the server capability.
	import { api, errorText } from '../../api.ts';
	import { itemTitles } from '../../format.ts';
	import { toast } from '../../toast.svelte.ts';
	import type { LiveSession } from '../../types.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		target: { kind: ActionKind; session: LiveSession } | null;
	}
	let { target = $bindable() }: Props = $props();

	let open = $state(false);
	let header = $state('');
	let text = $state('');
	let reason = $state('');
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	$effect(() => {
		if (target) {
			header = '';
			text = '';
			reason = '';
			error = null;
			open = true;
		}
	});

	const s = $derived(target?.session ?? null);
	const label = $derived(s ? `${s.user_name || 'Unknown user'} — ${itemTitles(s.item).primary}` : '');
	const path = $derived(s ? `/api/v1/sessions/${s.server_id}/${encodeURIComponent(s.id)}` : '');

	async function send(e: SubmitEvent) {
		e.preventDefault();
		if (!s) return;
		if (!text.trim()) {
			error = { message: 'Write a message.', hint: '' };
			return;
		}
		busy = true;
		error = null;
		try {
			await api.post(`${path}/message`, { header: header.trim(), text: text.trim(), timeout_ms: 10000 });
			toast(`Message sent to ${s.user_name || 'the viewer'}.`);
			open = false;
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	async function stop(e: SubmitEvent) {
		e.preventDefault();
		if (!s) return;
		busy = true;
		error = null;
		try {
			await api.post(`${path}/stop`, { confirm: true, message: reason.trim() });
			toast(`Stopped the stream for ${s.user_name || 'the viewer'}.`);
			open = false;
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

{#if target?.kind === 'message'}
	<Dialog bind:open title="Send a message" description={label} size="sm" onclose={() => (target = null)}>
		<form id="msg-form" class="space-y-4" onsubmit={send} novalidate>
			<div>
				<label class="label" for="msg-h">Heading <span class="font-normal text-subtle">(optional)</span></label>
				<input id="msg-h" class="input" maxlength="100" placeholder="Message from the server administrator" bind:value={header} />
			</div>
			<div>
				<label class="label" for="msg-t">Message</label>
				<textarea id="msg-t" class="input min-h-24" maxlength="500" bind:value={text}></textarea>
				<p class="help num">{text.length}/500 · Shown on the viewer's screen for about 10 seconds, if the client supports it.</p>
			</div>
			{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
		</form>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
			<button type="submit" form="msg-form" class="btn btn-primary" disabled={busy}>{busy ? 'Sending…' : 'Send message'}</button>
		{/snippet}
	</Dialog>
{:else if target?.kind === 'stop'}
	<Dialog bind:open title="Stop this stream?" description={label} size="sm" initialFocus="[data-autofocus]" onclose={() => (target = null)}>
		<form id="stop-form" class="space-y-4" onsubmit={stop} novalidate>
			<p class="text-sm text-muted">
				Playback ends immediately on {s?.device_name || s?.client || 'the device'}. The viewer can start it again.
			</p>
			<div>
				<label class="label" for="stop-r">Reason shown to the viewer <span class="font-normal text-subtle">(optional)</span></label>
				<textarea id="stop-r" class="input min-h-20" maxlength="500" bind:value={reason} placeholder="For example: server maintenance in 5 minutes"></textarea>
			</div>
			{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
		</form>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)} data-autofocus>Cancel</button>
			<button type="submit" form="stop-form" class="btn btn-danger" disabled={busy}>{busy ? 'Stopping…' : 'Stop stream'}</button>
		{/snippet}
	</Dialog>
{/if}
