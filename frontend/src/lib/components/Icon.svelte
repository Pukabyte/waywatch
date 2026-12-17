<script lang="ts" module>
	// Hand-drawn 24×24 stroke icons. Each entry is a list of SVG path strings.
	const ICONS = {
		overview: ['M4 4h7v7H4z', 'M13 4h7v4h-7z', 'M13 10h7v10h-7z', 'M4 13h7v7H4z'],
		activity: ['M3 12h4l2.5-6 5 12L17 12h4'],
		history: ['M3.5 12a8.5 8.5 0 1 0 2.6-6.1', 'M3 4v4.5h4.5', 'M12 8v4.5l3 2'],
		analytics: ['M4 20V10', 'M10 20V4', 'M16 20v-7', 'M21 20H3'],
		users: [
			'M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z',
			'M2.5 20c.6-3.6 3.2-5.5 6.5-5.5s5.9 1.9 6.5 5.5',
			'M16 4.3a3.5 3.5 0 0 1 0 6.4',
			'M18 14.8c2 .7 3.2 2.4 3.5 5.2'
		],
		user: ['M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8z', 'M4 20.5c.8-4 3.9-6 8-6s7.2 2 8 6'],
		libraries: ['M4 5h4v15H4z', 'M10 5h4v15h-4z', 'm16 5.6 3.8-1 3 14.6-3.8.8z'],
		devices: [
			'M3 5h13v9H3z',
			'M7 18h5',
			'M9.5 14v4',
			'M18 9h3.5v11H18z'
		],
		servers: [
			'M4 4h16v6H4z',
			'M4 14h16v6H4z',
			'M7.5 7h.01',
			'M7.5 17h.01',
			'M11 7h5',
			'M11 17h5'
		],
		settings: [
			'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z',
			'M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z'
		],
		menu: ['M4 6h16', 'M4 12h16', 'M4 18h16'],
		close: ['M6 6l12 12', 'M18 6 6 18'],
		'chevron-left': ['m15 18-6-6 6-6'],
		'chevron-right': ['m9 18 6-6-6-6'],
		'chevron-down': ['m6 9 6 6 6-6'],
		'chevron-up': ['m6 15 6-6 6 6'],
		'panel-left': ['M4 4h16v16H4z', 'M9.5 4v16'],
		search: ['M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14z', 'm20 20-3.6-3.6'],
		play: ['M7 4.5v15l12-7.5z'],
		pause: ['M7 5h3.5v14H7z', 'M13.5 5H17v14h-3.5z'],
		stop: ['M6 6h12v12H6z'],
		message: ['M4 5h16v11H9l-5 4z'],
		external: ['M14 4h6v6', 'M20 4l-9 9', 'M18 14v6H4V6h6'],
		download: ['M12 4v11', 'm7 10 5 5 5-5', 'M4 20h16'],
		trash: ['M4 7h16', 'M9 7V4h6v3', 'M6 7l1 13h10l1-13', 'M10 11v6', 'M14 11v6'],
		edit: ['M4 20h4L19 9l-4-4L4 16z', 'm13.5 6.5 4 4'],
		refresh: ['M20 11a8 8 0 0 0-14.3-4.9L4 8', 'M4 4v4h4', 'M4 13a8 8 0 0 0 14.3 4.9L20 16', 'M20 20v-4h-4'],
		plus: ['M12 5v14', 'M5 12h14'],
		check: ['m5 12.5 4.5 4.5L19 7.5'],
		'check-circle': ['M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z', 'm8 12.3 2.8 2.7L16 9.5'],
		'x-circle': ['M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z', 'm9 9 6 6', 'm15 9-6 6'],
		alert: ['M12 3.5 2.5 20h19z', 'M12 10v4.5', 'M12 17.5h.01'],
		info: ['M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z', 'M12 11v5.5', 'M12 7.5h.01'],
		help: [
			'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z',
			'M9.5 9.3a2.6 2.6 0 0 1 5 .9c0 1.7-2.5 2.3-2.5 3.8',
			'M12 17h.01'
		],
		lock: ['M5 11h14v10H5z', 'M8 11V7.5a4 4 0 0 1 8 0V11'],
		eye: [
			'M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12z',
			'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z'
		],
		'eye-off': [
			'M10.6 5.6A9.7 9.7 0 0 1 12 5.5c6 0 9.5 6.5 9.5 6.5a16 16 0 0 1-2.3 3.1',
			'M6.6 6.6C4 8.2 2.5 12 2.5 12s3.5 6.5 9.5 6.5c1.9 0 3.5-.6 4.9-1.5',
			'M9.9 9.9a3 3 0 0 0 4.2 4.2',
			'M3 3l18 18'
		],
		power: ['M12 3v8', 'M6.4 6.9a7.5 7.5 0 1 0 11.2 0'],
		logout: ['M15 4h4v16h-4', 'M10 8l-4 4 4 4', 'M6 12h10'],
		copy: ['M8 8h12v12H8z', 'M16 8V4H4v12h4'],
		filter: ['M3 5h18l-7 8.5V20l-4-2v-4.5z'],
		film: ['M4 4h16v16H4z', 'M8 4v16', 'M16 4v16', 'M4 8h4', 'M4 12h4', 'M4 16h4', 'M16 8h4', 'M16 12h4', 'M16 16h4'],
		tv: ['M3 7h18v12H3z', 'm8 3 4 4 4-4'],
		music: ['M9 18V5l11-2v13', 'M6 21a3 3 0 1 0 0-6 3 3 0 0 0 0 6z', 'M17 19a3 3 0 1 0 0-6 3 3 0 0 0 0 6z'],
		cpu: ['M6 6h12v12H6z', 'M9.5 9.5h5v5h-5z', 'M9 2v4', 'M15 2v4', 'M9 18v4', 'M15 18v4', 'M2 9h4', 'M2 15h4', 'M18 9h4', 'M18 15h4'],
		globe: [
			'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z',
			'M3 12h18',
			'M12 3c2.5 2.6 3.7 5.6 3.7 9s-1.2 6.4-3.7 9c-2.5-2.6-3.7-5.6-3.7-9S9.5 5.6 12 3z'
		],
		home: ['M3.5 11 12 4l8.5 7', 'M6 9.5V20h12V9.5'],
		subtitles: ['M3 5h18v14H3z', 'M7 13h4', 'M13 13h4', 'M7 16h7'],
		sun: [
			'M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8z',
			'M12 2v2',
			'M12 20v2',
			'm4.9 4.9 1.4 1.4',
			'm17.7 17.7 1.4 1.4',
			'M2 12h2',
			'M20 12h2',
			'm4.9 19.1 1.4-1.4',
			'm17.7 6.3 1.4-1.4'
		],
		moon: ['M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z'],
		monitor: ['M3 4h18v12H3z', 'M8 20h8', 'M12 16v4'],
		key: ['M8 15a4 4 0 1 0 0-8 4 4 0 0 0 0 8z', 'M11.5 11H21', 'M18 11v3', 'M15 11v2'],
		shield: ['M12 3 4.5 6v6c0 4.5 3.2 7.8 7.5 9 4.3-1.2 7.5-4.5 7.5-9V6z'],
		zap: ['M13 2 4 14h7l-1 8 9-12h-7z'],
		bell: ['M6 16V11a6 6 0 0 1 12 0v5l1.5 2h-15z', 'M10 20.5a2.2 2.2 0 0 0 4 0'],
		send: ['M21 3 10 14', 'M21 3l-6.5 18-4.5-7-7-4.5z'],
		inbox: ['M3 13h5l1.5 3h5l1.5-3h5', 'M5.5 5h13L21 13v6H3v-6z'],
		signal: ['M2 20h.01', 'M7 20v-4', 'M12 20v-8', 'M17 20V8', 'M22 4v16'],
		'arrow-right': ['M5 12h14', 'm13 6 6 6-6 6'],
		'arrow-up': ['M12 19V5', 'm6 11 6-6 6 6'],
		'arrow-down': ['M12 5v14', 'm18 13-6 6-6-6'],
		table: ['M3 5h18v14H3z', 'M3 10h18', 'M3 15h18', 'M9 5v14'],
		chart: ['M4 19V5', 'M4 19h16', 'm7 14 4-4 3 3 5-6'],
		report: ['M6 3h9l4 4v14H6z', 'M14 3v5h5', 'M9 12h7', 'M9 16h7'],
		calendar: ['M4 6h16v14H4z', 'M4 10h16', 'M8 3v4', 'M16 3v4'],
		grip: ['M9 6h.01', 'M15 6h.01', 'M9 12h.01', 'M15 12h.01', 'M9 18h.01', 'M15 18h.01'],
		layout: ['M4 4h16v16H4z', 'M4 10h16', 'M11 10v10'],
		dot: ['M12 13a1 1 0 1 0 0-2 1 1 0 0 0 0 2z'],
		wifi: ['M5 12.5a10 10 0 0 1 14 0', 'M8.5 16a5 5 0 0 1 7 0', 'M12 19.5h.01', 'M1.5 9a15 15 0 0 1 21 0'],
		link: ['M10 14a4.5 4.5 0 0 0 6.4 0l3-3a4.5 4.5 0 0 0-6.4-6.4l-1.2 1.2', 'M14 10a4.5 4.5 0 0 0-6.4 0l-3 3a4.5 4.5 0 0 0 6.4 6.4l1.2-1.2'],
		pulse: ['M3 12h3.5l2-5 3.5 10 2.5-7 1.5 2H21'],
		flag: ['M5 21V4', 'M5 4h11l-2 4 2 4H5'],
		'wifi-off': ['M3 3l18 18', 'M8.5 16a5 5 0 0 1 7 0', 'M12 19.5h.01', 'M5 12.5a10 10 0 0 1 4.2-2.5', 'M14.8 10a10 10 0 0 1 4.2 2.5', 'M1.5 9a15 15 0 0 1 5-3.2', 'M11 5a15 15 0 0 1 11.5 4']
	} as const;

	export type IconName = keyof typeof ICONS;
</script>

<script lang="ts">
	interface Props {
		name: IconName;
		size?: number;
		class?: string;
		/** Accessible label; omit for decorative icons. */
		label?: string;
		strokeWidth?: number;
	}
	let { name, size = 16, class: cls = '', label, strokeWidth = 1.75 }: Props = $props();
</script>

<svg
	xmlns="http://www.w3.org/2000/svg"
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width={strokeWidth}
	stroke-linecap="round"
	stroke-linejoin="round"
	class="shrink-0 {cls}"
	aria-hidden={label ? undefined : 'true'}
	role={label ? 'img' : undefined}
	aria-label={label}
	focusable="false"
>
	{#each ICONS[name] as d, i (i)}
		<path {d} />
	{/each}
</svg>
