<script lang="ts">
	import { onMount } from 'svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Card from '#lib/components/Card.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import StatusPill from '#lib/components/StatusPill.svelte';
	import ApprovalBanner from '#lib/components/ApprovalBanner.svelte';
	import { request, errorMessage } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { ApprovalFlow } from '#lib/approval.svelte.ts';
	import { engineStatus, type Engine, type EngineName, type EnginesResponse } from '#lib/engines.ts';

	type InstallAction = { engine: EngineName };

	const INSTALL_OPS: Partial<Record<EngineName, string>> = {
		postgres: 'InstallPostgres',
		mariadb: 'InstallMariaDB',
		valkey: 'InstallValkey'
	};

	const DESCRIPTIONS: Record<EngineName, string> = {
		postgres: 'Relational database server. Each site gets its own role and database.',
		mariadb: 'MySQL-compatible database server. Each site gets its own user and database.',
		valkey: 'Redis-compatible cache. Each site gets its own ACL user and key prefix.',
		sqlite: 'File-based database stored inside the site. Nothing to install.'
	};

	let engines = $state.raw<Engine[]>([]);
	let os = $state('');
	let loading = $state(true);
	let loaded = $state(false);
	let starting = $state<EngineName | ''>('');

	const approval = new ApprovalFlow<InstallAction>({
		operationFor: (a) => INSTALL_OPS[a.engine] ?? '',
		argsFor: () => ({}),
		resume: (a, approvalId) => install(a.engine, approvalId),
		onError: (m) => toasts.error(m)
	});

	let anyInstalling = $derived(engines.some((e) => e.installing));
	let approvalLabel = $derived(
		approval.pending ? engines.find((e) => e.engine === approval.pending?.engine)?.label : undefined
	);

	function sitesHref(e: Engine, site: string) {
		const section = e.kind === 'cache' ? 'cache' : 'databases';
		return `/sites/${encodeURIComponent(site)}/${section}`;
	}

	async function load() {
		loading = true;
		try {
			const r = await request<EnginesResponse>('/api/engines');
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not load database engines');
				return;
			}
			const next = r.data.engines ?? [];
			for (const e of next) {
				const prev = engines.find((p) => p.engine === e.engine);
				if (!prev?.installing || e.installing) continue;
				if (e.install_error) toasts.error(`${e.label} install failed: ${e.install_error}`);
				else toasts.success(`${e.label} is ${e.active ? 'running' : 'installed'}`);
			}
			engines = next;
			os = r.data.os || '';
			loaded = true;
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			loading = false;
		}
	}

	async function install(engine: EngineName, approvalId?: string) {
		starting = engine;
		try {
			const r = await request<{ installing?: boolean; already_installed?: boolean }>(
				`/api/engines/${engine}/install`,
				{ method: 'POST', json: { approval_id: approvalId || undefined } }
			);
			if (!r.ok) {
				if (r.status === 403 || r.data.approval_operation) {
					await approval.begin(r.data, { engine });
					return;
				}
				toasts.error(r.data.error || 'Install failed');
				return;
			}
			approval.clear();
			if (r.data.already_installed) toasts.success('Already installed and running');
			else toasts.success('Install started. This can take a few minutes.');
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			starting = '';
		}
	}

	$effect(() => {
		if (!anyInstalling) return;
		const timer = setInterval(() => void load(), 3000);
		return () => clearInterval(timer);
	});

	onMount(() => {
		void load();
	});
</script>

<svelte:head>
	<title>Databases · Webor</title>
</svelte:head>

<PageHeader
	title="Databases"
	subtitle={`Database and cache engines on this server${os ? ` (${os})` : ''}. Sites create their own databases inside these engines.`}
