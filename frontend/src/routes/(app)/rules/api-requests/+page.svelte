<script lang="ts">
 import { onMount } from 'svelte';
 import { resolve } from '$app/paths';
 import { api, errorText } from '#lib/api.ts';
 import { can, session } from '#lib/session.svelte.ts';
 import PageHeader from '#lib/components/PageHeader.svelte';
 type Settings={enabled:boolean;thresholds:Record<string,number>;cooldown_seconds:number;quiet_seconds:number};
 type Monitor={available:boolean;username:string;service_id:number;server_id:number;account_id:number;config?:Settings;status?:{checked_utc:string;last_successful_utc?:string;error_summary?:string;incident_id?:number;counts:Record<string,number>|null;collector_healthy:boolean;coverage_seconds:number;full_24h_coverage:boolean;error?:{type:string;at:number};active_incident_id?:number;pending_delivery?:boolean}};
 let data=$state<Monitor|null>(null),config=$state<Settings|null>(null),error=$state(''),saved=$state(false),busy=$state(false),now=$state(Date.now());
 const labels:Record<string,string>={'5m':'API requests / 5 minutes','1h':'API requests / hour','24h':'API requests / 24 hours','preview_5m':'Collection previews / 5 minutes'};
 const manage=$derived(can('rules.manage')&&session.principal?.server_scope==null);
 const age=$derived(data?.status?.checked_utc?Math.max(0,Math.floor((now-Date.parse(data.status.checked_utc))/1000)):null);
 const stale=$derived(age===null||age>180);
 async function load(initial=false){try{data=await api.get<Monitor>('/api/v1/api-monitors/account');if(initial&&data.config)config=structuredClone($state.snapshot(data.config));error='';}catch(e){error=errorText(e).message;}}
 onMount(()=>{if(!can('rules.view'))return;void load(true);const timer=setInterval(()=>{now=Date.now();void load();},30000);return()=>clearInterval(timer);});
 async function save(){if(!config)return;busy=true;saved=false;try{data=await api.patch<Monitor>('/api/v1/api-monitors/account',config);if(data.config)config=structuredClone($state.snapshot(data.config));saved=true;error='';}catch(e){error=errorText(e).message;}finally{busy=false;}}
</script>
<PageHeader title="API request alerts" description="Manage the account-attributed API volume monitor and its live collection status." />
<a href={resolve('/(app)/rules')} class="link">Back to Rules</a>
{#if !can('rules.view')}<p class="mt-4">You do not have permission to view rules.</p>
{:else}
{#if error}<p class="mt-4 text-bad" role="alert">{error}</p>{/if}
{#if saved}<p class="mt-4 text-good" role="status">Alert settings saved. The collector applies changes on its next check.</p>{/if}
{#if data&&!data.available}<p class="mt-4">No API request collector is configured on this installation.</p>
{:else if config}
<section class="card mt-5 space-y-5 p-5">
 <div><h2 class="text-lg font-semibold">{data?.username}{#if data?.service_id} · Service #{data.service_id}{/if}</h2><p class="text-sm text-muted">Account {data?.account_id} · Server {data?.server_id} · Staff-only volume review</p></div>
 <div class="rounded-lg border border-line p-4 space-y-2">
 <p class="font-medium">Collector: {stale?'Stale or awaiting first check':data?.status?.collector_healthy?'Healthy':'Collection failed'}</p>
 <p class="text-sm">Last attempt: {data?.status?.checked_utc?new Date(data.status.checked_utc).toLocaleString():'Not yet reported'}{age!==null?` (${age}s ago)`:''}</p><p class="text-sm">Last successful collection: {data?.status?.last_successful_utc?new Date(data.status.last_successful_utc).toLocaleString():data?.status?.collector_healthy&&data.status.checked_utc?new Date(data.status.checked_utc).toLocaleString():'Not yet reported'}</p>
 {#if data?.status?.error_summary}<p class="text-sm text-bad">{data.status.error_summary}</p>{/if}
 {#if data?.status?.error}<p class="text-sm text-bad">Source error: {data.status.error.type}. Missing data is not treated as zero.</p>{/if}
 {#if !data?.status?.full_24h_coverage}<p class="text-sm text-muted">Partial coverage: {Math.floor((data?.status?.coverage_seconds??0)/60)} minutes observed. Counts start at monitor installation; earlier requests were not backfilled.</p>{/if}
 {#if data?.status?.pending_delivery}<p class="text-sm">An alert delivery is pending retry.</p>{/if}
 {#if (data?.status?.incident_id??data?.status?.active_incident_id)}<a class="link" href={resolve('/(app)/incidents')}>View active review incident #{data.status.incident_id??data.status.active_incident_id}</a>{/if}
 </div>
 <form class="space-y-5" onsubmit={(e)=>{e.preventDefault();void save();}}>
 <label class="flex items-center gap-3"><input type="checkbox" bind:checked={config.enabled} disabled={!manage||busy} />Enable alert notifications</label>
 <p class="text-sm text-muted">Disabling pauses alerts while collection continues. Delivery and incident routing follow the configured external collector. No bans or playback enforcement.</p>
 <div class="grid gap-4 sm:grid-cols-2">
 {#each Object.entries(labels) as [key,label]}<label class="block"><span class="label">{label}</span><input class="input" type="number" min="1" max="1000000000" step="1" required bind:value={config.thresholds[key]} disabled={!manage||busy} /><span class="help">Current observed count: {data?.status?.counts?.[key]??'Unavailable'}</span></label>{/each}
 <label><span class="label">Notification cooldown (seconds)</span><input class="input" type="number" min="60" max="604800" required bind:value={config.cooldown_seconds} disabled={!manage||busy}/></label>
 <label><span class="label">Quiet period before resolution (seconds)</span><input class="input" type="number" min="60" max="86400" required bind:value={config.quiet_seconds} disabled={!manage||busy}/></label>
 </div>
 <p class="text-sm text-muted">Any threshold can trigger. Actual media, image, subtitle and streaming delivery are excluded; API control and metadata requests count. High volume requires review and does not prove abuse.</p>
 {#if !manage}<p class="text-sm">Changes require global rules.manage permission.</p>{/if}
 <button class="btn btn-primary" type="submit" disabled={!manage||busy}>{busy?'Saving…':'Save alert settings'}</button>
 </form>
</section>
{:else if !error}<p class="mt-4">Loading API request monitor…</p>{/if}
{/if}
