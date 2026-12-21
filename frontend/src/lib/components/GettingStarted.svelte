<script lang="ts">
	// Dismissible first-run checklist for the Overview: add a server (with the
	// connection test built into the form), import history, set up notifications.
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api } from '../api.ts';
	import { directory } from '../directory.svelte.ts';
	import { can } from '../session.svelte.ts';
	import { toast } from '../toast.svelte.ts';
	import { buildSteps, parseRemembered, PROVIDER_HINTS, recommendedImportSource, shouldShow, STORAGE_KEY, type Remembered } from '../onboarding.ts';
	import Dialog from './Dialog.svelte';
	import Icon from './Icon.svelte';
	import ServerForm from './ServerForm.svelte';

	let remembered = $state<Remembered>({ started: false, dismissed: false });
	let addOpen = $state(false);
	let addKey = $state(0);

	onMount(() => {
		try {
			remembered = parseRemembered(localStorage.getItem(STORAGE_KEY));
		} catch {
			/* storage disabled: the checklist is just not remembered */
		}
	});

	function remember(patch: Partial<Remembered>) {
		remembered = { ...remembered, ...patch };
		try {
			localStorage.setItem(STORAGE_KEY, JSON.stringify(remembered));
		} catch {
			/* storage full or disabled */
		}
	}

	// Real state for the optional steps; stays null (unticked) when unreadable.
	let imported = $state<boolean | null>(null);
	let hasChannel = $state<boolean | null>(null);
	$effect(() => {
		if (can('history.import')) {
			api.get<{ items: unknown[] }>('/api/v1/imports').then(
				(r) => (imported = (r.items ?? []).length > 0),
				() => (imported = null)
			);
		}
		if (can('notifications.manage')) {
			api.get<{ channels: unknown[] }>('/api/v1/notifications/channels').then(
				(r) => (hasChannel = (r.channels ?? []).length > 0),
				() => (hasChannel = null)
			);
		}
	});
	const importHref = $derived.by(() => {
		const src = recommendedImportSource(directory.list?.[0]?.provider);
		return `${resolve('history/import')}?new=1${src ? `&source=${src}` : ''}`;
	});

	const count = $derived(directory.list ? directory.list.length : null);
	const steps = $derived(
		buildSteps(!!count, {
			manageServers: can('servers.manage'),
			importHistory: can('history.import'),
			manageNotifications: can('notifications.manage')
		}, { imported: imported === true, hasChannel: hasChannel === true })
	);
	const visible = $derived(shouldShow(count, remembered, steps));
	const total = $derived(steps.length);
	const doneCount = $derived(steps.filter((s) => s.done).length);
</script>

{#if visible}
	<section class="card mb-gutter" aria-labelledby="gs-h">
		<div class="flex items-start gap-3 border-b border-line p-pad">
			<div class="min-w-0 flex-1">
				<h2 id="gs-h" class="text-base font-semibold">Get Waywatch set up</h2>
				<p class="mt-0.5 text-sm text-muted">
					{doneCount} of {total} steps done. Each step is optional and you can do it later from the menu.
				</p>
			</div>
			<button type="button" class="btn btn-ghost btn-sm" onclick={() => remember({ dismissed: true })}>
				Dismiss
			</button>
		</div>
		<ol class="divide-y divide-line">
			{#each steps as s, i (s.id)}
				<li class="p-pad" aria-label="{s.title}{s.done ? ', done' : ''}">
					<div class="flex flex-wrap items-start gap-x-4 gap-y-2">
						<span class="num mt-0.5 grid size-6 shrink-0 place-items-center rounded-full border border-line text-xs {s.done ? 'bg-raised text-good' : 'text-muted'}" aria-hidden="true">
							{#if s.done}<Icon name="check" size={12} />{:else}{i + 1}{/if}
						</span>
						<div class="min-w-0 flex-1 basis-72">
							<h3 class="font-medium text-fg">{s.title}</h3>
							{#if s.id === 'server'}
								<p class="mt-0.5 text-sm text-muted">
									Waywatch monitors an Emby, Jellyfin, Plex or Silo server. The form tests the connection and shows what the server supports before saving.
								</p>
								<dl class="mt-2 grid gap-x-6 gap-y-1 text-xs sm:grid-cols-2">
									{#each PROVIDER_HINTS as h (h.provider)}
										<div><dt class="font-medium text-fg">{h.label}</dt><dd class="text-muted">{h.url} {h.key}</dd></div>
									{/each}
								</dl>
							{:else if s.id === 'import'}
								<p class="mt-0.5 text-sm text-muted">
									Plays from before you added a server can be brought in from a plugin, a backup or an export.
									{#if !count}Add a server first if you want to read the history from it.{/if}
								</p>
								<ul class="mt-2 space-y-1 text-xs text-muted">
									{#each PROVIDER_HINTS as h (h.provider)}
										<li><span class="font-medium text-fg">{h.label}:</span> {h.importHint}</li>
									{/each}
								</ul>
							{:else}
								<p class="mt-0.5 text-sm text-muted">Get a message when a server goes offline, a stream starts or a rule fires.</p>
							{/if}
						</div>
						<div class="shrink-0">
							{#if s.id === 'server'}
								<button type="button" class="btn {s.done ? 'btn-ghost' : 'btn-primary'}" onclick={() => { addKey++; addOpen = true; }}>
									<Icon name="plus" size={14} /> {s.done ? 'Add another' : 'Add a server'}
								</button>
							{:else if s.id === 'import'}
								<a class="btn btn-ghost" href={importHref}>Import history</a>
							{:else}
								<a class="btn btn-ghost" href={resolve('notifications')}>Open notifications</a>
							{/if}
						</div>
					</div>
				</li>
			{/each}
		</ol>
		<div class="flex justify-end border-t border-line px-pad py-2">
			<button type="button" class="btn btn-ghost btn-sm" onclick={() => remember({ dismissed: true })}>Finish</button>
		</div>
	</section>

	{#if can('servers.manage')}
		<Dialog bind:open={addOpen} title="Add a media server" size="lg">
			{#key addKey}
				<ServerForm
					onsaved={(sv) => {
						addOpen = false;
						remember({ started: true });
						toast(`${sv.name} added. Monitoring has started.`);
						void directory.load();
					}}
					oncancel={() => (addOpen = false)}
				/>
			{/key}
		</Dialog>
	{/if}
{/if}
