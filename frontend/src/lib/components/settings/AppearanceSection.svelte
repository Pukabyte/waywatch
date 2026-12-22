<script lang="ts">
	import { applyPrefs, prefs, theme, type Accent, type Density, type ThemePref } from '../../prefs.svelte.ts';
	import { THEMES, type Scheme, type ThemeId } from '../../themes.ts';
	import Icon, { type IconName } from '../Icon.svelte';
	import InstallApp from './InstallApp.svelte';
	import Section from './Section.svelte';

	const MODES: { value: ThemePref; label: string; icon: IconName }[] = [
		{ value: 'dark', label: 'Dark', icon: 'moon' },
		{ value: 'light', label: 'Light', icon: 'sun' },
		{ value: 'system', label: 'Match system', icon: 'monitor' }
	];
	const schemes = $derived<Scheme[]>(prefs.theme === 'system' ? ['dark', 'light'] : [prefs.theme]);
	// Swatch colors are the dark-theme accent steps from app.css.
	const ACCENTS: { value: Accent; label: string; color: string }[] = [
		{ value: 'theme', label: 'From theme', color: '' },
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

	/** A theme is a whole look, so choosing one also returns to its own accent. */
	function choose(scheme: Scheme, id: ThemeId) {
		prefs.accent = 'theme';
		set(scheme === 'dark' ? 'darkTheme' : 'lightTheme', id);
	}

	const option =
		'flex cursor-pointer items-center gap-2 rounded-md border px-3 py-2 text-sm transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent';
	const on = 'border-accent bg-accent-soft text-fg';
	const off = 'border-line-strong text-muted hover:bg-hover';
</script>

<Section title="Appearance" description="Stored in this browser only; other devices keep their own settings.">
	<div class="space-y-6">
		<fieldset>
			<legend class="label">Mode</legend>
			<div class="flex flex-wrap gap-2">
				{#each MODES as t (t.value)}
					<label class="{option} {prefs.theme === t.value ? on : off}">
						<input
							type="radio"
							name="ww-mode"
							class="sr-only"
							value={t.value}
							checked={prefs.theme === t.value}
							onchange={() => set('theme', t.value)}
						/>
						<Icon name={t.icon} size={15} />
						{t.label}
					</label>
				{/each}
			</div>
		</fieldset>

		{#each schemes as scheme (scheme)}
			{@const chosen = scheme === 'dark' ? prefs.darkTheme : prefs.lightTheme}
			<fieldset>
				<legend class="label">
					{schemes.length > 1 ? (scheme === 'dark' ? 'Theme when dark' : 'Theme when light') : 'Theme'}
				</legend>
				<div class="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-4">
					{#each THEMES.filter((t) => t.scheme === scheme) as t (t.id)}
						<label
							class="group cursor-pointer overflow-hidden rounded-xl border transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-accent {chosen ===
							t.id
								? 'border-accent ring-1 ring-accent'
								: 'border-line-strong hover:border-subtle'}"
						>
							<input
								type="radio"
								name="ww-theme-{scheme}"
								class="sr-only"
								value={t.id}
								checked={chosen === t.id}
								onchange={() => choose(scheme, t.id)}
							/>
							<!-- Drawn with the theme's own colours: data-palette scopes them to this element. -->
							<span
								data-palette={t.id}
								aria-hidden="true"
								class="theme-preview flex h-24 gap-2 border-b border-line p-2.5"
								style:--ww-glow={scheme === 'dark' ? '30%' : '22%'}
							>
								<span class="flex w-6 shrink-0 flex-col items-center gap-1.5 rounded-md border border-line bg-surface py-2">
									<span class="size-2.5 rounded-full bg-accent"></span>
									<span class="h-1 w-3 rounded-full bg-subtle"></span>
									<span class="h-1 w-3 rounded-full bg-subtle"></span>
								</span>
								<span class="flex min-w-0 flex-1 flex-col gap-1.5">
									<span class="h-1.5 w-3/5 rounded-full bg-fg"></span>
									<span class="flex flex-1 flex-col justify-end gap-1.5 rounded-md border border-line bg-surface p-2">
										<span class="h-1 w-4/5 rounded-full bg-muted"></span>
										<span class="h-1 w-1/2 rounded-full bg-subtle"></span>
										<span class="h-1.5 overflow-hidden rounded-full bg-hover">
											<span class="block h-full w-3/5 rounded-full bg-accent"></span>
										</span>
									</span>
								</span>
							</span>
							<span class="flex items-center gap-2 px-3 py-2">
								<span class="min-w-0 flex-1">
									<span class="block text-sm font-medium text-fg">{t.label}</span>
									<span class="block text-xs text-muted">{t.description}</span>
								</span>
								{#if chosen === t.id}<Icon name="check" size={16} class="shrink-0 text-accent" />{/if}
							</span>
						</label>
					{/each}
				</div>
			</fieldset>
		{/each}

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
						<span class="size-3.5 rounded-full" data-palette={a.value === 'theme' ? theme.palette : undefined}
							style="background: {a.color || 'var(--ww-accent)'}" aria-hidden="true"></span>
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

<style>
	.theme-preview {
		background:
			radial-gradient(9rem 6rem at 10% 0%, color-mix(in srgb, var(--ww-glow-a) var(--ww-glow), transparent), transparent 75%),
			radial-gradient(9rem 6rem at 100% 10%, color-mix(in srgb, var(--ww-glow-b) var(--ww-glow), transparent), transparent 75%),
			var(--ww-canvas);
	}
</style>
