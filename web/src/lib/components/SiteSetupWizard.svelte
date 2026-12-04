<script lang="ts">
	import Card from './Card.svelte';
	import Icon from './Icon.svelte';
	import { getSite } from '#lib/site/context.svelte.ts';
	import { request, errorMessage } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { setupDoneKey } from '#lib/siteNav.ts';
	import { overview } from '#lib/stores/overview.svelte.ts';
	import { goto } from '$app/navigation';

	type Mode = 'static' | 'spa-api' | 'ssr';
	type RuntimePick = 'node' | 'binary';

	type Props = {
		ondone?: () => void;
	};

	let { ondone }: Props = $props();

	const site = getSite();

	let mode = $state<Mode>('static');
	let runtime = $state<RuntimePick>('node');
	let rootAck = $state(false);
	let busy = $state(false);

	function markDone() {
		try {
			localStorage.setItem(setupDoneKey(site.name), '1');
		} catch {
			/* ignore */
		}
	}

	async function createStub(prefix: string) {
		const r = await request<{ route?: { name?: string } }>(site.path('/routes'), {
			method: 'POST',
			json: {
				path: prefix, handler: 'app',
				websocket: true
			}
		});
		if (!r.ok) {
			toasts.error(r.data.error || 'Could not create serving path');
			return null;
		}
		const id = r.data.route?.name;
		if (!id) {
			toasts.error('Serving path created without id');
			return null;
		}
		const payload: Record<string, unknown> =
			runtime === 'node'
				? { exec: 'server.js', runtime: { kind: 'node', version: '22' } }
				: { exec: './server', runtime: { clear: true, kind: '' } };
		const pr = await request(site.path(`/routes/${id}`), { method: 'PATCH', json: payload });
		if (!pr.ok) {
			toasts.error(pr.data.error || 'Could not set runtime on stub');
		}
		if (mode === 'spa-api') {
			const spa = await request(site.path('/routes/web'), {
				method: 'PATCH',
				json: { spa_fallback: true }
			});
			if (!spa.ok) {
				toasts.error(spa.data.error || 'Could not enable SPA fallback');
			}
		}
		return id;
	}

	async function finish() {
		if (mode === 'ssr' && !rootAck) {
			toasts.error('Confirm that public/ will not be served');
			return;
		}
		busy = true;
		try {
			if (mode === 'static') {
				markDone();
				const spa = await request(site.path('/routes/web'), {
					method: 'PATCH',
					json: { spa_fallback: true }
				});
				if (!spa.ok) {
					toasts.error(spa.data.error || 'Could not enable SPA fallback');
				}
				toasts.success('Site ready for static files');
				ondone?.();
				await goto(site.href('/files'));
				return;
			}
			const prefix = mode === 'ssr' ? '/' : '/api';
			const id = await createStub(prefix);
			if (!id) return;
			markDone();
			void overview.refresh();
			toasts.success(
				mode === 'ssr'
					? `SSR stub ready (path /, id ${id}) — deploy via CI`
					: `API stub ready (path /api, id ${id}) — deploy via CI`
			);
			ondone?.();
			await goto(site.href('/api'));
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	function skip() {
		markDone();
		ondone?.();
	}
</script>

<Card
	title="App setup"
	description="How should this site serve traffic? You can change this later under Serving paths."
>
	<div class="modes" role="radiogroup" aria-label="Site setup">
		<label class={['mode', mode === 'static' && 'on']}>
			<input type="radio" name="setup-mode" value="static" bind:group={mode} disabled={busy} />
			<Icon name="file" size={18} />
			<span>
				<strong>Static</strong>
				<small>SPA or static export — files in public/</small>
			</span>
		</label>
		<label class={['mode', mode === 'spa-api' && 'on']}>
			<input type="radio" name="setup-mode" value="spa-api" bind:group={mode} disabled={busy} />
			<Icon name="server" size={18} />
			<span>
				<strong>Static + API</strong>
				<small>Keep public/ and add a process on /api</small>
			</span>
		</label>
		<label class={['mode', mode === 'ssr' && 'on']}>
			<input type="radio" name="setup-mode" value="ssr" bind:group={mode} disabled={busy} />
			<Icon name="rocket" size={18} />
			<span>
				<strong>SSR / fullstack</strong>
				<small>Process serves the whole host (e.g. Next) — path /</small>
			</span>
		</label>
	</div>

	{#if mode !== 'static'}
		<label class="wbr-field">
			<span>Process runtime</span>
			<select bind:value={runtime} disabled={busy}>
				<option value="node">Node</option>
				<option value="binary">Linux binary</option>
			</select>
			<span class="hint">Creates a named stub. Replace the artifact with GitHub Actions (kind: api).</span>
		</label>
	{/if}

	{#if mode === 'ssr'}
		<div class="warn" role="alert">
			<p>
				This process will handle <strong>all</strong> requests for this hostname. Files under
				<code>public/</code> will <strong>not</strong> be served until you remove or change this path.
				For a SPA plus API, choose <strong>Static + API</strong> instead.
			</p>
			<label class="ack">
				<input type="checkbox" bind:checked={rootAck} disabled={busy} />
				<span>I understand public/ will not be served</span>
			</label>
		</div>
	{/if}

	<div class="actions">
		<button type="button" class="wbr-btn wbr-btn-ghost" disabled={busy} onclick={skip}>Skip for now</button>
		<button
			type="button"
			class="wbr-btn"
			disabled={busy || (mode === 'ssr' && !rootAck)}
			onclick={() => void finish()}
		>
			<Icon name="check" size={15} />
			{busy ? 'Setting up…' : 'Continue'}
		</button>
	</div>
</Card>

<style>
	.modes {
		display: grid;
		gap: 0.6rem;
		margin-bottom: 1rem;
	}

	.mode {
		position: relative;
		display: flex;
		gap: 0.65rem;
		align-items: flex-start;
		padding: 0.75rem 0.85rem;
		border: 1px solid var(--border-strong);
		border-radius: var(--radius);
		cursor: pointer;
		color: var(--muted);
	}

	.mode:hover {
		border-color: var(--accent);
	}

	.mode.on {
		border-color: var(--accent);
		background: var(--accent-soft);
		color: var(--accent);
		box-shadow: 0 0 0 1px var(--accent);
	}

	.mode input {
		position: absolute;
		opacity: 0;
		pointer-events: none;
	}

	.mode span {
		display: grid;
		gap: 0.15rem;
	}

	.mode strong {
		color: var(--text);
		font-size: 0.92rem;
	}

	.mode small {
		font-size: 0.78rem;
		line-height: 1.35;
		color: var(--muted);
	}

	.warn {
		margin: 0.75rem 0 1rem;
		padding: 0.75rem 0.85rem;
		border-radius: var(--radius);
		border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--border-strong));
		background: color-mix(in srgb, var(--danger) 8%, var(--surface));
		font-size: 0.86rem;
		line-height: 1.45;
		color: var(--text);
	}

	.warn p {
		margin: 0 0 0.65rem;
	}

	.ack {
		display: flex;
		gap: 0.5rem;
		align-items: flex-start;
		cursor: pointer;
		font-size: 0.86rem;
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		justify-content: flex-end;
	}
</style>
