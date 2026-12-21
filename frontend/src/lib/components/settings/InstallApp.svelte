<script lang="ts">
	import { installApp } from '../../install.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import Icon from '../Icon.svelte';

	async function install() {
		if (await installApp.install()) toast('Waywatch was added to this device.');
	}
</script>

<div>
	<p class="label">Install as an app</p>
	{#if installApp.installed}
		<p class="text-sm text-muted">Waywatch is running as an installed app on this device.</p>
	{:else if installApp.available}
		<p class="mb-2 text-sm text-muted">
			Opens Waywatch in its own window, with shortcuts to Live Activity and History.
		</p>
		<button type="button" class="btn" onclick={install}><Icon name="download" size={16} /> Install Waywatch</button>
	{:else}
		<p class="text-sm text-muted">
			Your browser has not offered an install prompt. Browsers only do so over HTTPS (or on localhost). In Chrome and Edge use
			the install icon in the address bar or the browser menu; on iPhone and iPad choose Share, then Add to Home Screen.
		</p>
	{/if}
</div>
