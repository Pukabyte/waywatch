<script lang="ts">
	// "Try it" for one operation. GET requests are sent directly; anything
	// else only when the page's "allow changes" switch is on, and then only
	// after a confirmation. Requests use the session cookie and the CSRF
	// header like the rest of the interface; credentials never go into the
	// URL, and secrets in responses are hidden.
	import { getCsrfToken } from '../../api.ts';
	import {
		buildUrl,
		isTextual,
		MAX_SHOWN,
		redactText,
		TryError,
		type ApiOperation
	} from '../../apidocs.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		operation: ApiOperation;
		allowChanges: boolean;
	}
	let { operation, allowChanges }: Props = $props();

	const params = $derived(operation.op.parameters ?? []);
	const pathParams = $derived(params.filter((p) => p.in === 'path'));
	const queryParams = $derived(params.filter((p) => p.in === 'query'));
	const safe = $derived(operation.method === 'GET');
	const hasBody = $derived(Boolean(operation.op.requestBody));
	const uid = $derived(operation.id.replace(/[^a-zA-Z0-9_-]/g, '_'));

	let values = $state<Record<string, string>>({});
	let body = $state('{}');
	let busy = $state(false);
	let confirmOpen = $state(false);
	let error = $state('');
	let result = $state<{ status: number; statusText: string; contentType: string; text: string; truncated: boolean; ms: number } | null>(null);

	function prepare(): { url: string; init: RequestInit } {
		const pv: Record<string, string> = {};
		const qv: Record<string, string> = {};
		for (const p of pathParams) pv[p.name] = values[p.name] ?? '';
		for (const p of queryParams) qv[p.name] = values[p.name] ?? '';
		const url = buildUrl(operation.path, pv, qv);
		const headers: Record<string, string> = { Accept: 'application/json' };
		const init: RequestInit = {
			method: operation.method,
			headers,
			credentials: 'same-origin',
			cache: 'no-store',
			redirect: 'error'
		};
		if (!safe) {
			headers['X-CSRF-Token'] = getCsrfToken();
			if (hasBody) {
				try {
					JSON.parse(body);
				} catch {
					throw new TryError('The request body is not valid JSON.');
				}
				headers['Content-Type'] = 'application/json';
				init.body = body;
			}
		}
		return { url, init };
	}

	function onSubmit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		try {
			prepare();
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
			return;
		}
		if (safe) void send();
		else if (allowChanges) confirmOpen = true;
	}

	async function send() {
		confirmOpen = false;
		error = '';
		let req: { url: string; init: RequestInit };
		try {
			req = prepare();
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
			return;
		}
		busy = true;
		const started = performance.now();
		try {
			const res = await fetch(req.url, req.init);
			const contentType = res.headers.get('Content-Type') ?? '';
			let text: string;
			let truncated = false;
			if (isTextual(contentType)) {
				text = await res.text();
				if (text.length > MAX_SHOWN) {
					text = text.slice(0, MAX_SHOWN);
					truncated = true;
				}
				text = redactText(text);
			} else {
				const size = (await res.arrayBuffer()).byteLength;
				text = `(${size} bytes of ${contentType || 'binary data'}, not shown)`;
			}
			result = {
				status: res.status,
				statusText: res.statusText,
				contentType,
				text,
				truncated,
				ms: Math.round(performance.now() - started)
			};
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
		} finally {
			busy = false;
		}
	}
</script>

<form class="space-y-3 rounded-md border border-line bg-sunken p-3" onsubmit={onSubmit} aria-label="Try {operation.method} {operation.path}">
	<p class="text-xs font-semibold tracking-wide text-muted uppercase">Try it</p>
	{#if params.length}
		<div class="grid gap-2 sm:grid-cols-2">
			{#each params as p (p.in + p.name)}
				<div>
					<label class="label" for="{uid}-{p.in}-{p.name}">
						{p.name}
						<span class="font-normal text-muted">({p.in}{p.required ? ', required' : ''})</span>
					</label>
					<input
						id="{uid}-{p.in}-{p.name}"
						class="input font-mono"
						autocomplete="off"
						spellcheck="false"
						inputmode={p.schema?.type === 'integer' ? 'numeric' : undefined}
						placeholder={p.schema?.type === 'array' ? 'value, value' : (p.schema?.type as string | undefined)}
						bind:value={values[p.name]}
					/>
				</div>
			{/each}
		</div>
	{/if}
	{#if !safe && hasBody}
		<div>
			<label class="label" for="{uid}-body">Request body (JSON)</label>
			<textarea id="{uid}-body" class="input min-h-24 font-mono text-xs" spellcheck="false" bind:value={body}></textarea>
		</div>
	{/if}
	{#if !safe && !allowChanges}
		<p class="help">
			This request changes data. Turn on “Allow requests that change data” at the top of the page to send it.
		</p>
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<button type="submit" class="btn btn-sm {safe ? 'btn-primary' : 'btn-danger'}" disabled={busy || (!safe && !allowChanges)}>
			{busy ? 'Sending…' : `Send ${operation.method}`}
		</button>
		{#if result}
			<button type="button" class="btn btn-ghost btn-sm" onclick={() => (result = null)}>Clear</button>
		{/if}
	</div>
	{#if error}<Notice kind="bad" title={error} />{/if}
	{#if result}
		<div aria-live="polite">
			<p class="text-xs text-muted">
				<span class="badge {result.status < 300 ? 'text-ok' : 'text-bad'}">HTTP {result.status} {result.statusText}</span>
				<span class="ml-1">{result.ms} ms</span>
				{#if result.contentType}<span class="ml-1 font-mono">{result.contentType}</span>{/if}
			</p>
			<!-- A scrolling region must be reachable by keyboard to scroll it. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<div class="mt-1 max-h-96 overflow-auto rounded bg-surface p-2" role="region" aria-label="Response body" tabindex="0">
				<pre class="font-mono text-xs break-all whitespace-pre-wrap text-fg">{result.text}</pre>
			</div>
			{#if result.truncated}<p class="help">Only the first {MAX_SHOWN.toLocaleString()} characters are shown.</p>{/if}
			<p class="help">Secrets such as tokens and passwords are hidden in this view.</p>
		</div>
	{/if}
</form>

<Dialog bind:open={confirmOpen} title="Send this request?" size="sm">
	<p class="text-sm text-muted">
		<span class="font-mono text-fg">{operation.method} {operation.path}</span> runs with your account and can
		change or delete data on this Waywatch server. It is the same as doing it in the interface.
	</p>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (confirmOpen = false)} data-autofocus>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={send}>Send {operation.method}</button>
	{/snippet}
</Dialog>
