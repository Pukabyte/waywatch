<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
</script>

<svelte:head><title>{page.status} · Waywatch</title></svelte:head>

<main class="grid min-h-dvh place-items-center p-6">
	<div class="max-w-sm text-center">
		<p class="eyebrow">Error {page.status}</p>
		<h1 class="mt-1 text-xl font-semibold">
			{page.status === 404 ? 'Page not found' : 'Something went wrong'}
		</h1>
		<p class="mt-2 text-sm text-muted">{page.error?.message ?? ''}</p>
		<a class="btn mt-5" href={resolve('')}>Back to overview</a>
	</div>
</main>
