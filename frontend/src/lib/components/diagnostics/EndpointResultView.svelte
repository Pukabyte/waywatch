<script lang="ts">
	import { formatBytes, formatDate, formatDateTime } from '../../format.ts';
	import { cacheVerdict } from '../../compare.ts';
	import { formatMbps, formatMs, STOPPED_BY } from '../../ops.ts';
	import type { EndpointResult, Transfer } from '../../ops-types.ts';
	import Notice from '../Notice.svelte';

	let { result }: { result: EndpointResult } = $props();
	const r = $derived(result);
</script>

{#snippet transfer(label: string, t: Transfer | undefined)}
	{#if t}
		<dt>{label}</dt>
		<dd>
			{#if t.error && t.bytes === 0}
				<span class="text-bad">{t.error}</span>
			{:else}
				<span class="num font-medium text-fg">{formatMbps(t.mbps)}</span>
				<span class="text-subtle">
					· {formatBytes(t.bytes)} in {formatMs(t.ms)} over {t.streams} connection{t.streams === 1 ? '' : 's'} · {STOPPED_BY[t.stopped_by] ?? t.stopped_by}
				</span>
				{#if t.capped_by_bandwidth_limit}<span class="block text-xs text-warn">Reached the configured bandwidth limit; the link may be faster.</span>{/if}
				{#if t.overlaps_single}<span class="block text-xs text-subtle">Re-read bytes the single-connection test already fetched, so caches may have helped.</span>{/if}
				{#if t.error}<span class="block text-xs text-bad">{t.error}</span>{/if}
			{/if}
		</dd>
	{/if}
{/snippet}

<div class="space-y-3 text-sm">
	<p class="text-xs text-subtle">
		{formatDateTime(r.started_at)} · {(r.duration_ms / 1000).toFixed(1)} s · {formatBytes(r.bytes_total)} downloaded ·
		<span class="font-medium text-muted">observed from the {r.observed_from}</span>
	</p>
	<Notice kind="info">{r.note}</Notice>

	{#if r.errors?.length}
		<Notice kind={r.ok ? 'warn' : 'bad'} title={r.ok ? 'Completed with warnings' : 'Test failed'}>
			<ul class="list-disc pl-4">{#each r.errors as e, i (i)}<li>{e}</li>{/each}</ul>
		</Notice>
	{/if}

	<dl class="kv">
		{#if r.dns}
			<dt>DNS</dt>
			<dd>
				{#if r.dns.error}<span class="text-bad">{r.dns.error}</span>
				{:else}
					{r.dns.ms === null ? 'Address given directly' : formatMs(r.dns.ms)}
					{#if r.dns.addresses?.length}<span class="font-mono text-xs text-subtle">{' · '}{r.dns.addresses.join(', ')}</span>{/if}
				{/if}
			</dd>
		{/if}
		{#if r.connect}
			<dt>TCP connect</dt>
			<dd>
				{#if r.connect.blocked}
					<span class="text-bad">Blocked by the destination policy.</span>
					<span class="block text-xs text-subtle">Private, loopback and link-local addresses are only allowed for endpoints saved by an account that may add media servers.</span>
				{:else if r.connect.error}<span class="text-bad">{r.connect.error}</span>
				{:else}{formatMs(r.connect.ms)}<span class="font-mono text-xs text-subtle">{' · '}{r.connect.address}</span>{/if}
			</dd>
		{/if}
		{#if r.tls}
			<dt>TLS</dt>
			<dd>
				{#if r.tls.verified}
					<span class="text-ok">Verified</span> · {formatMs(r.tls.ms)} · {r.tls.version}{r.tls.alpn ? ` · ${r.tls.alpn}` : ''}
				{:else}
					<span class="text-bad">Not trusted</span>{r.tls.verify_error ? `: ${r.tls.verify_error}` : ''}
					<span class="block text-xs text-subtle">No request was sent. Waywatch never turns verification off.</span>
				{/if}
			</dd>
			{#if r.tls.certificate}
				{@const c = r.tls.certificate}
				<dt>Certificate</dt>
				<dd>
					{c.subject} <span class="text-subtle">issued by {c.issuer}</span>
					<span class="block text-xs {c.days_left < 14 ? 'text-warn' : 'text-subtle'}">
						Expires {formatDate(c.not_after)} ({c.days_left} days)
					</span>
					{#if c.read_without_verification}
						<span class="block text-xs text-warn">Read from an unverified handshake for reference only; it is not trusted.</span>
					{/if}
				</dd>
			{/if}
		{/if}
		{#if r.http}
			<dt>HTTP</dt>
			<dd>
				{#if r.http.error && !r.http.status}<span class="text-bad">{r.http.error}</span>
				{:else}
					<span class="num">{r.http.status}</span> · {r.http.proto} · first byte after <span class="num">{formatMs(r.http.ttfb_ms)}</span>
					<span class="text-subtle">({formatMs(r.http.server_ms)} after the request was sent)</span>
					{#if r.http.redirect}<span class="block text-xs text-warn">Redirects to {r.http.redirect} (not followed)</span>{/if}
				{/if}
			</dd>
			<dt>CDN</dt>
			<dd>
				{#if r.http.cdn?.provider}
					{r.http.cdn.provider}{r.http.cdn.pop ? ` · edge ${r.http.cdn.pop}` : ''}{r.http.cdn.cache_status ? ` · cache ${r.http.cdn.cache_status}` : ''}
					{#if r.http.cdn.evidence?.length}<span class="block font-mono text-xs text-subtle">{r.http.cdn.evidence.join(' · ')}</span>{/if}
				{:else}
					<span class="text-subtle">No CDN headers seen</span>
				{/if}
			</dd>
		{/if}
		{#if r.range}
			<dt>Range requests</dt>
			<dd>
				{#if r.range.error}<span class="text-bad">{r.range.error}</span>
				{:else if r.range.supported}<span class="text-ok">Supported</span>{r.range.total_bytes ? ` · file ${formatBytes(r.range.total_bytes)}` : ''}
				{:else}<span class="text-warn">Not supported</span> (HTTP {r.range.status}). Players cannot seek without downloading from the start.{/if}
			</dd>
		{/if}
		{#if r.cache}
			<dt>Repeat request</dt>
			<dd>
				{#if r.cache.first && r.cache.second}
					First byte <span class="num">{formatMs(r.cache.first.ttfb_ms)}</span> then <span class="num">{formatMs(r.cache.second.ttfb_ms)}</span>
					{#if r.cache.first.cache_status || r.cache.second.cache_status}
						<span class="text-subtle">· cache {r.cache.first.cache_status || '—'} → {r.cache.second.cache_status || '—'}{r.cache.first.cache_header ? ` (${r.cache.first.cache_header})` : ''}</span>
					{/if}
				{/if}
				{#if r.cache.verdict}<span class="block text-xs text-muted">{cacheVerdict(r.cache.verdict).label}: {cacheVerdict(r.cache.verdict).description}</span>{/if}
				<span class="block text-xs text-subtle">{r.cache.note}</span>
			</dd>
		{/if}
		{#if r.throughput}
			{@render transfer('One connection', r.throughput.single)}
			{@render transfer('Parallel', r.throughput.parallel)}
			<dt>Throughput note</dt>
			<dd class="text-xs text-subtle">{r.throughput.note}</dd>
		{/if}
		{#if r.http?.headers && Object.keys(r.http.headers).length}
			<dt>Headers</dt>
			<dd class="font-mono text-xs break-all text-muted">
				{#each Object.entries(r.http.headers) as [k, v] (k)}<span class="block">{k}: {v}</span>{/each}
			</dd>
		{/if}
		<dt>Limits</dt>
		<dd class="text-xs text-subtle">
			{formatBytes(r.limits.max_bytes)} · {r.limits.max_seconds} s · {r.limits.parallel} connections · {r.limits.max_mbps} Mbit/s
		</dd>
	</dl>
</div>
