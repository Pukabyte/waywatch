<script lang="ts">
	import { applyPrefs, prefs, type Accent, type Density, type ThemePref } from '../../prefs.svelte.ts';
	import Icon, { type IconName } from '../Icon.svelte';
	import InstallApp from './InstallApp.svelte';
	import Section from './Section.svelte';

	const THEMES: { value: ThemePref; label: string; icon: IconName }[] = [
		{ value: 'dark', label: 'Dark', icon: 'moon' },
		{ value: 'light', label: 'Light', icon: 'sun' },
		{ value: 'system', label: 'System', icon: 'monitor' }
	];
	// Swatch colors are the dark-theme accent steps from app.css.
	const ACCENTS: { value: Accent; label: string; color: string }[] = [
		{ value: 'cyan', label: 'Cyan', color: '#22c7ee' },
		{ value: 'blue', label: 'Blue', color: '#5b9df5' },
		{ value: 'violet', label: 'Violet', color: '#9d8cf6' },
		{ value: 'amber', label: 'Amber', color: '#eaa93c' },
		{ value: 'rose', label: 'Rose', color: '#ef7d9a' }
	];
	const DENSITIES: { value: Density; label: string; help: string }[] = [
		{ value: 'comfortable', label: 'Comfortable', help: 'More breathing room.' },
		{ value: 'compact', label: 'Compact', help: 'More rows on screen.' }
	];

	function set<K extends keyof typeof prefs>(key: K, value: (typeof prefs)[K]) {
		prefs[key] = value;
		applyPrefs();
	}

	const option =
		'flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent';
	const on = 'border-accent bg-accent-soft text-fg';
	const off = 'border-line-strong text-muted hover:bg-hover';
</script>

<Section title="Appearance" description="Stored in this browser only; other devices keep their own settings.">
	<div class="space-y-6">
		<fieldset>
			<legend class="label">Theme</legend>
			<div class="flex flex-wrap gap-2">
				{#each THEMES as t (t.value)}
					<label class="{option} {prefs.theme === t.value ? on : off}">
						<input
							type="radio"
							name="ww-theme"
							class="sr-only"
							value={t.value}
							checked={prefs.theme === t.value}
							onchange={() => set('theme', t.value)}
						/>
						<Icon name={t.icon} size={15} />
						{t.label}{#if t.value === 'dark'}<span class="text-xs text-muted">(default)</span>{/if}
					</label>
				{/each}
			</div>
		</fieldset>

		<fieldset>
			<legend class="label">Accent color</legend>
			<div class="flex flex-wrap gap-2">
				{#each ACCENTS as a (a.value)}
					<label class="{option} {prefs.accent === a.value ? on : off}">
						<input
							type="radio"
							name="ww-accent"
							class="sr-only"
							value={a.value}
							checked={prefs.accent === a.value}
							onchange={() => set('accent', a.value)}
						/>
						<span class="size-3.5 rounded-full" style="background: {a.color}" aria-hidden="true"></span>
						{a.label}
						{#if prefs.accent === a.value}<Icon name="check" size={14} />{/if}
					</label>
				{/each}
			</div>
		</fieldset>

		<fieldset>
			<legend class="label">Density</legend>
			<div class="flex flex-wrap gap-2">
				{#each DENSITIES as d (d.value)}
					<label class="{option} {prefs.density === d.value ? on : off}">
						<input
							type="radio"
							name="ww-density"
							class="sr-only"
							value={d.value}
							checked={prefs.density === d.value}
							onchange={() => set('density', d.value)}
						/>
						<span>
							<span class="block text-fg">{d.label}</span>
							<span class="block text-xs text-muted">{d.help}</span>
						</span>
					</label>
				{/each}
			</div>
		</fieldset>

		<div>
			<label class="flex items-start gap-2 text-sm">
				<input
					type="checkbox"
					class="checkbox mt-0.5"
					checked={prefs.reducedMotion}
					onchange={(e) => set('reducedMotion', (e.currentTarget as HTMLInputElement).checked)}
				/>
				<span>
					<span class="font-medium text-fg">Reduce motion</span>
					<span class="block text-muted">
						Turns off animations and transitions. Your system’s reduced-motion setting is always respected.
					</span>
				</span>
			</label>
		</div>

		<InstallApp />
	</div>
</Section>
