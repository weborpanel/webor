<script lang="ts">
	import { onMount } from 'svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Card from '#lib/components/Card.svelte';
	import CopyField from '#lib/components/CopyField.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { api, errorMessage } from '#lib/api.ts';

	type Approval = {
		id: string;
		operation: string;
		site?: string;
		lines?: string[];
		plan_hash?: string;
		expires_at: string;
		command: string;
	};

	let approvals = $state<Approval[]>([]);
	let loading = $state(true);
	let error = $state('');

	const labels: Record<string, string> = {
		ApplyManifest: 'Apply manifest',
		DeleteSiteUser: 'Delete site',
		EnsureSiteDatabase: 'Create database',
		DropSiteDatabase: 'Remove database',
		ApplyUpdate: 'Update panel'
	};

	function label(op: string) {
		return labels[op] || op;
	}

	function when(iso: string) {
		const t = new Date(iso);
		if (Number.isNaN(t.getTime())) return iso;
		return t.toLocaleString(undefined, { hour: 'numeric', minute: '2-digit', month: 'short', day: 'numeric' });
	}

	async function load() {
		try {
			const data = await api<{ approvals?: Approval[] }>('/api/approvals');
			approvals = data.approvals ?? [];
			error = '';
		} catch (e) {
			error = errorMessage(e);
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		void load();
		const timer = setInterval(() => void load(), 10_000);
		return () => clearInterval(timer);
	});
</script>

<svelte:head>
	<title>Approvals · Webor</title>
</svelte:head>

<PageHeader
	title="Approvals"
	subtitle="Copy a command and confirm it on the server. The panel cannot approve these itself."
>
	{#snippet actions()}
		<button class="wbr-btn wbr-btn-ghost sm" type="button" onclick={() => load()}>Refresh</button>
	{/snippet}
</PageHeader>

{#if error}
	<p class="wbr-error" role="alert">{error}</p>
{/if}

{#if loading}
	<Skeleton />
{:else if approvals.length === 0}
	<Card>
		<EmptyState icon="shield" title="No approvals waiting" description="Requests from apply, databases, and other privileged actions show up here until they expire." />
	</Card>
{:else}
	<div class="list">
		{#each approvals as item (item.id)}
			<Card title={label(item.operation)} description={item.site || undefined}>
				{#if item.lines?.length}
					<ul>
						{#each item.lines as line (line)}
							<li>{line}</li>
						{/each}
					</ul>
				{/if}
				<CopyField value={item.command} label="Run on the server" />
				<p class="meta">
					Expires {when(item.expires_at)}
					{#if item.plan_hash}<span>Plan {item.plan_hash}</span>{/if}
				</p>
			</Card>
		{/each}
	</div>
{/if}

<style>
	.list {
		display: grid;
		gap: 1rem;
	}

	ul {
		margin: 0 0 0.85rem;
		padding-left: 1.1rem;
	}

	li + li {
		margin-top: 0.25rem;
	}

	.meta {
		margin: 0.75rem 0 0;
		color: var(--muted);
		font-size: 0.85rem;
	}

	.meta span {
		margin-left: 0.75rem;
		font-family: var(--mono);
	}
</style>
