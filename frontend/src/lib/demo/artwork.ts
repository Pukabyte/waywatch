// Real posters for the demo build (see docs/development.md for credits). This
// module is only resolved when building the demo: the normal build aliases
// $demoart to artwork.stub.ts, so the images never reach it.
export const art: Record<string, string> = import.meta.glob<string>('./posters/*.jpg', {
	eager: true,
	query: '?url',
	import: 'default'
});
