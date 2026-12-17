<script lang="ts">
	// Browser notifications for the signed-in account: turn them on or off on
	// this device, list the account's other browsers, remove them and send a
	// test. Delivery happens on the server through the browser vendor's push
	// service; the service worker shows the notification.
	import { onMount, tick } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, errorText } from '../../api.ts';
	import { clock } from '../../clock.svelte.ts';
	import { formatDateTime, relativeTime } from '../../format.ts';
	import {
		base64UrlToBytes,
		currentPushEnv,
		deviceLabel,
		endpointHash,
		PUSH_STATUS_PATH,
		pushServiceName,
		pushUnsupportedReason,
		sameKey,
		swRegistration,
		unsupportedText,
		type PushDevice,
		type PushStatus,
		type PushTestResult,
		type PushUnsupportedReason
	} from '../../push.ts';
	import { toast } from '../../toast.svelte.ts';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';

	let { canManage = false }: { canManage?: boolean } = $props();

	let status = $state<PushStatus | null>(null);
	let loadError = $state<unknown>(null);
	let unsupported = $state<PushUnsupportedReason | null>(null);
	let permission = $state<NotificationPermission>('default');
	/** endpoint_hash of this browser's subscription, when it has one. */
	let currentHash = $state<string | null>(null);
	let checked = $state(false);
	let busy = $state(false);
	let actionError = $state<{ message: string; hint: string } | null>(null);
	let rowBusy = $state<Record<number, boolean>>({});

	const devices = $derived(status?.devices ?? []);
	const thisDevice = $derived(currentHash ? (devices.find((d) => d.endpoint_hash === currentHash) ?? null) : null);
	const atLimit = $derived(!!status && !thisDevice && devices.length >= status.max_devices);

	async function loadStatus() {
		loadError = null;
		try {
			status = await api.get<PushStatus>(PUSH_STATUS_PATH);
		} catch (err) {
			loadError = err;
		}
	}

	/** The app's service worker, waiting briefly for it to install. */
	async function registration(): Promise<ServiceWorkerRegistration> {
		const reg = await swRegistration();
		if (reg) return reg;
		const ready = await Promise.race([
			navigator.serviceWorker.ready,
			new Promise<null>((r) => setTimeout(() => r(null), 8000))
		]);
		if (!ready) throw new Error('The app’s service worker is not running yet. Reload the page and try again.');
		return ready;
	}

	/**
	 * Compares this browser's subscription with the server. A subscription
	 * the server no longer knows (removed from another device, expired, or
	 * made for another account or an older key) is dropped locally so the
	 * state shown is the one that receives notifications.
	 */
	async function reconcile() {
		currentHash = null;
		if (unsupported) return;
		permission = Notification.permission;
		const reg = await swRegistration();
		const sub = await reg?.pushManager.getSubscription();
		if (!sub) return;
		const hash = await endpointHash(sub.endpoint);
		if (status?.available) {
			const known = status.devices.some((d) => d.endpoint_hash === hash);
			if (!known || !sameKey(sub.options.applicationServerKey, status.public_key)) {
				await sub.unsubscribe().catch(() => {});
				return;
			}
		}
		currentHash = hash;
	}

	async function refresh() {
		await loadStatus();
		try {
			await reconcile();
		} catch {
			currentHash = null;
		}
		checked = true;
	}

	onMount(() => {
		unsupported = pushUnsupportedReason(currentPushEnv());
		void refresh();
	});

	async function turnOn() {
		if (!status?.public_key) return;
		actionError = null;
		busy = true;
		let sub: PushSubscription | null = null;
		try {
			permission = await Notification.requestPermission();
			if (permission !== 'granted') {
				actionError = {
					message: permission === 'denied' ? 'Notifications are blocked for this site.' : 'Notifications were not allowed.',
					hint: 'Allow notifications for this site in the browser’s site settings, then try again.'
				};
				return;
			}
			const reg = await registration();
			const existing = await reg.pushManager.getSubscription();
			if (existing && !sameKey(existing.options.applicationServerKey, status.public_key)) await existing.unsubscribe();
			sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: base64UrlToBytes(status.public_key) });
			const device = await api.post<PushDevice>('/api/v1/notifications/push/subscriptions', {
				...sub.toJSON(),
				label: deviceLabel(navigator.userAgent)
			});
			currentHash = device.endpoint_hash;
			toast('Browser notifications are on for this device.');
			await loadStatus();
		} catch (err) {
			// Do not leave a subscription the server does not know about.
			await sub?.unsubscribe().catch(() => {});
			actionError = errorText(err);
		} finally {
			busy = false;
		}
	}

	async function turnOff() {
		actionError = null;
		busy = true;
		try {
			const reg = await swRegistration();
			const sub = await reg?.pushManager.getSubscription();
			if (sub) {
				await api.post('/api/v1/notifications/push/unsubscribe', { endpoint: sub.endpoint });
				await sub.unsubscribe();
			}
			currentHash = null;
			toast('Browser notifications are off for this device.');
			await loadStatus();
		} catch (err) {
			actionError = errorText(err);
		} finally {
			busy = false;
		}
	}

	async function remove(d: PushDevice) {
		if (d.endpoint_hash === currentHash) return turnOff();
		rowBusy[d.id] = true;
		try {
			await api.del(`/api/v1/notifications/push/subscriptions/${d.id}`);
			toast(`“${d.label}” no longer receives notifications.`);
			await loadStatus();
			await tick();
			document.querySelector<HTMLElement>('[data-push-heading]')?.focus();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			rowBusy[d.id] = false;
		}
	}

	async function test(d: PushDevice) {
		rowBusy[d.id] = true;
		try {
			const res = await api.post<PushTestResult>(`/api/v1/notifications/push/subscriptions/${d.id}/test`, {});
			if (res.ok) toast(`Test notification sent to “${d.label}”.`);
			else if (res.removed) toast(`“${d.label}” is no longer subscribed and was removed.`, 'bad');
			else toast(res.error ?? 'The test notification could not be sent.', 'bad');
			await loadStatus();
		} catch (err) {
			toast(errorText(err).message, 'bad');
		} finally {
			rowBusy[d.id] = false;
		}
	}
