<script lang="ts" module>
	// Logos belong to their owners and are shown unmodified, only to identify
	// the service (docs/third-party-icons.md). Named after the `kind` or
	// `provider` the API uses.
	const files = import.meta.glob<string>('../assets/services/*.svg', { eager: true, query: '?url', import: 'default' });
	const LOGOS = new Map(Object.entries(files).map(([path, url]) => [path.slice(path.lastIndexOf('/') + 1, -4), url]));

	/** Kinds that share another service's logo. */
	const SAME: Record<string, string> = { cloudflare_tunnel: 'cloudflare' };
	/** Dark artwork that needs a light tile to show on dark themes. */
	const ON_LIGHT = new Set(['radarr', 'matrix']);
	/** Channels and sources that are not a product with a logo. */
	const GENERIC: Record<string, IconName> = {
		email: 'mail',
		webhook: 'link',
		inapp: 'bell',
		browser_push: 'monitor',
		server_pull: 'servers'
	};
</script>

<script lang="ts">
	import Icon, { type IconName } from './Icon.svelte';

	// Decorative: the service's name is always written next to it.
	let { kind, size = 18, class: cls = '' }: { kind: string; size?: number; class?: string } = $props();
	const name = $derived(SAME[kind] ?? kind);
	const logo = $derived(LOGOS.get(name));
</script>

{#if logo}
	<img
		src={logo}
		alt=""
		width={size}
		height={size}
		class="shrink-0 object-contain {ON_LIGHT.has(name) ? 'rounded-[22%] bg-white p-[8%]' : ''} {cls}"
		style="width: {size}px; height: {size}px"
	/>
{:else}
	<span class="grid shrink-0 place-items-center text-muted {cls}" style="width: {size}px; height: {size}px">
		<Icon name={GENERIC[kind] ?? 'report'} size={Math.round(size * 0.9)} />
	</span>
{/if}