>
	{#snippet actions()}
		<button type="button" class="wbr-btn wbr-btn-ghost" onclick={load} disabled={loading}>
			<Icon name="refresh" size={15} /> Refresh
		</button>
		<a class="wbr-btn wbr-btn-ghost" href="/db/" target="_blank" rel="noopener">
			<Icon name="external" size={15} /> DB browser
		</a>
	{/snippet}
</PageHeader>

{#if approval.active}
	<ApprovalBanner flow={approval} detail={approvalLabel} />
{/if}

{#if !loaded}
	<Skeleton lines={6} />
{:else}
	<div class="grid">
		{#each engines as e (e.engine)}
			{@const st = engineStatus(e)}
			<Card title={e.label} description={DESCRIPTIONS[e.engine]}>
				{#snippet actions()}
					<StatusPill tone={st.tone} label={st.label} pulse={st.pulse} />
				{/snippet}
				<div class="body">
					<dl class="facts">
						<div>
							<dt>Version</dt>
							<dd>{e.version || (e.builtin ? 'Bundled' : '—')}</dd>
						</div>
						{#if e.unit}
							<div>
								<dt>Service</dt>
								<dd><code>{e.unit}</code></dd>
							</div>
						{/if}
						<div>
							<dt>Used by</dt>
							<dd>{e.sites.length ? `${e.sites.length} site${e.sites.length === 1 ? '' : 's'}` : 'No sites'}</dd>
						</div>
					</dl>

					{#if e.install_error}
						<p class="wbr-error" role="alert">Last install failed: {e.install_error}</p>
					{:else if e.message && !e.builtin && !(e.installed && e.active)}
						<p class="note">{e.message}</p>
					{/if}

					{#if e.sites.length}
						<ul class="sites">
							{#each e.sites as use (use.site)}
								<li>
									<a href={sitesHref(e, use.site)}>{use.site}</a>
									{#if use.ids?.length}<small>{use.ids.join(', ')}</small>{/if}
								</li>
							{/each}
						</ul>
					{/if}

					{#if !e.builtin && !(e.installed && e.active)}
						<div class="actions">
							<button
								class="wbr-btn"
								type="button"
								disabled={e.installing || starting !== '' || approval.autoBusy}
								onclick={() => install(e.engine)}
							>
								<Icon name={e.installed ? 'play' : 'download'} size={15} />
								{#if e.installing}
									Installing…
								{:else if starting === e.engine}
									Working…
								{:else}
									{e.installed ? 'Start' : 'Install'} (requires approval)
								{/if}
							</button>
						</div>
						{#if e.install_hint || e.start_hint}
							<details class="manual">
								<summary>Do it manually over SSH</summary>
								<pre>{e.installed ? e.start_hint || e.install_hint : e.install_hint}</pre>
							</details>
						{/if}
					{/if}
				</div>
			</Card>
		{/each}
	</div>
{/if}

<style>
	.grid {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(22rem, 100%), 1fr));
		gap: 1rem;
		align-items: start;
	}
	.body {
		display: grid;
		gap: 0.85rem;
	}
	.facts {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(7rem, 1fr));
		gap: 0.65rem 1rem;
		margin: 0;
	}
	.facts dt {
		margin: 0;
		font-size: 0.72rem;
		font-weight: 700;
		letter-spacing: 0.02em;
		text-transform: uppercase;
		color: var(--muted);
	}
	.facts dd {
		margin: 0.15rem 0 0;
		font-size: 0.9rem;
		font-variant-numeric: tabular-nums;
		word-break: break-word;
	}
	.note {
		margin: 0;
		font-size: 0.85rem;
		color: var(--muted);
	}
	.sites {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0.3rem;
		font-size: 0.88rem;
	}
	.sites a {
		font-weight: 700;
		color: var(--text);
		text-decoration: none;
	}
	.sites a:hover {
		color: var(--accent);
	}
	.sites small {
		margin-left: 0.4rem;
		color: var(--subtle);
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}
	.manual summary {
		cursor: pointer;
		font-size: 0.85rem;
		font-weight: 600;
		color: var(--muted);
	}
	.manual pre {
		margin: 0.5rem 0 0;
		padding: 0.5rem 0.65rem;
		overflow: auto;
		font-size: 0.8rem;
		white-space: pre-wrap;
		background: var(--surface-3);
		border-radius: calc(var(--radius) - 2px);
	}
</style>
