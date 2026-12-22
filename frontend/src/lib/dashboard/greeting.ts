/** The line under the Overview title. `streams` is null while it is unknown. */
export function overviewGreeting(hour: number, name: string, streams: number | null): string {
	const time = hour < 5 || hour >= 18 ? 'evening' : hour < 12 ? 'morning' : 'afternoon';
	const hello = `Good ${time}${name ? `, ${name}` : ''}.`;
	if (streams === null) return hello;
	if (streams === 0) return `${hello} Nothing is playing right now.`;
	return `${hello} ${streams === 1 ? 'One stream is' : `${streams} streams are`} running right now.`;
}
