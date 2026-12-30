<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { canUse, groupByTag, matches, type ApiOperation, type OpenApiDoc } from '#lib/apidocs.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import SchemaView from '#lib/components/apidocs/SchemaView.svelte';
	import TryIt from '#lib/components/apidocs/TryIt.svelte';

	const doc = new Async<OpenApiDoc>();
	const load = () => void doc.run((signal) => api.get<OpenApiDoc>('/api/v1/openapi.json', { signal }));
	onMount(load);

	let query = $state('');
	let showAll = $state(false);
	let allowChanges = $state(false);

	const tags = $derived(doc.data ? groupByTag(doc.data) : []);
	const usable = (o: ApiOperation) => canUse(o.op, session.principal);
	const visible = $derived(
		tags
			.map((t) => ({ ...t, operations: t.operations.filter((o) => (showAll || usable(o)) && matches(o, query)) }))
			.filter((t) => t.operations.length > 0)
	);
	const shownCount = $derived(visible.reduce((n, t) => n + t.operations.length, 0));
	const totalCount = $derived(tags.reduce((n, t) => n + t.operations.length, 0));

	const ACCESS_TEXT: Record<string, string> = {
		public: 'No sign-in needed',
		agent: 'Monitoring agent only (agent credential)',
		account: 'Any signed-in account'
	};
	function accessText(o: ApiOperation): string {
		const op = o.op;
		if (op['x-permissions']?.length) return `Requires ${op['x-permissions'].join(' and ')}`;
		if (op['x-permissions-any']?.length) return `Requires one of ${op['x-permissions-any'].join(', ')}`;
		return ACCESS_TEXT[op['x-access'] ?? ''] ?? '';
	}
	const statusSorted = (r: Record<string, unknown>) =>
		Object.entries(r).sort(([a], [b]) => (a === 'default' ? 1 : b === 'default' ? -1 : a.localeCompare(b)));
	const METHOD_COLOR: Record<string, string> = {
		GET: 'text-info',
		POST: 'text-ok',
		PUT: 'text-warn',
		PATCH: 'text-warn',
		DELETE: 'text-bad'
	};
</script>

<PageHeader
	title="API reference"
	description="Every endpoint of this Waywatch server, from its OpenAPI document. Requests you send here use your own account."