</script>

{#snippet deviceRow(d: PushDevice)}
	{@const isThis = d.endpoint_hash === currentHash}
	<li class="flex flex-wrap items-start gap-3 px-pad py-3" data-push-device={d.id}>
		<Icon name="monitor" size={16} class="mt-0.5 text-subtle" />
		<div class="min-w-0 flex-1">
			<p class="text-sm font-medium text-fg">
				{d.label}
				{#if isThis}<span class="badge ml-1 align-middle text-accent">This device</span>{/if}
			</p>
			<p class="mt-0.5 text-xs text-subtle">
				Through {pushServiceName(d.push_service)} ·
				added <time datetime={new Date(d.created_at).toISOString()} title={formatDateTime(d.created_at)}>{relativeTime(d.created_at, clock.now)}</time>
				{#if d.last_success_at}
					· last delivered
					<time datetime={new Date(d.last_success_at).toISOString()} title={formatDateTime(d.last_success_at)}
						>{relativeTime(d.last_success_at, clock.now)}</time
					>
				{/if}
			</p>
			{#if d.last_error && (!d.last_success_at || (d.last_error_at ?? 0) > d.last_success_at)}
				<p class="mt-1 text-xs break-words text-bad">Last attempt failed: {d.last_error}</p>
			{/if}
		</div>
		<div class="flex gap-1">
			<button
				type="button"
				class="btn btn-ghost btn-sm"
				onclick={() => test(d)}
				disabled={!!rowBusy[d.id] || !status?.available || status.enabled_channels === 0}
			>
				<Icon name="send" size={14} /> Send test<span class="sr-only"> to {d.label}</span>
			</button>
			<button type="button" class="btn btn-ghost btn-sm" onclick={() => remove(d)} disabled={!!rowBusy[d.id] || (isThis && busy)}>
				<Icon name="trash" size={14} /> Remove<span class="sr-only"> {d.label}</span>
			</button>
		</div>
	</li>
{/snippet}

<Section
	title="Browser notifications"
	description="Show your Waywatch notifications on this device, even when Waywatch is not open. Turn them on separately in each browser."
>
	{#if loadError && !status}
		<ErrorState error={loadError} what="browser notification settings" onretry={() => refresh()} />
	{:else if !status || !checked}
		<div class="skeleton h-10"></div>
	{:else}
		<div class="space-y-4">
			<h3 class="sr-only" tabindex="-1" data-push-heading>This device</h3>
			{#if unsupported}
				{@const t = unsupportedText(unsupported)}
				<Notice kind="warn" title={t.title}>{t.body}</Notice>
			{:else if !status.available}
				<Notice kind="info" title="Not set up yet">
					{status.reason}
					{#if canManage}
						<a class="link" href={resolve('notifications') + '?tab=channels'}>Add a Browser push channel</a>.
					{/if}
				</Notice>
			{:else}
				{#if permission === 'denied' && !thisDevice}
					<Notice kind="warn" title="Notifications are blocked for this site">
						Allow notifications for this site in your browser’s site settings, then reload this page.
					</Notice>
				{/if}
				{#if status.enabled_channels === 0}
					<Notice kind="info" title="Paused by an administrator">
						The Browser push channel is turned off, so nothing is sent at the moment. Your devices stay subscribed.
					</Notice>
				{/if}
				<div class="flex flex-wrap items-center justify-between gap-3">
					<p class="flex items-center gap-2 text-sm" data-testid="push-state">
						<Icon name={thisDevice ? 'bell' : 'monitor'} size={16} class={thisDevice ? 'text-accent' : 'text-subtle'} />
						{#if thisDevice}
							<span><span class="font-medium text-fg">On</span> for this device ({thisDevice.label}).</span>
						{:else}
							<span><span class="font-medium text-fg">Off</span> for this device.</span>
						{/if}
					</p>
					{#if thisDevice}
						<button type="button" class="btn btn-sm" onclick={turnOff} disabled={busy}>
							{busy ? 'Turning off…' : 'Turn off on this device'}
						</button>
					{:else}
						<button
							type="button"
							class="btn btn-primary btn-sm"
							onclick={turnOn}
							disabled={busy || atLimit || permission === 'denied'}
						>
							<Icon name="bell" size={14} />
							{busy ? 'Turning on…' : 'Enable browser notifications on this device'}
						</button>
					{/if}
				</div>
				{#if atLimit}
					<p class="help">Your account already has {status.max_devices} browsers, the maximum. Remove one below first.</p>
				{/if}
				<p class="help">
					Notifications are sent through your browser vendor’s push service (for example Google, Mozilla or Apple), encrypted so
					that only this browser can read them. They contain the same title and text as your inbox.
				</p>
			{/if}
			{#if actionError}<Notice kind="bad" title={actionError.message} hint={actionError.hint} />{/if}

			{#if devices.length}
				<div>
					<h3 class="eyebrow mb-2">Your browsers ({devices.length} of {status.max_devices})</h3>
					<ul class="-mx-pad divide-y divide-line border-y border-line">
						{#each devices as d (d.id)}
							{@render deviceRow(d)}
						{/each}
					</ul>
				</div>
			{/if}
		</div>
	{/if}
</Section>
