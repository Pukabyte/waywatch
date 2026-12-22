import { expect, it } from 'vitest';
import { overviewGreeting } from './greeting.ts';

it('greets by time of day and counts streams', () => {
	expect(overviewGreeting(8, 'sam', 0)).toBe('Good morning, sam. Nothing is playing right now.');
	expect(overviewGreeting(13, 'sam', 1)).toBe('Good afternoon, sam. One stream is running right now.');
	expect(overviewGreeting(18, 'sam', 5)).toBe('Good evening, sam. 5 streams are running right now.');
	expect(overviewGreeting(2, '', null)).toBe('Good evening.');
});
