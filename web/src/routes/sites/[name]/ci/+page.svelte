<script lang="ts">
	import { onMount } from 'svelte';
	import Card from '#lib/components/Card.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import CopyField from '#lib/components/CopyField.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import { getSite } from '#lib/site/context.svelte.ts';
	import { request, errorMessage } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { confirmDialog } from '#lib/stores/confirm.svelte.ts';

	const site = getSite();

	type TokenRow = {
		id: string;
		name: string;
		site: string;
		scopes: string[];
		created_at: string;
		last_used_at?: string;
		expires_at?: string;
	};

	type BackendRow = { id?: string; prefix?: string; enabled?: boolean };

	let tokens = $state.raw<TokenRow[]>([]);
	let backends = $state.raw<BackendRow[]>([]);
	let loading = $state(true);
	let createBusy = $state(false);
	let tokenName = $state('github-actions');
	let expiresDays = $state(0);
	let plaintext = $state('');
	let panelHint = $state('https://panel.example.com');

	let workflowSnippet = $derived.by(() => {
		const lines = [
			'name: deploy',
			'on:',
			'  push:',
			'    branches: [main]',
			'jobs:',
			'  deploy:',
			'    runs-on: ubuntu-latest',
			'    steps:',
			'      - uses: actions/checkout@v4',
			'      # build your artifact(s) here, then:'
		];
		if (site.isApp) {
			const rt = site.site?.runtime;
			const kind = rt?.kind === 'node' ? 'node' : 'binary';
			lines.push(
				'      - uses: weborpanel/deploy-action@v1',
				'        with:',
				`          panel-url: \${{ vars.WEBOR_PANEL_URL }}`,
				`          token: \${{ secrets.WEBOR_TOKEN }}`,
				`          site: ${site.name}`,
				`          kind: ${kind}`,
				`          path: ${kind === 'binary' ? 'bin/server' : './'}`
			);
			return lines.join('\n');
		}
		// New sites: static files + optional serving paths (kind: api).
		lines.push(
			'      - uses: weborpanel/deploy-action@v1',
			'        with:',
			`          panel-url: \${{ vars.WEBOR_PANEL_URL }}`,
			`          token: \${{ secrets.WEBOR_TOKEN }}`,
			`          site: ${site.name}`,
			'          kind: static',
			'          path: dist'
		);
		for (const b of backends) {
			if (!b.id) continue;
			lines.push(
				`      # serving path ${b.prefix || '/'} → backend-id ${b.id}`,
				'      - uses: weborpanel/deploy-action@v1',
				'        with:',
				`          panel-url: \${{ vars.WEBOR_PANEL_URL }}`,
				`          token: \${{ secrets.WEBOR_TOKEN }}`,
				`          site: ${site.name}`,
				'          kind: api',
				`          backend-id: ${b.id}`,
				'          path: ./api-build'
			);
		}
		if (backends.length === 0) {
			lines.push(
				'      # After adding a serving path, also deploy with kind: api and backend-id'
			);
		}
		return lines.join('\n');
	});

	let snippetHint = $derived(
		site.isApp
			? 'Grandfathered app site — kind node/binary'
			: backends.length > 0
				? `static + ${backends.length} serving path(s)`
				: 'kind: static (add serving paths for kind: api)'
	);

	async function loadTokens() {
		loading = true;
		try {
			const r = await request<{ tokens?: TokenRow[] }>(site.path('/tokens'));
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not load tokens');
				return;
			}
			tokens = r.data.tokens || [];
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			loading = false;
		}
	}

	async function loadBackends() {
		if (site.isApp) {
			backends = [];
			return;
		}
		try {
			const r = await request<{ backends?: BackendRow[] }>(site.path('/backends'));
			if (r.ok) {
				backends = (r.data.backends || []).filter((b) => b.enabled !== false && b.id);
			}
		} catch {
			/* non-fatal */
		}
	}

	async function loadPanelHint() {
		try {
			const r = await request<{ domain?: string; port?: number }>('/api/panel');
			if (r.ok && r.data.domain) {
				panelHint = `https://${r.data.domain}`;
			}
		} catch {
			/* ignore */
		}
	}

	async function createToken(e: SubmitEvent) {
		e.preventDefault();
		createBusy = true;
		plaintext = '';
		try {
			const body: Record<string, unknown> = { name: tokenName.trim() || 'ci' };
			if (expiresDays > 0) body.expires_in_days = expiresDays;
			const r = await request<{ token?: string }>(site.path('/tokens'), {
				method: 'POST',
				json: body
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not create token');
				return;
			}
			plaintext = r.data.token || '';
			toasts.success('Token created — copy it now');
			await loadTokens();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			createBusy = false;
		}
	}

	async function revoke(id: string, name: string) {
		const ok = await confirmDialog({
			title: 'Revoke deploy token?',
			message: `${name} will stop working in GitHub Actions immediately.`,
			confirmLabel: 'Revoke',
			danger: true
		});
		if (!ok) return;
		try {
			const r = await request(site.path(`/tokens/${encodeURIComponent(id)}`), { method: 'DELETE' });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not revoke');
				return;
			}
			toasts.success('Token revoked');
			if (plaintext) plaintext = '';
			await loadTokens();
		} catch (e) {
			toasts.error(errorMessage(e));
		}
	}

	function fmtDate(s?: string) {
		if (!s) return '—';
		try {
			return new Date(s).toLocaleString();
		} catch {
			return s;
		}
	}

	onMount(() => {
		void loadTokens();
		void loadBackends();
		void loadPanelHint();
	});
