<script lang="ts">
	// Per-widget settings. Changes apply to the layout being edited right away;
	// they are stored when the layout is saved.
	import { directory } from '../../directory.svelte.ts';
	import { providerLabel } from '../../format.ts';
	import { CATALOG, type SettingValue, type WidgetItem } from '../../dashboard/layout.ts';
	import { LIMIT_CHOICES, SETTING_LABELS, settingsOf, WIDGETS } from '../../dashboard/widgets.ts';
	import Dialog from '../Dialog.svelte';

	interface Props {
		open: boolean;
		item: WidgetItem | null;
		title: string;
		onchange: (name: string, value: SettingValue | undefined) => void;
	}
	let { open = $bindable(), item, title, onchange }: Props = $props();

	const specs = $derived(item ? Object.entries(CATALOG.widgets[item.type].settings) : []);
	const current = $derived(item ? settingsOf(item) : {});
	// Keep the settings in a fixed, readable order.
	const ORDER = ['kind', 'metric', 'show', 'range', 'window', 'limit', 'server'];
	const ordered = $derived([...specs].sort((a, b) => ORDER.indexOf(a[0]) - ORDER.indexOf(b[0])));
	const id = `ws-${Math.random().toString(36).slice(2, 8)}`;
	// The usual row counts, plus the current one if it was set some other way.
	const limits = (min = 1, max = 100, cur?: SettingValue) =>
		[...new Set([...LIMIT_CHOICES, ...(typeof cur === 'number' ? [cur] : [])])]
			.filter((n) => n >= min && n <= max)
			.sort((a, b) => a - b);
</script>

<Dialog bind:open title="{title} settings" description={item ? WIDGETS[item.type].description : ''} size="sm">
	{#if item}
		<div class="space-y-4">
			{#each ordered as [name, spec] (name)}
				{@const meta = SETTING_LABELS[name] ?? { label: name }}
				<div>
					<label class="label" for="{id}-{name}">{meta.label}</label>
					{#if spec.type === 'server'}
						<select
							id="{id}-{name}"
							class="select"
							value={item.settings?.server ?? ''}
							onchange={(e) => onchange(name, Number((e.currentTarget as HTMLSelectElement).value) || undefined)}
						>
							<option value="">Follow the page's server filter</option>
							{#each directory.options as o (o.id)}
								<option value={o.id}>{o.name} ({providerLabel(o.provider)})</option>
							{/each}
						</select>
						<p class="help">A fixed server ignores the filter at the top of the page.</p>
					{:else if spec.type === 'int'}
						<select
							id="{id}-{name}"
							class="select"
							value={current[name]}
							onchange={(e) => onchange(name, Number((e.currentTarget as HTMLSelectElement).value))}
						>
							{#each limits(spec.min, spec.max, current[name]) as n (n)}<option value={n}>{n}</option>{/each}
						</select>
					{:else}
						<select
							id="{id}-{name}"
							class="select"
							value={current[name]}
							onchange={(e) => onchange(name, (e.currentTarget as HTMLSelectElement).value)}
						>
							{#each spec.values ?? [] as v (v)}<option value={v}>{meta.options?.[v] ?? v}</option>{/each}
						</select>
					{/if}
				</div>
			{/each}
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-primary" onclick={() => (open = false)}>Done</button>
	{/snippet}
</Dialog>