>
	{#snippet actions()}
		<a class="btn btn-ghost btn-sm" href="/api/v1/openapi.json" target="_blank" rel="noopener">
			OpenAPI document <Icon name="external" size={14} /><span class="sr-only">(opens in a new tab)</span>
		</a>
	{/snippet}
</PageHeader>

{#if doc.error}
	<ErrorState error={doc.error} what="the API description" onretry={load} />
{:else if !doc.data}
	<div class="card space-y-2 p-pad" aria-hidden="true">
		{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-8"></div>{/each}
	</div>
{:else}
	<div class="card mb-gutter space-y-3 p-pad">
		<div class="flex flex-wrap items-end gap-3">
			<div class="min-w-0 flex-1 basis-60">
				<label class="label" for="api-search">Search endpoints</label>
				<input id="api-search" class="input" type="search" placeholder="path, summary or permission" bind:value={query} />
			</div>
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="checkbox" bind:checked={showAll} />
				Also show endpoints my account cannot use
			</label>
			<label class="flex items-center gap-2 text-sm">
				<input type="checkbox" class="checkbox" bind:checked={allowChanges} />
				Allow requests that change data
			</label>
		</div>
		<p class="text-xs text-muted" aria-live="polite">
			{shownCount} of {totalCount} endpoints · API version {doc.data.info.version || 'unknown'}
		</p>
		{#if allowChanges}
			<Notice kind="warn" title="Requests that change data are enabled.">
				POST, PUT, PATCH and DELETE requests run with your account after a confirmation, exactly as if you used the
				interface.
			</Notice>
		{/if}
		<p class="help">
			Scripts should use an <a class="link" href={resolve('/(app)/settings') + '?tab=tokens'}>API token</a> in the
			<code class="font-mono">Authorization: Bearer</code> header, never in the URL. Times are Unix milliseconds (UTC).
			Responses shown here hide tokens and other secrets.
		</p>
	</div>

	{#if visible.length === 0}
		<div class="card">
			<Empty icon="search" title="No matching endpoints">Change the search or show endpoints your account cannot use.</Empty>
		</div>
	{:else}
		<div class="space-y-gutter">
			{#each visible as t (t.name)}
				<section class="card" aria-labelledby="tag-{t.name}">
					<h2 id="tag-{t.name}" class="border-b border-line px-pad py-3 text-sm font-semibold text-fg">
						{t.name} <span class="font-normal text-muted">({t.operations.length})</span>
					</h2>
					<ul class="divide-y divide-line">
						{#each t.operations as o (o.method + o.path)}
							{@const allowed = usable(o)}
							<li data-op="{o.method} {o.path}">
								<details class="group">
									<summary class="flex cursor-pointer flex-wrap items-baseline gap-x-3 gap-y-1 px-pad py-2.5 hover:bg-hover">
										<span class="w-14 shrink-0 font-mono text-xs font-semibold {METHOD_COLOR[o.method] ?? 'text-muted'}">{o.method}</span>
										<span class="min-w-0 font-mono text-sm break-all text-fg">{o.path}</span>
										<span class="min-w-0 flex-1 basis-48 text-sm text-muted">{o.op.summary}</span>
										{#if !allowed}<span class="badge text-muted"><Icon name="lock" size={12} /> Not available to you</span>{/if}
									</summary>
									<div class="space-y-4 px-pad pt-1 pb-4">
										<dl class="kv text-sm">
											<dt>Access</dt>
											<dd>
												{accessText(o)}{#if o.op['x-global']}; not for accounts limited to some servers{/if}
											</dd>
											{#if o.op.description}
												<dt>Notes</dt>
												<dd>{o.op.description}</dd>
											{/if}
										</dl>

										{#if o.op.parameters?.length}
											<div>
												<h3 class="mb-1 text-xs font-semibold tracking-wide text-muted uppercase">Parameters</h3>
												<div class="overflow-x-auto">
													<table class="w-full text-left text-xs">
														<thead class="text-muted">
															<tr><th class="py-1 pr-3 font-medium">Name</th><th class="py-1 pr-3 font-medium">In</th><th class="py-1 pr-3 font-medium">Type</th><th class="py-1 font-medium">Description</th></tr>
														</thead>
														<tbody>
															{#each o.op.parameters as p (p.in + p.name)}
																<tr class="border-t border-line">
																	<td class="py-1 pr-3 font-mono text-fg">{p.name}{#if p.required}<span class="text-bad" aria-label="required">{' '}*</span>{/if}</td>
																	<td class="py-1 pr-3 text-muted">{p.in}</td>
																	<td class="py-1 pr-3 font-mono text-muted">{p.schema?.type === 'array' ? 'string[]' : (p.schema?.type ?? '')}</td>
																	<td class="py-1 text-muted">{p.description ?? ''}</td>
																</tr>
															{/each}
														</tbody>
													</table>
												</div>
											</div>
										{/if}

										{#if o.op.requestBody}
											<div>
												<h3 class="mb-1 text-xs font-semibold tracking-wide text-muted uppercase">Request body</h3>
												{#each Object.entries(o.op.requestBody.content ?? {}) as [ct, media] (ct)}
													<p class="mb-1 font-mono text-xs text-muted">{ct}</p>
													{#if ct === 'application/json'}<SchemaView doc={doc.data} schema={media.schema} />{/if}
												{/each}
												{#if o.op.requestBody.description}<p class="help">{o.op.requestBody.description}</p>{/if}
											</div>
										{/if}

										<div>
											<h3 class="mb-1 text-xs font-semibold tracking-wide text-muted uppercase">Responses</h3>
											<ul class="space-y-2">
												{#each statusSorted(o.op.responses ?? {}) as [status, r] (status)}
													{@const resp = r as { description?: string; content?: Record<string, { schema?: object }> }}
													<li>
														<p class="text-xs">
															<span class="font-mono font-semibold text-fg">{status}</span>
															<span class="text-muted">{resp.description}</span>
															{#each Object.keys(resp.content ?? {}) as ct (ct)}<span class="ml-2 font-mono text-muted">{ct}</span>{/each}
														</p>
														{#if status !== 'default' && resp.content?.['application/json']}
															<div class="mt-1"><SchemaView doc={doc.data} schema={resp.content['application/json'].schema} /></div>
														{/if}
													</li>
												{/each}
											</ul>
										</div>

										{#if allowed}
											<TryIt operation={o} {allowChanges} />
										{:else if o.op['x-access'] === 'agent'}
											<p class="help">Agent endpoints are called by the monitoring agent with its own credential; they cannot be tried here.</p>
										{:else}
											<p class="help">Your account lacks the permission for this endpoint, so it cannot be tried here.</p>
										{/if}
									</div>
								</details>
							</li>
						{/each}
					</ul>
				</section>
			{/each}
		</div>
	{/if}
{/if}