</script>

<section class="ci">
	<p class="lead wbr-muted">
		Mint a site-scoped token for GitHub Actions. CI never creates sites or serving paths — set those up in the
		panel first, then ship artifacts with <code>weborpanel/deploy-action</code>.
	</p>

	<div class="grid">
		<Card title="Deploy tokens" description="Shown once at create; revoke anytime">
			<form class="create" onsubmit={createToken}>
				<label>
					<span>Name</span>
					<input class="wbr-input" bind:value={tokenName} placeholder="github-actions" disabled={createBusy} />
				</label>
				<label>
					<span>Expires (days, 0 = never)</span>
					<input
						class="wbr-input"
						type="number"
						min="0"
						max="3650"
						bind:value={expiresDays}
						disabled={createBusy}
					/>
				</label>
				<button class="wbr-btn" type="submit" disabled={createBusy}>
					<Icon name="rocket" size={15} />
					{createBusy ? 'Creating…' : 'Create token'}
				</button>
			</form>

			{#if plaintext}
				<div class="once" role="status">
					<p class="warn">Copy this token now — it will not be shown again.</p>
					<CopyField label="WEBOR_TOKEN" value={plaintext} secret />
					<p class="hint wbr-muted">
						Also set repository variable <code>WEBOR_PANEL_URL</code> to your panel URL (e.g.
						<code>{panelHint}</code>).
					</p>
				</div>
			{/if}

			{#if loading}
				<div class="list"><Skeleton height="3rem" /><Skeleton height="3rem" /></div>
			{:else if tokens.length === 0}
				<EmptyState
					icon="rocket"
					title="No deploy tokens"
					description="Create one to paste into GitHub Actions secrets."
				/>
			{:else}
				<ul class="list">
					{#each tokens as t (t.id)}
						<li>
							<div class="meta">
								<strong>{t.name}</strong>
								<span class="wbr-muted scopes">{t.scopes?.join(', ') || '—'}</span>
								<span class="wbr-muted">created {fmtDate(t.created_at)}</span>
								{#if t.last_used_at}
									<span class="wbr-muted">last used {fmtDate(t.last_used_at)}</span>
								{/if}
							</div>
							<button type="button" class="wbr-btn wbr-btn-ghost danger" onclick={() => revoke(t.id, t.name)}>
								Revoke
							</button>
						</li>
					{/each}
				</ul>
			{/if}
		</Card>

		<Card title="Workflow snippet" description={snippetHint}>
			<pre class="snippet">{workflowSnippet}</pre>
			<CopyField label="workflow" value={workflowSnippet} />
			<ul class="notes wbr-muted">
				<li><code>kind: static</code> — upload into <code>public/</code></li>
				<li>
					<code>kind: api</code> — serving path process (needs <code>backend-id</code> from Serving paths)
				</li>
				{#if site.isApp}
					<li>
						<code>kind: node</code> / <code>binary</code> — legacy app sites only (prefer migrating to a
						serving path)
					</li>
				{/if}
				<li>Missing site or kind mismatch fails the job — sites are never auto-created.</li>
			</ul>
		</Card>
	</div>
</section>

<style>
	.ci {
		display: grid;
		gap: 1.25rem;
	}

	.lead {
		margin: 0;
		max-width: 42rem;
		line-height: 1.45;
	}

	.grid {
		display: grid;
		gap: 1.25rem;
		grid-template-columns: repeat(auto-fit, minmax(18rem, 1fr));
		align-items: start;
	}

	.create {
		display: grid;
		gap: 0.75rem;
		margin-bottom: 1rem;
	}

	.create label {
		display: grid;
		gap: 0.35rem;
		font-size: 0.85rem;
	}

	.once {
		display: grid;
		gap: 0.5rem;
		padding: 0.85rem;
		margin-bottom: 1rem;
		border: 1px solid var(--border);
		background: var(--surface-2);
		border-radius: var(--radius-sm);
	}

	.warn {
		margin: 0;
		font-weight: 600;
		color: var(--warn);
	}

	.hint {
		margin: 0;
		font-size: 0.85rem;
	}

	.list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0.65rem;
	}

	.list li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.75rem;
		padding: 0.65rem 0;
		border-top: 1px solid var(--border);
	}

	.meta {
		display: grid;
		gap: 0.15rem;
		min-width: 0;
	}

	.scopes {
		font-size: 0.8rem;
		font-family: var(--mono);
	}

	.danger {
		color: var(--danger);
	}

	.snippet {
		margin: 0 0 0.75rem;
		padding: 0.85rem;
		overflow: auto;
		font-size: 0.78rem;
		line-height: 1.4;
		font-family: var(--mono);
		color: var(--text);
		background: var(--surface-3);
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		max-height: 18rem;
	}

	.notes {
		margin: 0.85rem 0 0;
		padding-left: 1.1rem;
		display: grid;
		gap: 0.35rem;
		font-size: 0.85rem;
	}
</style>
