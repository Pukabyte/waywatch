<script lang="ts">
	// A JSON Schema from the OpenAPI document as a nested property list.
	// Shared schemas ($ref) expand on demand, so recursive types stay finite.
	import { resolveRef, typeLabel, type JsonSchema, type OpenApiDoc } from '../../apidocs.ts';
	import SchemaView from './SchemaView.svelte';

	interface Props {
		doc: OpenApiDoc;
		schema: JsonSchema | undefined;
		depth?: number;
	}
	const all: Props = $props();
	const doc: OpenApiDoc = $derived(all.doc);
	const schema: JsonSchema | undefined = $derived(all.schema);
	const depth: number = $derived(all.depth ?? 0);

	/** The schema with one level of $ref / nullable wrapper removed. */
	const target = $derived.by<JsonSchema | undefined>(() => {
		let s: JsonSchema | undefined = schema;
		if (s?.anyOf) s = s.anyOf.find((x: JsonSchema) => x.type !== 'null') ?? s;
		if (s?.$ref) s = resolveRef(doc, s.$ref);
		if (s?.type === 'array' || (Array.isArray(s?.type) && s.type.includes('array'))) {
			let it: JsonSchema | undefined = s?.items;
			if (it?.$ref) it = resolveRef(doc, it.$ref);
			return it?.properties ? it : s;
		}
		if (s?.additionalProperties && typeof s.additionalProperties === 'object' && !s.properties) {
			let v: JsonSchema | undefined = s.additionalProperties;
			if (v?.$ref) v = resolveRef(doc, v.$ref);
			return v?.properties ? v : s;
		}
		return s;
	});
	const fields: [string, JsonSchema][] = $derived(Object.entries(target?.properties ?? {}).sort(([a], [b]) => a.localeCompare(b)));

	function enumText(s: JsonSchema): string {
		let x: JsonSchema | undefined = s;
		if (x.type === 'array') x = x.items;
		if (!x?.enum?.length) return '';
		return x.enum.map((v) => JSON.stringify(v)).join(', ');
	}
	function expandable(s: JsonSchema): boolean {
		let x: JsonSchema | undefined = s.anyOf?.find((y) => y.type !== 'null') ?? s;
		if (x.items) x = x.items;
		if (x.additionalProperties && typeof x.additionalProperties === 'object') x = x.additionalProperties;
		if (x.$ref) x = resolveRef(doc, x.$ref);
		return Boolean(x && x.properties && Object.keys(x.properties).length);
	}
</script>

{#if !schema || (Object.keys(schema).length === 0)}
	<p class="text-xs text-muted">Any JSON value (not described in the source).</p>
{:else if fields.length === 0}
	<p class="font-mono text-xs text-fg">{typeLabel(schema)}{#if schema.description}<span class="ml-2 font-sans text-muted">{schema.description}</span>{/if}</p>
{:else}
	{#if depth === 0}<p class="mb-1 font-mono text-xs text-muted">{typeLabel(schema)}</p>{/if}
	<ul class="space-y-0.5 border-l border-line pl-3 text-xs">
		{#each fields as [name, s] (name)}
			<li>
				{#if expandable(s) && depth < 6}
					<details>
						<summary class="cursor-pointer">
							<span class="font-mono text-fg">{name}</span>
							<span class="ml-1 font-mono text-muted">{typeLabel(s)}</span>
						</summary>
						<div class="mt-0.5"><SchemaView {doc} schema={s} depth={depth + 1} /></div>
					</details>
				{:else}
					<span class="font-mono text-fg">{name}</span>
					<span class="ml-1 font-mono text-muted">{typeLabel(s)}</span>
					{#if enumText(s)}<span class="ml-1 text-muted">one of {enumText(s)}</span>{/if}
					{#if s.description}<span class="ml-1 text-muted">{s.description}</span>{/if}
				{/if}
			</li>
		{/each}
	</ul>
{/if}
