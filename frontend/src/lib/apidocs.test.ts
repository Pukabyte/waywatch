import { describe, expect, it } from 'vitest';
import { buildUrl, canUse, groupByTag, matches, redact, redactText, REDACTED, TryError, typeLabel, type OpenApiDoc } from './apidocs.ts';
import type { Principal } from './types.ts';

const doc: OpenApiDoc = {
	info: { title: 'Waywatch API', version: 'test' },
	paths: {
		'/api/v1/servers/{id}': {
			get: { summary: 'Get a server', tags: ['Servers'], 'x-access': 'permissions', 'x-permissions': ['servers.view'] },
			delete: { summary: 'Delete a server', tags: ['Servers'], 'x-access': 'permissions', 'x-permissions': ['servers.manage'] }
		},
		'/api/v1/audit': { get: { summary: 'Audit log', tags: ['Accounts'], 'x-access': 'permissions', 'x-permissions': ['audit.view'], 'x-global': true } },
		'/api/v1/stream': { get: { summary: 'Events', tags: ['Live'], 'x-access': 'any-permission', 'x-permissions-any': ['activity.view', 'notifications.view'] } },
		'/api/v1/auth/me': { get: { summary: 'Me', tags: ['Auth'], 'x-access': 'account' } },
		'/api/v1/agent/report': { post: { summary: 'Agent report', tags: ['Agent'], 'x-access': 'agent' } }
	}
};

function principal(permissions: string[], scope: number[] | null = null): Principal {
	return { id: 1, username: 'u', role: 'r', permissions: permissions as Principal['permissions'], server_scope: scope, via_token: false, mfa_pending: false };
}

describe('groupByTag', () => {
	it('groups by tag, sorted, with methods in a stable order', () => {
		const tags = groupByTag(doc);
		expect(tags.map((t) => t.name)).toEqual(['Accounts', 'Agent', 'Auth', 'Live', 'Servers']);
		expect(tags[4].operations.map((o) => o.method)).toEqual(['GET', 'DELETE']);
	});
});

describe('canUse', () => {
	const ops = Object.fromEntries(groupByTag(doc).flatMap((t) => t.operations).map((o) => [`${o.method} ${o.path}`, o.op]));
	it('requires every listed permission', () => {
		const viewer = principal(['servers.view']);
		expect(canUse(ops['GET /api/v1/servers/{id}'], viewer)).toBe(true);
		expect(canUse(ops['DELETE /api/v1/servers/{id}'], viewer)).toBe(false);
		expect(canUse(ops['DELETE /api/v1/servers/{id}'], principal(['*']))).toBe(true);
	});
	it('refuses global routes to scoped accounts even with the permission', () => {
		expect(canUse(ops['GET /api/v1/audit'], principal(['audit.view']))).toBe(true);
		expect(canUse(ops['GET /api/v1/audit'], principal(['*'], [3]))).toBe(false);
	});
	it('accepts any one of alternative permissions', () => {
		expect(canUse(ops['GET /api/v1/stream'], principal(['notifications.view']))).toBe(true);
		expect(canUse(ops['GET /api/v1/stream'], principal(['stats.view']))).toBe(false);
	});
	it('never offers agent endpoints and nothing without a full sign-in', () => {
		expect(canUse(ops['POST /api/v1/agent/report'], principal(['*']))).toBe(false);
		expect(canUse(ops['GET /api/v1/auth/me'], principal([]))).toBe(true);
		expect(canUse(ops['GET /api/v1/auth/me'], { ...principal(['*']), mfa_pending: true })).toBe(false);
		expect(canUse(ops['GET /api/v1/auth/me'], null)).toBe(false);
	});
});

describe('matches', () => {
	const [servers] = groupByTag(doc).filter((t) => t.name === 'Servers');
	it('searches path, summary and permissions, all words', () => {
		expect(matches(servers.operations[0], 'servers.view')).toBe(true);
		expect(matches(servers.operations[0], 'get server')).toBe(true);
		expect(matches(servers.operations[0], 'delete')).toBe(false);
		expect(matches(servers.operations[0], '  ')).toBe(true);
	});
});

describe('redact', () => {
	it('hides secret keys and credential-looking strings anywhere', () => {
		const out = redact({
			token: 'abc',
			csrf_token: 'def',
			note: 'Copy this token now.',
			items: [{ name: 'x', api_key: 'k', prefix: 'wwt_abc' }],
			msg: 'use wwe_ABCDEFGHIJKLMNOP now',
			enabled: true,
			has_token: false,
			count: 3
		}) as Record<string, unknown>;
		expect(out.token).toBe(REDACTED);
		expect(out.csrf_token).toBe(REDACTED);
		expect(out.note).toBe('Copy this token now.');
		expect((out.items as Record<string, unknown>[])[0]).toEqual({ name: 'x', api_key: REDACTED, prefix: 'wwt_abc' });
		expect(out.msg).toBe(REDACTED);
		expect(out.enabled).toBe(true);
		expect(out.count).toBe(3);
	});
	it('redacts non-JSON text by pattern', () => {
		expect(redactText('a,wwa_0123456789abcdef,b')).toBe(`a,${REDACTED},b`);
		expect(redactText('{"token":"x"}')).toContain(REDACTED);
	});
});

describe('buildUrl', () => {
	it('fills path parameters and skips empty query values', () => {
		expect(buildUrl('/api/v1/servers/{id}', { id: '4' }, { a: '', limit: '10' })).toBe('/api/v1/servers/4?limit=10');
		expect(buildUrl('/api/v1/images/{server}/{item}', { server: '1', item: 'a/b c' }, {})).toBe('/api/v1/images/1/a%2Fb%20c');
	});
	it('requires path parameters', () => {
		expect(() => buildUrl('/api/v1/servers/{id}', { id: ' ' }, {})).toThrow(TryError);
	});
	it('never puts credentials into a URL', () => {
		expect(() => buildUrl('/x', {}, { q: 'wwt_AAAAAAAAAAAAAAAA' })).toThrow(/credentials/);
		expect(() => buildUrl('/x', {}, { token: 'abc' })).toThrow(/credentials/);
		expect(() => buildUrl('/x/{id}', { id: 'wwa_AAAAAAAAAAAAAAAA' }, {})).toThrow(/credentials/);
	});
});

describe('typeLabel', () => {
	it('labels arrays, refs, maps and nullable values', () => {
		expect(typeLabel({ type: 'array', items: { $ref: '#/components/schemas/servers.Server' } })).toBe('servers.Server[]');
		expect(typeLabel({ type: 'object', additionalProperties: { type: 'integer' } })).toBe('map of integer');
		expect(typeLabel({ anyOf: [{ $ref: '#/components/schemas/x.Y' }, { type: 'null' }] })).toBe('x.Y | null');
		expect(typeLabel({ type: ['integer', 'null'] })).toBe('integer | null');
		expect(typeLabel(undefined)).toBe('any');
	});
});
