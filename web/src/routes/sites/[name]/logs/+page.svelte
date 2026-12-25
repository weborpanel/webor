<script lang="ts">
	import { onMount } from 'svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import LogViewer from '#lib/components/LogViewer.svelte';
	import { getSite } from '#lib/site/context.svelte.ts';
	import { request } from '#lib/api.ts';

	const site = getSite();

	type Stream = { value: string; label: string };
	type RouteInfo = { name?: string; path?: string; handler?: string; enabled?: boolean };

	let apiRoutes = $state.raw<RouteInfo[]>([]);
	let ready = $state(false);

	/** Match Go logging.StreamSlug so picker values align with on-disk stream names. */
	function streamSlug(name: string) {
		let s = name.toLowerCase().trim().replace(/_/g, '-').replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '');
		if (!s) s = 'job';
		if (!/^[a-z0-9]/.test(s)) s = `j-${s}`;
		return s.slice(0, 48).replace(/-+$/g, '');
	}

	let streams = $derived.by((): Stream[] => {
		const list: Stream[] = [{ value: 'access', label: 'Access' }];
		if (site.isApp) {
			list.push({ value: 'app', label: site.socketProxy ? 'Proxyd' : 'App' });
			if (site.socketProxy) list.push({ value: 'backend', label: 'Backend' });
		}
		if (!site.managedProxy) {
			const apis = apiRoutes.filter((b) => b.enabled !== false && b.name);
			for (const b of apis) {
				list.push({ value: `api-${streamSlug(b.name!)}`, label: `API · ${b.path || b.name}` });
			}
		}
		for (const c of site.cron) list.push({ value: `cron-${streamSlug(c)}`, label: `Cron · ${c}` });
		for (const j of site.jobs) list.push({ value: `job-${streamSlug(j)}`, label: `Job · ${j}` });
		return list;
	});

	async function loadRoutes() {
		if (site.isApp || site.managedProxy) return;
		try {
			const r = await request<{ routes?: RouteInfo[] }>(site.path('/routes'));
			if (r.ok) apiRoutes = r.data.routes ?? [];
		} catch {
			apiRoutes = [];
		}
	}

	onMount(() => {
		void (async () => {
			await loadRoutes();
			ready = true;
		})();
	});
</script>

<div class="head">
	<div>
		<h2>Logs</h2>
		<p>
			{#if site.managedProxy}
				Access logs for this reverse-proxied hostname.
			{:else}
				Stream tails for this site. Manage files under <code>logs/</code> in Files.
			{/if}
		</p>
	</div>
	{#if !site.managedProxy}
		<a class="wbr-btn wbr-btn-ghost" href={site.href('/files?tree=logs')}>
			Open folder
		</a>
	{/if}
</div>

{#if !ready}
	<p class="wbr-muted">Loading…</p>
{:else if streams.length === 0}
	<EmptyState
		icon="terminal"
		title="No streams to show"
		description="Access logs are always available for static sites. Add an API, cron entry, or job for more streams."
	>
		{#if !site.isApp && !site.managedProxy}
			<a class="wbr-btn" href={site.href('/api')}>Add a serving path</a>
		{/if}
	</EmptyState>
{:else}
	<LogViewer
		listUrl={site.path('/log-files')}
		readUrl={(file, lines) => site.path(`/log-files/${encodeURIComponent(file)}?lines=${lines}`)}
		{streams}
		downloadPrefix={site.name}
		emptyTitle="No streams to show"
		emptyDescription="Access logs are always available for static sites. Add an API, cron entry, or job for more streams."
	/>
{/if}

<style>
	.head {
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		gap: 1rem;
		margin-bottom: 1rem;
	}
	.head h2 {
		margin: 0 0 0.25rem;
	}
	.head p {
		margin: 0;
		opacity: 0.75;
		font-size: 0.9rem;
	}
</style>
