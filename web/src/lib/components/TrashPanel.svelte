<script lang="ts">
	import { onMount } from 'svelte';
	import Icon from './Icon.svelte';
	import Skeleton from './Skeleton.svelte';
	import EmptyState from './EmptyState.svelte';
	import { request, errorMessage, sitePath } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { confirmDialog } from '#lib/stores/confirm.svelte.ts';
	import { formatBytes } from '#lib/format.ts';

	type TrashItem = {
		id: string;
		tree: string;
		orig_path: string;
		name: string;
		type: 'file' | 'dir';
		size: number;
		deleted_at: number;
		expires_at: number;
	};

	type BatchResult = { id?: string; path?: string; ok: boolean; error?: string };

	type Props = {
		siteName: string;
		/** Called after items are restored so the file listing can refresh. */
		onrestored?: () => void;
		/** Reports the item count so the parent can badge the Trash tab. */
		oncount?: (n: number) => void;
	};

	let { siteName, onrestored, oncount }: Props = $props();

	let items = $state.raw<TrashItem[]>([]);
	let loading = $state(true);
	let loadError = $state('');
	let busy = $state(false);
	let selected = $state.raw<string[]>([]);
	let totalBytes = $state(0);
	let maxBytes = $state(0);
	let retentionDays = $state(30);

	const selectedSet = $derived(new Set(selected));
	const allSelected = $derived(items.length > 0 && selected.length === items.length);
	const usedPct = $derived(maxBytes > 0 ? Math.min(100, (totalBytes / maxBytes) * 100) : 0);

	async function load() {
		loading = true;
		loadError = '';
		try {
			const r = await request<{
				items?: TrashItem[];
				total_bytes?: number;
				max_bytes?: number;
				retention_days?: number;
			}>(sitePath(siteName, '/fs/trash'));
			if (!r.ok) {
				loadError = r.data.error || 'Could not load trash';
				items = [];
				return;
			}
			items = r.data.items ?? [];
			totalBytes = r.data.total_bytes ?? 0;
			maxBytes = r.data.max_bytes ?? 0;
			retentionDays = r.data.retention_days ?? 30;
			const live = new Set(items.map((i) => i.id));
			selected = selected.filter((id) => live.has(id));
			oncount?.(items.length);
		} catch (e) {
			loadError = errorMessage(e);
			items = [];
		} finally {
			loading = false;
		}
	}

	function toggleAll() {
		selected = allSelected ? [] : items.map((i) => i.id);
	}

	function toggleOne(id: string, checked: boolean) {
		selected = checked ? [...new Set([...selected, id])] : selected.filter((x) => x !== id);
	}

	function expiresIn(ts: number) {
		const secs = ts - Date.now() / 1000;
		if (secs <= 0) return 'soon';
		const days = Math.floor(secs / 86400);
		if (days >= 1) return `${days} day${days === 1 ? '' : 's'}`;
		const hours = Math.max(1, Math.floor(secs / 3600));
		return `${hours} hour${hours === 1 ? '' : 's'}`;
	}

	function summarize(results: BatchResult[] | undefined) {
		const list = results ?? [];
		const failed = list.filter((r) => !r.ok);
		return { ok: list.length - failed.length, failed, firstError: failed[0]?.error };
	}

	async function restore(ids: string[]) {
		if (!ids.length) return;
		busy = true;
		try {
			const r = await request<{ results?: BatchResult[] }>(sitePath(siteName, '/fs/trash/restore'), {
				method: 'POST',
				json: { ids }
			});
			const s = summarize(r.data.results);
			if (!r.ok && s.ok === 0) {
				toasts.error(r.data.error || 'Restore failed');
			} else if (s.failed.length) {
				toasts.error(`Restored ${s.ok}, ${s.failed.length} failed: ${s.firstError}`);
			} else {
				toasts.success(s.ok === 1 ? 'Restored 1 item' : `Restored ${s.ok} items`);
			}
			if (s.ok > 0) onrestored?.();
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	async function purge(ids: string[]) {
		if (!ids.length) return;
		const ok = await confirmDialog({
			title: ids.length === 1 ? 'Delete forever?' : `Delete ${ids.length} items forever?`,
			message: 'These items will be permanently removed. This cannot be undone.',
			confirmLabel: 'Delete forever',
			danger: true
		});
		if (!ok) return;
		busy = true;
		try {
			const r = await request<{ results?: BatchResult[] }>(sitePath(siteName, '/fs/trash/purge'), {
				method: 'POST',
				json: { ids }
			});
			const s = summarize(r.data.results);
			if (!r.ok && s.ok === 0) toasts.error(r.data.error || 'Delete failed');
			else if (s.failed.length) toasts.error(`Deleted ${s.ok}, ${s.failed.length} failed: ${s.firstError}`);
			else toasts.success('Deleted permanently');
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	async function emptyAll() {
		if (!items.length) return;
		const ok = await confirmDialog({
			title: 'Empty trash?',
			message: `All ${items.length} item${items.length === 1 ? '' : 's'} will be permanently removed. This cannot be undone.`,
			confirmLabel: 'Empty trash',
			danger: true
		});
		if (!ok) return;
		busy = true;
		try {
			const r = await request(sitePath(siteName, '/fs/trash/empty'), { method: 'POST' });
			if (!r.ok) toasts.error(r.data.error || 'Could not empty trash');
			else toasts.success('Trash emptied');
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	onMount(() => {
		void load();
	});
</script>

<div class="trash">
	<p class="banner" role="note">
		<Icon name="info" size={14} />
		<span>
			Deleted files stay here for {retentionDays} days, then are removed automatically. Logs are never
			moved to trash.
		</span>
	</p>

	<div class="bar">
		<div class="usage" title={`${formatBytes(totalBytes)} of ${formatBytes(maxBytes)} used`}>
			<span class="usage-label">{formatBytes(totalBytes)} of {formatBytes(maxBytes)}</span>
			<span class="meter"><span class="fill" style={`width:${usedPct}%`}></span></span>
		</div>
		<div class="actions">
			<button
				type="button"
				class="wbr-btn wbr-btn-ghost sm"
				disabled={busy || loading}
				onclick={() => load()}
				aria-label="Refresh trash"
			>
				<Icon name="refresh" size={14} />
			</button>
			{#if selected.length}
				<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => restore(selected)}>
					<Icon name="refresh" size={14} /> Restore ({selected.length})
				</button>
				<button type="button" class="wbr-btn wbr-btn-ghost sm danger" disabled={busy} onclick={() => purge(selected)}>
					<Icon name="trash" size={14} /> Delete forever
				</button>
			{/if}
			<button
				type="button"
				class="wbr-btn wbr-btn-ghost sm danger"
				disabled={busy || loading || items.length === 0}
				onclick={emptyAll}
			>
				Empty trash
			</button>
		</div>
	</div>

	{#if loadError}
		<p class="wbr-error" role="alert">{loadError}</p>
	{/if}

	{#if loading && items.length === 0}
		<Skeleton lines={4} />
	{:else if items.length === 0}
		<EmptyState icon="trash" title="Trash is empty" description="Deleted files and folders appear here so you can restore them." />
	{:else}
		<table class="listing">
			<thead>
				<tr>
					<th class="check">
						<input
							type="checkbox"
							checked={allSelected}
							indeterminate={selected.length > 0 && !allSelected}
							onchange={toggleAll}
							aria-label="Select all"
						/>
					</th>
					<th>Name</th>
					<th>Original location</th>
					<th class="date">Deleted</th>
					<th class="num">Size</th>
					<th class="date">Expires in</th>
					<th class="acts"></th>
				</tr>
			</thead>
			<tbody>
				{#each items as it (it.id)}
					<tr class={['row', selectedSet.has(it.id) && 'sel']}>
						<td class="check">
							<input
								type="checkbox"
								checked={selectedSet.has(it.id)}
								onchange={(ev) => toggleOne(it.id, (ev.currentTarget as HTMLInputElement).checked)}
								aria-label={`Select ${it.name}`}
							/>
						</td>
						<td class="name">
							<Icon name={it.type === 'dir' ? 'folder' : 'file'} size={15} />
							<span>{it.name}</span>
						</td>
						<td class="orig"><code>{it.tree}/{it.orig_path}</code></td>
						<td class="date">{new Date(it.deleted_at * 1000).toLocaleString()}</td>
						<td class="num">{formatBytes(it.size)}</td>
						<td class="date">{expiresIn(it.expires_at)}</td>
						<td class="acts">
							<button type="button" class="icon-btn" title="Restore" disabled={busy} onclick={() => restore([it.id])}>
								<Icon name="refresh" size={14} />
							</button>
							<button
								type="button"
								class="icon-btn danger"
								title="Delete forever"
								disabled={busy}
								onclick={() => purge([it.id])}
							>
								<Icon name="trash" size={14} />
							</button>
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
</div>

<style>
	.banner {
		display: flex;
		gap: 0.5rem;
		align-items: flex-start;
		margin: 0 0 0.85rem;
		padding: 0.6rem 0.8rem;
		border-radius: var(--radius-sm);
		background: var(--info-soft);
		color: var(--text);
		font-size: 0.86rem;
	}

	.banner :global(svg) {
		flex-shrink: 0;
		margin-top: 0.15rem;
		color: var(--info);
	}

	.bar {
		display: flex;
		flex-wrap: wrap;
		gap: 0.6rem;
		align-items: center;
		justify-content: space-between;
		margin-bottom: 0.75rem;
	}

	.usage {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		font-size: 0.82rem;
		color: var(--muted);
	}

	.meter {
		display: inline-block;
		width: 7rem;
		height: 0.4rem;
		border-radius: 999px;
		background: var(--surface-3);
		overflow: hidden;
	}

	.fill {
		display: block;
		height: 100%;
		background: var(--accent);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.35rem;
		align-items: center;
	}

	.danger {
		color: var(--danger);
	}

	.listing {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.9rem;
	}

	.listing th,
	.listing td {
		text-align: left;
		padding: 0.45rem 0.35rem;
		border-bottom: 1px solid var(--border);
	}

	.listing th {
		font-size: 0.75rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--muted);
	}

	.listing tr.sel {
		background: var(--accent-soft);
	}

	.check {
		width: 1.75rem;
	}

	td.name {
		display: table-cell;
		font-weight: 700;
	}

	td.name :global(svg) {
		vertical-align: -2px;
		margin-right: 0.45rem;
	}

	.orig code {
		font-size: 0.8rem;
		color: var(--muted);
		overflow-wrap: anywhere;
	}

	.num,
	.date {
		white-space: nowrap;
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}

	.acts {
		text-align: right;
		white-space: nowrap;
	}

	.icon-btn {
		background: none;
		border: 0;
		padding: 0.3rem;
		border-radius: var(--radius-sm);
		color: var(--muted);
		cursor: pointer;
	}

	.icon-btn:hover:not(:disabled) {
		background: var(--surface-3);
		color: var(--text);
	}

	.icon-btn.danger:hover:not(:disabled) {
		background: var(--danger-soft);
		color: var(--danger);
	}

	.icon-btn:disabled {
		opacity: 0.5;
		cursor: default;
	}
</style>
