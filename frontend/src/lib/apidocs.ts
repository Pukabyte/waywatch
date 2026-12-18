// API reference: reads the server's OpenAPI document (/api/v1/openapi.json),
// groups operations by tag, decides which ones the signed-in account can
// use, builds request URLs for "Try it" and hides secrets in responses.
// Everything shown comes from the document; nothing is hard-coded per
// endpoint.

import type { Principal } from './types.ts';

export type JsonSchema = {
	type?: string | string[];
	$ref?: string;
	properties?: Record<string, JsonSchema>;
	additionalProperties?: JsonSchema | boolean;
	items?: JsonSchema;
	enum?: unknown[];
	anyOf?: JsonSchema[];
	description?: string;
	format?: string;
	contentEncoding?: string;
};

export interface ApiParameter {
	name: string;
	in: 'path' | 'query';
	required?: boolean;
	description?: string;
	schema?: JsonSchema;
}

export interface ApiMedia {
	schema?: JsonSchema;
}

export interface ApiOperationObject {
	summary?: string;
	description?: string;
	tags?: string[];
	operationId?: string;
	parameters?: ApiParameter[];
	requestBody?: { description?: string; content?: Record<string, ApiMedia> };
	responses?: Record<string, { description?: string; content?: Record<string, ApiMedia> }>;
	'x-access'?: Access;
	'x-permissions'?: string[];
	'x-permissions-any'?: string[];
	'x-global'?: boolean;
}

export interface OpenApiDoc {
	info: { title: string; version: string; description?: string };
	paths: Record<string, Record<string, ApiOperationObject>>;
	components?: { schemas?: Record<string, JsonSchema> };
}

/** Who may call an operation (x-access in the document). */
export type Access = 'public' | 'agent' | 'account' | 'permissions' | 'any-permission';

export interface ApiOperation {
	id: string;
	method: string;
	path: string;
	tag: string;
	op: ApiOperationObject;
}

export interface ApiTag {
	name: string;
	operations: ApiOperation[];
}

const METHOD_ORDER = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE'];

/** All operations of the document, grouped by tag (tags and paths sorted). */
export function groupByTag(doc: OpenApiDoc): ApiTag[] {
	const tags = new Map<string, ApiOperation[]>();
	for (const [path, item] of Object.entries(doc.paths ?? {})) {
		for (const [m, op] of Object.entries(item)) {
			const method = m.toUpperCase();
			const tag = op.tags?.[0] ?? 'Other';
			const list = tags.get(tag) ?? [];
			list.push({ id: op.operationId ?? `${m}${path}`, method, path, tag, op });
			tags.set(tag, list);
		}
	}
	return [...tags.entries()]
		.sort(([a], [b]) => a.localeCompare(b))
		.map(([name, operations]) => ({
			name,
			operations: operations.sort(
				(a, b) => a.path.localeCompare(b.path) || METHOD_ORDER.indexOf(a.method) - METHOD_ORDER.indexOf(b.method)
			)
		}));
}

/** Permissions whose routes act on every server; refused to scoped accounts. */
const GLOBAL_PERMISSIONS = ['accounts.manage', 'audit.view', 'settings.manage'];

function holds(p: Principal, perm: string): boolean {
	if (p.server_scope && GLOBAL_PERMISSIONS.includes(perm)) return false;
	return p.permissions.includes('*') || (p.permissions as string[]).includes(perm);
}

/**
 * Whether the account can call an operation. Agent endpoints need an agent
 * credential, so no account can. The server enforces all of this; the
 * reference only hides what would be refused.
 */
export function canUse(op: ApiOperationObject, p: Principal | null): boolean {
	if (!p || p.mfa_pending) return false;
	switch (op['x-access']) {
		case 'agent':
			return false;
		case 'public':
		case 'account':
			return true;
		case 'any-permission':
			return (op['x-permissions-any'] ?? []).some((perm) => holds(p, perm));
		case 'permissions':
			if (op['x-global'] && p.server_scope) return false;
			return (op['x-permissions'] ?? []).every((perm) => holds(p, perm));
		default:
			// Unknown or missing classification: only show what is plainly open.
			return !(op['x-permissions']?.length);
	}
}

/** Text search over method, path, summary, tag and permissions. */
export function matches(o: ApiOperation, query: string): boolean {
	const q = query.trim().toLowerCase();
	if (!q) return true;
	const hay = [
		o.method,
		o.path,
		o.tag,
		o.op.summary ?? '',
		...(o.op['x-permissions'] ?? []),
		...(o.op['x-permissions-any'] ?? [])
	]
		.join(' ')
		.toLowerCase();
	return q.split(/\s+/).every((w) => hay.includes(w));
}

