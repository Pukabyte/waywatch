<script lang="ts">
	// "Forget this user": removes what Waywatch recorded about a media user.
	// Their account on the media server is never touched.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatNumber, plural } from '../../format.ts';
	import type { ForgetCounts } from '../../privacy.ts';
	import Dialog from '../Dialog.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		userId: number;
		userName: string;
		serverName: string;
		onforgotten?: (done: ForgetCounts) => void;
	}
	let { open = $bindable(), userId, userName, serverName, onforgotten }: Props = $props();

	let preview = $state<ForgetCounts | null>(null);
	let loadError = $state<{ message: string; hint: string } | null>(null);
	let typed = $state('');
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			typed = '';
			error = null;
			void load();
		}
		wasOpen = open;
	});

	async function load() {
		preview = null;
		loadError = null;
		try {
			preview = await api.get<ForgetCounts>(`/api/v1/privacy/users/${userId}/forget`);
		} catch (err) {
			loadError = errorText(err);
		}
	}

	const matches = $derived(typed.trim() === userName.trim());

	async function forget() {
		busy = true;
		error = null;
		try {
			const done = await api.post<ForgetCounts>(`/api/v1/privacy/users/${userId}/forget`, { confirm: true });
			toast(`Forgot ${userName}: ${plural(done.plays, 'play')} and ${plural(done.devices, 'device')} removed.`);
			open = false;
			onforgotten?.(done);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="Forget {userName}?" description="Removes what Waywatch recorded about this user on {serverName}." size="sm">
	{#if loadError}
		<Notice kind="bad" title={loadError.message} hint={loadError.hint} />
	{:else if !preview}
		<div class="space-y-2" role="status" aria-label="Counting the user's data">
			<div class="skeleton h-6"></div>
			<div class="skeleton h-6"></div>
		</div>
	{:else}
		<ul class="space-y-1 text-sm">
			<li class="flex justify-between gap-3"><span class="text-muted">Finished plays</span><span class="num text-fg">{formatNumber(preview.plays)}</span></li>
			<li class="flex justify-between gap-3"><span class="text-muted">Timeline events</span><span class="num text-fg">{formatNumber(preview.events)}</span></li>
			<li class="flex justify-between gap-3"><span class="text-muted">Plays with an IP address</span><span class="num text-fg">{formatNumber(preview.with_ip)}</span></li>
			<li class="flex justify-between gap-3"><span class="text-muted">Devices only they used</span><span class="num text-fg">{formatNumber(preview.devices)}</span></li>
		</ul>
		<div class="mt-3 space-y-2 text-xs text-muted">
			<p>
				Their account on the media server is not changed. Waywatch keeps the user entry so they are not announced as a
				new user; new playback is recorded as usual.
			</p>
			<p>A device removed here that is used again shows up as a new device.</p>
			{#if preview.active > 0}
				<p class="text-warn">
					{plural(preview.active, 'play')} in progress {preview.active === 1 ? 'is' : 'are'} kept. Forget the user again
					once {preview.active === 1 ? 'it has' : 'they have'} finished.
				</p>
			{/if}
		</div>
		<div class="mt-4">
			<label class="label" for="fu-name">Type <span class="font-mono text-fg">{userName}</span> to confirm</label>
			<input id="fu-name" class="input" autocomplete="off" spellcheck="false" bind:value={typed} />
		</div>
	{/if}
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" disabled={!preview || !matches || busy} onclick={forget}>
			<Icon name="trash" size={14} />
			{busy ? 'Forgetting…' : 'Forget user'}
		</button>
	{/snippet}
</Dialog>
