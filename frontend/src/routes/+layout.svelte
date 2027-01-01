<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { goto, onNavigate } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { navigating, page } from '$app/state';
	import { appPath } from '#lib/apppath.ts';
	import { bootstrap, session } from '#lib/session.svelte.ts';
	import { applyPrefs, reduceMotion, watchSystemTheme } from '#lib/prefs.svelte.ts';
	import { startClock } from '#lib/clock.svelte.ts';
	import { errorText } from '#lib/api.ts';
	import Logo from '#lib/components/Logo.svelte';
	import Toasts from '#lib/components/Toasts.svelte';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
	let bootError = $state<{ message: string; hint: string } | null>(null);
	// The public status page needs no session and must not redirect to sign-in.
	const publicPage = $derived(appPath(page.url.pathname) === '/status');

	async function boot() {
		bootError = null;
		try {
			const result = await bootstrap();
			const path = appPath(page.url.pathname);
			const here = path + page.url.search;
			if (result === 'setup' && path !== '/setup') {
				await goto(resolve('/setup'), { replace: true });
			} else if (result === 'login' && path !== '/login') {
				await goto(resolve('/login') + (path === '/' ? '' : '?next=' + encodeURIComponent(here)), {
					replace: true
				});
			} else if (result === 'mfa' && path !== '/login') {
				await goto(resolve('/login') + '?step=mfa', { replace: true });
			} else if (result === 'ok' && path === '/login') {
				await goto(resolve(''), { replace: true });
			}
			session.ready = true;
		} catch (err) {
			bootError = errorText(err);
		}
	}

	// A short fade between pages, where the browser can do it.
	onNavigate((nav) => {
		if (!document.startViewTransition || reduceMotion() || nav.from?.url.pathname === nav.to?.url.pathname) return;
		return new Promise((done) => {
			const fade = document.startViewTransition(async () => {
				done();
				await nav.complete.catch(() => {});
			});
			// Rejects when it is skipped, such as by a second click; the page still changes.
			fade.ready.catch(() => {});
		});
	});

	onMount(() => {
		applyPrefs();
		startClock();
		const unwatch = watchSystemTheme();
		if (!publicPage) void boot();
		return unwatch;
	});
</script>

{#if navigating.to}<div class="nav-progress" aria-hidden="true"></div>{/if}
{#if session.ready || publicPage}
	{@render children()}
{:else}
	<div class="grid min-h-dvh place-items-center p-6">
		<div class="flex flex-col items-center gap-4 text-center">
			<Logo width={220} wordmark />
			{#if bootError}
				<div role="alert" class="max-w-sm">
					<p class="font-medium text-fg">{bootError.message}</p>
					{#if bootError.hint}<p class="mt-1 text-sm text-muted">{bootError.hint}</p>{/if}
					<button type="button" class="btn mt-4" onclick={boot}>Try again</button>
				</div>
			{:else}
				<p class="text-sm text-muted" role="status">Loading Waywatch…</p>
			{/if}
		</div>
	</div>
{/if}

<Toasts />
{#if import.meta.env.VITE_DEMO === '1'}
	{#await import('#lib/demo/DemoBanner.svelte') then banner}
		<banner.default />
	{/await}
{/if}
