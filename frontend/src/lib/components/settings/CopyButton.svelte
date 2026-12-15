<script lang="ts">
	import Icon from '../Icon.svelte';

	let { text, label = 'Copy' }: { text: string; label?: string } = $props();
	let copied = $state(false);

	async function copy() {
		try {
			await navigator.clipboard.writeText(text);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			copied = false;
		}
	}
</script>

<button type="button" class="btn btn-sm" onclick={copy}>
	<Icon name={copied ? 'check' : 'copy'} size={14} />
	{copied ? 'Copied' : label}
</button>
<span class="sr-only" role="status" aria-live="polite">{copied ? 'Copied to clipboard' : ''}</span>