/** Resolves a local $ref ("#/components/schemas/x") against the document. */
export function resolveRef(doc: OpenApiDoc, ref: string): JsonSchema | undefined {
	const prefix = '#/components/schemas/';
	if (!ref.startsWith(prefix)) return undefined;
	return doc.components?.schemas?.[ref.slice(prefix.length)];
}

/** Short type label of a schema: "string", "integer[]", "servers.Server". */
export function typeLabel(s: JsonSchema | undefined): string {
	if (!s) return 'any';
	if (s.$ref) return s.$ref.split('/').pop() ?? 'object';
	if (s.anyOf) {
		const parts = s.anyOf.map(typeLabel).filter((t) => t !== 'null');
		return parts.join(' | ') + (s.anyOf.length > parts.length ? ' | null' : '');
	}
	const t = Array.isArray(s.type) ? s.type.join(' | ') : s.type;
	if (t === 'array') return `${typeLabel(s.items)}[]`;
	if (t === 'object' && s.additionalProperties && typeof s.additionalProperties === 'object' && !s.properties) {
		return `map of ${typeLabel(s.additionalProperties)}`;
	}
	return t ?? 'any';
}

/** Values that are credentials by their prefix (API tokens, agent credentials, enrollment tokens). */
const SECRET_VALUE = /\bww[tae]_[A-Za-z0-9_-]{8,}/;
/** Keys whose values are secrets wherever they appear. */
const SECRET_KEY =
	/^(token|secret|password|passphrase|api_key|apikey|key|credential|csrf_token|recovery_codes|otpauth_url|private_key|auth|authorization|webhook_url|url_with_token)$|(_token|_secret|_password|_key)$/i;

export const REDACTED = '[hidden]';

/**
 * Replaces secrets in a decoded JSON value: values of secret-looking keys,
 * and any string that contains a Waywatch credential. The reference is for
 * reading the API, not for collecting credentials; create tokens under
 * Settings.
 */
export function redact(v: unknown, depth = 0): unknown {
	if (depth > 64) return REDACTED;
	if (typeof v === 'string') return SECRET_VALUE.test(v) ? REDACTED : v;
	if (Array.isArray(v)) return v.map((x) => redact(x, depth + 1));
	if (v && typeof v === 'object') {
		const out: Record<string, unknown> = {};
		for (const [k, x] of Object.entries(v as Record<string, unknown>)) {
			if (SECRET_KEY.test(k) && x !== null && x !== '' && typeof x !== 'boolean' && typeof x !== 'number') {
				out[k] = REDACTED;
			} else {
				out[k] = redact(x, depth + 1);
			}
		}
		return out;
	}
	return v;
}

/** Redacts a response body that may or may not be JSON. */
export function redactText(text: string): string {
	try {
		return JSON.stringify(redact(JSON.parse(text)), null, 2);
	} catch {
		return text.replace(new RegExp(SECRET_VALUE.source, 'g'), REDACTED);
	}
}

export class TryError extends Error {}

/**
 * Builds the request URL from path and query values. Credentials never go
 * into a URL: values that look like one are refused, and so are parameters
 * named like secrets.
 */
export function buildUrl(
	path: string,
	pathValues: Record<string, string>,
	queryValues: Record<string, string>
): string {
	const check = (name: string, value: string) => {
		if (SECRET_VALUE.test(value) || /token|secret|password|credential/i.test(name)) {
			throw new TryError(`Do not put credentials in a URL (${name}).`);
		}
	};
	const url = path.replace(/\{([a-z_]+)\}/g, (_m, name: string) => {
		const v = (pathValues[name] ?? '').trim();
		if (!v) throw new TryError(`Fill in the path parameter ${name}.`);
		check(name, v);
		return encodeURIComponent(v);
	});
	const sp = new URLSearchParams();
	for (const [name, raw] of Object.entries(queryValues)) {
		const v = raw.trim();
		if (!v) continue;
		check(name, v);
		sp.append(name, v);
	}
	const qs = sp.toString();
	return qs ? `${url}?${qs}` : url;
}

/** Content types the reference shows as text after a request. */
export function isTextual(contentType: string | null): boolean {
	if (!contentType) return true;
	return /json|text\/|csv|xml/i.test(contentType);
}

/** At most this many characters of a response are displayed. */
export const MAX_SHOWN = 200_000;
