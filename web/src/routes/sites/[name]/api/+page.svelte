<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import Card from '#lib/components/Card.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import FileDrop from '#lib/components/FileDrop.svelte';
	import EntryPicker from '#lib/components/EntryPicker.svelte';
	import ApiSetupWizard from '#lib/components/ApiSetupWizard.svelte';
	import ApiLogPanel from '#lib/components/ApiLogPanel.svelte';
	import CopyField from '#lib/components/CopyField.svelte';
	import { getSite } from '#lib/site/context.svelte.ts';
	import { request, errorMessage } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { confirmDialog } from '#lib/stores/confirm.svelte.ts';
	import { overview } from '#lib/stores/overview.svelte.ts';
	import { formatBytes } from '#lib/format.ts';

	const site = getSite();
	const MAX_BACKENDS = 8;
	const ENV_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

	type RuntimeMode = 'binary' | 'node' | 'custom';
	type ArtifactKind = 'zip' | 'binary';
	type DetailTab = 'service' | 'artifact' | 'files' | 'runtime' | 'settings' | 'environment' | 'logs';
	type EnvKey = { name: string; set?: boolean };
	type FsEntry = { name: string; type: string; size?: number; mtime?: number };
	type RouteInfo = {
		enabled?: boolean;
		name?: string;
		path?: string;
		handler?: string;
		paths?: string[];
		websocket?: boolean;
		strip_prefix?: boolean;
		spa_fallback?: boolean;
		exec?: string;
		port?: number;
		listen?: string;
		active?: boolean;
		dir?: string;
		unit?: string;
		runtime?: { kind?: string; version?: string; command?: string };
		persist?: string[];
	};
	type StaticRootInfo = {
		path?: string;
		dir?: string;
		serving?: boolean;
		spa_fallback?: boolean;
	};

	let backends = $state.raw<RouteInfo[]>([]);
	let staticRoot = $state.raw<StaticRootInfo | null>(null);
	let selectedId = $state('');
	let loading = $state(true);
	let loadError = $state('');
	let busy = $state(false);
	let spaBusy = $state(false);
	let saving = $state(false);
	let savingRun = $state(false);
	let deploying = $state(false);
	let showAdd = $state(false);
	let detailTab = $state<DetailTab>('artifact');

	let prefix = $state('/api');
	let detailLogUnit = $state('');
	let restarting = $state(false);
	let extraPaths = $state('');
	let websocket = $state(true);
	let stripPrefix = $state(false);
	let spaFallback = $state(false);
	let persistPaths = $state('');
	let upload = $state<File | null>(null);
	let artifactKind = $state<ArtifactKind>('binary');
	let showPicker = $state(false);
	let fsCwd = $state('');
	let fsEntries = $state.raw<FsEntry[]>([]);
	let fsLoading = $state(false);
	let fsError = $state('');

	let runtimeMode = $state<RuntimeMode>('binary');
	let nodeVersion = $state('22');
	let nodeCommand = $state('');
	let entry = $state('./server');
	let nodeChoices = $state.raw<{ id: string; label: string }[]>([]);

	let envKeys = $state.raw<EnvKey[]>([]);
	let envInjected = $state.raw<string[]>(['HOST', 'PORT', 'WBR_PORT']);
	let envLoading = $state(false);
	let envError = $state('');
	let envLoaded = $state(false);
	let envRevealed = $state.raw<Record<string, string>>({});
	let envRevealBusy = $state('');
	let envReplaceKey = $state('');
	let envReplaceValue = $state('');
	let envNewKey = $state('');
	let envNewValue = $state('');
	let envBusy = $state(false);

	let selected = $derived(backends.find((b) => b.name === selectedId) ?? null);
	let wantEnvironmentTab = $derived(page.url.searchParams.get('tab') === 'environment');
	let selectedListen = $derived(
		selected?.listen || (selected?.port != null ? `127.0.0.1:${selected.port}` : '—')
	);
	let selectedPortLabel = $derived(selected?.port != null ? String(selected.port) : '—');
	let isNode = $derived(runtimeMode === 'node' || runtimeMode === 'custom');
	let atCap = $derived(backends.length >= MAX_BACKENDS);
	let isStaticSelected = $derived((selected?.handler ?? 'app') === 'static');
	let isRootSelected = $derived(
		(selected?.path || '') === '/' && (selected?.handler ?? 'app') === 'app'
	);
	let isRootPrefix = $derived((prefix.trim() || '/api') === '/');
	let staticRootDir = $derived(staticRoot?.dir || 'public/');
	let spaFallbackOn = $derived(!!staticRoot?.spa_fallback);
	let selectedPublicUrl = $derived.by(() => {
		const p = (selected?.path || '/api').replace(/\/$/, '') || '';
		return p === '' || p === '/' ? `https://${site.name}` : `https://${site.name}${p}`;
	});
	let preferExt = $derived(isNode ? ['.js', '.mjs', '.cjs'] : ([] as string[]));
	let fsListUrl = $derived(selected?.name ? site.path(`/routes/${selected.name}/fs`) : '');
	let selectedDir = $derived(selected?.dir || (selected?.name ? `apis/${selected.name}` : 'apis/…'));
	let selectedWorkDir = $derived.by(() => {
		const dir = selectedDir.replace(/\/$/, '') || selectedDir;
		return `${dir}/`;
	});
	let detailLogOptions = $derived.by(() => {
		if (!selected?.name) return [];
		const opts = [{ value: `api:${selected.name}`, label: 'This path' }];
		if (backends.length > 1) opts.push({ value: 'apis', label: 'All paths' });
		return opts;
	});

	function defaultEntry(mode: RuntimeMode): string {
		return mode === 'binary' ? './server' : 'server.js';
	}

	function defaultArtifact(mode: RuntimeMode): ArtifactKind {
		return mode === 'binary' ? 'binary' : 'zip';
	}

	function isStaticRoute(b: RouteInfo | null | undefined): boolean {
		return (b?.handler ?? 'app') === 'static';
	}

	function runtimeBadge(b: RouteInfo): string {
		if (isStaticRoute(b)) return 'static';
		const r = b.runtime;
		if (r?.command) return 'custom';
		if (r?.kind === 'node') return 'node';
		return 'binary';
	}

	function parseExtraPaths(raw: string): string[] {
		return raw
			.split(',')
			.map((p) => p.trim())
			.filter(Boolean);
	}

	function syncForm(b: RouteInfo | null) {
		showPicker = false;
		upload = null;
		if (!b?.enabled) {
			prefix = '/api';
			extraPaths = '';
			websocket = true;
			stripPrefix = false;
			spaFallback = false;
			runtimeMode = 'binary';
			entry = './server';
			nodeCommand = '';
			nodeVersion = '22';
			artifactKind = 'binary';
			return;
		}
		prefix = b.path || '/api';
		const primary = (b.path || '/api').replace(/\/$/, '') || '/api';
		extraPaths = (b.paths || [])
			.filter((p) => {
				const n = p.replace(/\/$/, '') || '/';
				return n !== primary;
			})
			.join(', ');
		websocket = b.websocket ?? true;
		stripPrefix = b.strip_prefix ?? false;
		spaFallback = b.spa_fallback ?? false;
		persistPaths = (b.persist || []).join(', ');
		const r = b.runtime;
		if (r?.command) {
			runtimeMode = 'custom';
			nodeCommand = r.command;
		} else if (r?.kind === 'node') {
			runtimeMode = 'node';
			nodeVersion = r.version || '22';
		} else {
			runtimeMode = 'binary';
		}
		entry = b.exec || defaultEntry(runtimeMode);
		artifactKind = defaultArtifact(runtimeMode);
	}

	function preferredDetailTab(): DetailTab {
		return wantEnvironmentTab ? 'environment' : 'artifact';
	}

	function selectRoute(id: string) {
		selectedId = id;
		const b = backends.find((x) => x.name === id) ?? null;
		syncForm(b);
		detailLogUnit = id ? `api:${id}` : '';
		detailTab = preferredDetailTab();
		fsCwd = '';
		fsEntries = [];
		fsError = '';
	}

	function fsJoin(dir: string, name: string): string {
		if (!dir) return name;
		return `${dir.replace(/\/$/, '')}/${name}`;
	}

	function fsParent(path: string): string {
		const parts = path.split('/').filter(Boolean);
		parts.pop();
		return parts.join('/');
	}

	async function loadFs(path = fsCwd) {
		if (!fsListUrl) return;
		fsLoading = true;
		fsError = '';
		try {
			const q = path ? `?path=${encodeURIComponent(path)}` : '';
			const r = await request<{ entries?: FsEntry[]; error?: string }>(`${fsListUrl}${q}`);
			if (!r.ok) {
				fsError = r.data.error || 'Could not list files';
				fsEntries = [];
				return;
			}
			fsCwd = path;
			const list = r.data.entries ?? [];
			list.sort((a, b) => {
				if (a.type !== b.type) return a.type === 'dir' ? -1 : 1;
				return a.name.localeCompare(b.name);
			});
			fsEntries = list;
		} catch (e) {
			fsError = errorMessage(e);
			fsEntries = [];
		} finally {
			fsLoading = false;
		}
	}

	function openFilesTab() {
		detailTab = 'files';
		void loadFs('');
	}

	function openEnvironmentTab() {
		detailTab = 'environment';
		void loadEnv();
	}

	function clearEnvSecrets() {
		envRevealed = {};
		envReplaceKey = '';
		envReplaceValue = '';
		envNewValue = '';
	}

	async function loadEnv() {
		envLoading = true;
		envError = '';
		clearEnvSecrets();
		try {
			const r = await request<{ keys?: EnvKey[]; injected?: string[] }>(site.path('/env'));
			if (!r.ok) {
				envError = r.data.error || 'Could not load environment';
				envKeys = [];
				envLoaded = false;
				return;
			}
			envKeys = (r.data.keys ?? []).filter((k) => k.name);
			if (r.data.injected?.length) envInjected = r.data.injected;
			envLoaded = true;
		} catch (e) {
			envError = errorMessage(e);
			envKeys = [];
			envLoaded = false;
		} finally {
			envLoading = false;
		}
	}

	async function revealEnv(key: string) {
		envRevealBusy = key;
		try {
			const r = await request<{ name?: string; value?: string }>(
				site.path(`/env/${encodeURIComponent(key)}`)
			);
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not reveal value');
				return;
			}
			envRevealed = { ...envRevealed, [key]: r.data.value ?? '' };
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			envRevealBusy = '';
		}
	}

	function hideEnv(key: string) {
		const next = { ...envRevealed };
		delete next[key];
		envRevealed = next;
	}

	function beginReplace(key: string) {
		envReplaceKey = key;
		envReplaceValue = '';
	}

	function cancelReplace() {
		envReplaceKey = '';
		envReplaceValue = '';
	}

	async function putEnv(key: string, value: string) {
		envBusy = true;
		try {
			const r = await request(site.path(`/env/${encodeURIComponent(key)}`), {
				method: 'PUT',
				json: { value }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not save variable');
				return false;
			}
			toasts.success('Saved. Running processes restart.');
			await loadEnv();
			return true;
		} catch (e) {
			toasts.error(errorMessage(e));
			return false;
		} finally {
			envBusy = false;
		}
	}

	async function saveReplace(e: SubmitEvent) {
		e.preventDefault();
		if (!envReplaceKey) return;
		if (!envReplaceValue) {
			toasts.error('Value is required');
			return;
		}
		await putEnv(envReplaceKey, envReplaceValue);
	}

	async function addEnv(e: SubmitEvent) {
		e.preventDefault();
		const key = envNewKey.trim();
		if (!ENV_KEY_RE.test(key)) {
			toasts.error('Key must start with a letter or underscore and use only letters, digits, or underscores');
			return;
		}
		if (!envNewValue) {
			toasts.error('Value is required');
			return;
		}
		const ok = await putEnv(key, envNewValue);
		if (ok) {
			envNewKey = '';
			envNewValue = '';
		}
	}

	async function deleteEnv(key: string) {
		const ok = await confirmDialog({
			title: 'Delete environment variable?',
			message: `Remove ${key} from this site. Running processes restart.`,
			confirmLabel: 'Delete',
			danger: true
		});
		if (!ok) return;
		envBusy = true;
		try {
			const r = await request(site.path(`/env/${encodeURIComponent(key)}`), { method: 'DELETE' });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not delete variable');
				return;
			}
			toasts.success('Variable deleted. Running processes restart.');
			await loadEnv();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			envBusy = false;
		}
	}

	function onRuntimeModeChange(mode: RuntimeMode) {
		runtimeMode = mode;
		entry = defaultEntry(mode);
		artifactKind = defaultArtifact(mode);
	}

	async function load() {
		loading = true;
		try {
			const [br, vers] = await Promise.all([
				request<{ routes?: RouteInfo[]; static_root?: StaticRootInfo }>(site.path('/routes')),
				request<{ versions?: { id: string; label: string }[] }>('/api/runtimes/node')
			]);
			if (vers.ok) nodeChoices = vers.data.versions ?? [];
			if (!br.ok) {
				loadError = br.data.error || 'Could not load serving paths';
				if (wantEnvironmentTab || backends.length === 0) void loadEnv();
				return;
			}
			loadError = '';
			staticRoot = br.data.static_root ?? null;
			// Process paths only — require handler app (static catch-all belongs under Files).
			backends = (br.data.routes ?? []).filter(
				(b) => b.enabled !== false && b.name && b.handler === 'app'
			);
			if (backends.length === 0) {
				selectedId = '';
				syncForm(null);
				// Keep calm static-files status; wizard only after Add path.
				void loadEnv();
			} else {
				const keep = backends.find((b) => b.name === selectedId);
				selectRoute(keep?.name || backends[0].name || '');
				showAdd = false;
				if (wantEnvironmentTab || detailTab === 'environment') void loadEnv();
			}
		} catch (e) {
			loadError = errorMessage(e);
			if (wantEnvironmentTab || backends.length === 0) void loadEnv();
		} finally {
			loading = false;
		}
	}

	async function onWizardDone(id: string) {
		showAdd = false;
		await load();
		selectRoute(id);
		void overview.refresh();
	}

	async function setSpaFallback(on: boolean) {
		spaBusy = true;
		try {
			const r = await request(site.path('/routes/web'), {
				method: 'PATCH',
				json: { spa_fallback: on }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not update SPA fallback');
				return;
			}
			staticRoot = staticRoot ? { ...staticRoot, spa_fallback: on } : { spa_fallback: on };
			toasts.success(on ? 'SPA fallback enabled' : 'SPA fallback disabled');
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			spaBusy = false;
		}
	}

	async function restartSelected() {
		if (!selected?.name) return;
		restarting = true;
		try {
			const r = await request<{ route?: RouteInfo }>(
				site.path(`/routes/${selected.name}/restart`),
				{ method: 'POST' }
			);
			if (!r.ok) {
				toasts.error(r.data.error || 'Restart failed');
				return;
			}
			toasts.success(r.data.route?.active ? 'API running' : 'Restart requested');
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			restarting = false;
		}
	}

	async function saveRuntime(e: SubmitEvent) {
		e.preventDefault();
		if (!selected?.name) return;
		savingRun = true;
		try {
			const payload: Record<string, unknown> = { exec: entry.trim() };
			if (runtimeMode === 'binary') {
				payload.runtime = { clear: true, kind: '' };
			} else if (runtimeMode === 'custom') {
				payload.runtime = { kind: 'node', command: nodeCommand.trim() };
			} else {
				payload.runtime = { kind: 'node', version: nodeVersion };
			}
			const r = await request<{ route?: RouteInfo }>(site.path(`/routes/${selected.name}`), {
				method: 'PATCH',
				json: payload
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not save runtime');
				return;
			}
			toasts.success('Runtime saved');
			await load();
			void overview.refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			savingRun = false;
		}
	}

	async function saveSettings(e: SubmitEvent) {
		e.preventDefault();
		if (!selected?.name) return;
		const nextPrefix = prefix.trim() || '/api';
		if (nextPrefix === '/' && selected.path !== '/') {
			const ok = await confirmDialog({
				title: 'Serve the whole hostname?',
				message:
					'This process will handle all requests. Files under public/ will not be served until you remove or change this path. For a SPA plus API, use /api instead.',
				confirmLabel: 'Use path /',
				danger: true
			});
			if (!ok) return;
		}
		saving = true;
		try {
			const r = await request<{ route?: RouteInfo }>(site.path(`/routes/${selected.name}`), {
				method: 'PATCH',
				json: {
					path: nextPrefix,
					paths: isRootPrefix ? [] : parseExtraPaths(extraPaths),
					websocket,
					strip_prefix: stripPrefix,
					spa_fallback: spaFallback,
					persist: persistPaths
						.split(',')
						.map((p) => p.trim())
						.filter(Boolean)
				}
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not save settings');
				return;
			}
			toasts.success('Settings saved');
			await load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			saving = false;
		}
	}

	async function deployUpload(e: SubmitEvent) {
		e.preventDefault();
		if (!selected?.name) return;
		if (!upload) {
			toasts.error(artifactKind === 'zip' ? 'Choose a zip file' : 'Choose a binary file');
			return;
		}
		deploying = true;
		try {
			const body = new FormData();
			body.append('file', upload);
			const path =
				artifactKind === 'zip'
					? site.path(`/routes/${selected.name}/deploy-zip`)
					: site.path(`/routes/${selected.name}/deploy`);
			const r = await request<{ release_id?: string; active?: boolean; root?: string }>(path, {
				method: 'POST',
				body
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Deploy failed');
				return;
			}
			const usedZip = artifactKind === 'zip';
			toasts.success(
				usedZip
					? `Zip extracted to ${selectedDir}/`
					: r.data.release_id
						? `Deployed release ${r.data.release_id}`
						: `Binary installed as ${selectedDir}/server`
			);
			upload = null;
			await load();
			if (usedZip) showPicker = true;
			void overview.refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			deploying = false;
		}
	}

	async function detach() {
		if (!selected?.name) return;
		const id = selected.name;
		const label = selected.path || '/api';
		const ok = await confirmDialog({
			title: 'Remove serving path?',
			message: `Remove the process and path proxy for ${label} on ${site.name}. Files under ${selectedDir}/ stay on disk.`,
			confirmLabel: 'Remove',
			danger: true,
			typeToConfirm: label
		});
		if (!ok) return;
		busy = true;
		try {
			const r = await request(site.path(`/routes/${id}`), { method: 'DELETE' });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not remove path');
				return;
			}
			toasts.success('Serving path removed');
			upload = null;
			selectedId = '';
			await load();
			void overview.refresh();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	onMount(() => {
		if (!site.isApp) void load();
		else loading = false;
	});
</script>

{#if site.isApp}
	<EmptyState
		icon="server"
		title="Serving paths are for static sites"
		description="Legacy app site; serving paths are for static sites. Use Files to manage this site’s content."
	>
		<a class="wbr-btn" href={site.href('/files')}>Go to Files</a>
	</EmptyState>
{:else}
	{#snippet spaFallbackToggle()}
		<label class="toggle">
			<input
				type="checkbox"
				checked={spaFallbackOn}
				disabled={spaBusy || busy || loading}
				onchange={(e) => void setSpaFallback(e.currentTarget.checked)}
			/>
			<span>
				<strong>SPA fallback</strong>
				<small>Unknown paths serve <code>index.html</code> so client routes like <code>/about</code> work.</small>
			</span>
		</label>
	{/snippet}

	{#snippet envEditor()}
		<section class="pane env-pane">
			<p class="pane-hint">
				These variables apply to every process, cron, and job on the site. A save restarts running
				processes.
			</p>
			{#if envInjected.length}
				<p class="pane-hint">
					Webor injects {envInjected.join(', ')} into each process. Those values are listed on the Service tab.
				</p>
			{/if}
			{#if envError}<p class="wbr-error">{envError}</p>{/if}
			{#if envLoading && !envLoaded}
				<Skeleton lines={4} />
			{:else if envKeys.length === 0}
				<p class="pane-hint">No site variables yet. Add a key below.</p>
			{:else}
				<ul class="env-list">
					{#each envKeys as item (item.name)}
						<li class="env-row">
							<div class="env-head">
								<code class="env-key">{item.name}</code>
								<div class="env-acts">
									{#if envRevealed[item.name] == null}
										<button
											type="button"
											class="wbr-btn wbr-btn-ghost sm"
											disabled={envBusy || envRevealBusy === item.name}
											onclick={() => void revealEnv(item.name)}
										>
											{envRevealBusy === item.name ? 'Revealing…' : 'Reveal'}
										</button>
									{:else}
										<button
											type="button"
											class="wbr-btn wbr-btn-ghost sm"
											disabled={envBusy}
											onclick={() => hideEnv(item.name)}
										>
											Hide
										</button>
									{/if}
									<button
										type="button"
										class="wbr-btn wbr-btn-ghost sm"
										disabled={envBusy}
										onclick={() => beginReplace(item.name)}
									>
										Replace
									</button>
									<button
										type="button"
										class="wbr-btn-danger sm"
										disabled={envBusy}
										onclick={() => void deleteEnv(item.name)}
									>
										Delete
									</button>
								</div>
							</div>
							{#if envRevealed[item.name] != null}
								<CopyField value={envRevealed[item.name]} />
							{:else}
								<code class="env-hidden">••••••••</code>
							{/if}
							{#if envReplaceKey === item.name}
								<form class="env-form" onsubmit={saveReplace}>
									<label class="wbr-field">
										<span>New value</span>
										<input
											type="password"
											bind:value={envReplaceValue}
											disabled={envBusy}
											autocomplete="off"
											spellcheck="false"
										/>
									</label>
									<div class="env-form-acts">
										<button class="wbr-btn sm" type="submit" disabled={envBusy || !envReplaceValue}>
											{envBusy ? 'Saving…' : 'Save'}
										</button>
										<button
											type="button"
											class="wbr-btn wbr-btn-ghost sm"
											disabled={envBusy}
											onclick={cancelReplace}
										>
											Cancel
										</button>
									</div>
								</form>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
			<form class="env-form add-env" onsubmit={addEnv}>
				<h3 class="env-add-title">Add variable</h3>
				<label class="wbr-field">
					<span>Key</span>
					<input
						bind:value={envNewKey}
						placeholder="DATABASE_URL"
						disabled={envBusy}
						autocomplete="off"
						spellcheck="false"
					/>
					<span class="hint">Letters, digits, and underscores. Must start with a letter or underscore.</span>
				</label>
				<label class="wbr-field">
					<span>Value</span>
					<input
						type="password"
						bind:value={envNewValue}
						disabled={envBusy}
						autocomplete="off"
						spellcheck="false"
					/>
				</label>
				<button class="wbr-btn" type="submit" disabled={envBusy || !envNewKey.trim() || !envNewValue}>
					<Icon name="plus" size={15} />
					{envBusy ? 'Saving…' : 'Add variable'}
				</button>
			</form>
		</section>
	{/snippet}

	<Card
		title="Serving paths"
		description={`Serving paths are for processes (at most ${MAX_BACKENDS} per site). Site root / already serves public/.`}
	>
		{#snippet actions()}
			<button
				type="button"
				class="wbr-btn wbr-btn-ghost sm"
				disabled={loading || busy}
				onclick={load}
				aria-label="Refresh serving paths"
			>
				<Icon name="refresh" size={14} />
			</button>
		{/snippet}

		<p class="card-hint">
			Each process path has a folder under <code>apis/</code>. Read <code>PORT</code> from the environment, or ship with
			<code>kind: api</code> and the path’s <code>target</code>.
		</p>

		{#if loadError}<p class="wbr-error">{loadError}</p>{/if}

		{#if loading && backends.length === 0 && !showAdd}
			<Skeleton lines={4} />
		{:else if backends.length === 0 && !showAdd}
			<div class="static-status">
				<h2 class="static-title">Serving static files</h2>
				<p class="card-hint static-body">
					Root <code>/</code> serves files from <code>{staticRootDir}</code>. Manage files under Files. Add
					a path only if you need a Node or binary process.
				</p>
				{@render spaFallbackToggle()}
				<div class="static-actions">
					<a class="wbr-btn wbr-btn-ghost sm" href={site.href('/files')}>
						<Icon name="folder" size={14} />
						Files
					</a>
					<button type="button" class="wbr-btn sm" disabled={busy} onclick={() => (showAdd = true)}>
						<Icon name="plus" size={14} />
						Add path
					</button>
				</div>
			</div>
			<div class="env-static">
				<h2 class="static-title">Environment</h2>
				{@render envEditor()}
			</div>
		{:else if showAdd}
			<button
				type="button"
				class="wbr-btn wbr-btn-ghost sm back-list"
				disabled={busy}
				onclick={() => (showAdd = false)}
			>
				<Icon name="chevronLeft" size={14} />
				{backends.length > 0 ? 'Back to list' : 'Back'}
			</button>
			<ApiSetupWizard
				{nodeChoices}
				ondone={(id) => void onWizardDone(id)}
				oncancel={() => {
					showAdd = false;
					void load();
				}}
			/>
		{:else}
			{#if staticRoot}
				<div class="spa-strip">
					{@render spaFallbackToggle()}
				</div>
			{/if}
			<div class="split">
				<aside class="rail" aria-label="Serving paths">
					{#if !atCap}
						<button
							type="button"
							class="wbr-btn sm add-path"
							disabled={loading || busy}
							onclick={() => (showAdd = true)}
						>
							<Icon name="plus" size={14} />
							Add path
						</button>
					{/if}
					<ul class="path-list">
						{#each backends as b (b.name)}
							<li>
								<button
									type="button"
									class={['path-row', selectedId === b.name && 'on']}
									onclick={() => selectRoute(b.name || '')}
								>
									<span class="path-meta">
										<strong>{b.path || '/api'}</strong>
										<span class="badges">
											<span class="wbr-badge neutral">{runtimeBadge(b)}</span>
											{#if isStaticRoute(b)}
												<span class="wbr-badge ok">serving</span>
											{:else if b.active}
												<span class="wbr-badge ok">running</span>
											{:else}
												<span class="wbr-badge warn">stopped</span>
											{/if}
										</span>
									</span>
								</button>
							</li>
						{/each}
					</ul>
				</aside>

				{#if selected}
					<div class="detail">
						<header class="detail-head">
							<div class="title-block">
								<h2 class="path-title">{selected.path || '/api'}</h2>
								<div class="badges">
									{#if isStaticSelected}
										<span class="wbr-badge ok">serving</span>
									{:else if selected.active}
										<span class="wbr-badge ok">running</span>
									{:else}
										<span class="wbr-badge warn">stopped</span>
									{/if}
									<span class="wbr-badge neutral">{runtimeBadge(selected)}</span>
								</div>
								<p class="meta-line">
									<a href={selectedPublicUrl} target="_blank" rel="noopener noreferrer">{selectedPublicUrl}</a>
									{#if selected.name}
										<span class="sep" aria-hidden="true">·</span>
										<span>
											<code>target</code>
											<code class="id">{selected.name}</code>
										</span>
									{/if}
								</p>
							</div>
							{#if !isStaticSelected}
								<div class="acts">
									<button
										class="wbr-btn wbr-btn-ghost sm"
										type="button"
										disabled={busy || saving || savingRun || deploying || restarting}
										onclick={() => void restartSelected()}
									>
										<Icon name="refresh" size={13} />
										{restarting ? 'Restarting…' : 'Restart'}
									</button>
									<button
										class="wbr-btn-danger sm"
										type="button"
										disabled={busy || saving || savingRun || deploying || restarting}
										onclick={detach}
									>
										<Icon name="trash" size={13} /> Remove
									</button>
								</div>
							{/if}
						</header>

						{#if isRootSelected}
							<div class="ssr-banner" role="alert">
								<p>
									This process owns the whole hostname. Files under <code>public/</code> are
									<strong>not</strong> served while this path is <code>/</code>.
								</p>
							</div>
						{/if}

						{#if isStaticSelected}
							<div class="pane static-detail">
								<p class="pane-hint">
									This path serves static files from <code>public/</code>. It is not a process — manage
									files under Files.
								</p>
								<a class="wbr-btn sm" href={site.href('/files')}>
									<Icon name="folder" size={14} />
									Go to Files
								</a>
							</div>
						{:else}
						<div class="detail-tabs" role="tablist" aria-label="Path details">
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'service' && 'on']}
								aria-selected={detailTab === 'service'}
								onclick={() => (detailTab = 'service')}
							>
								Service
							</button>
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'artifact' && 'on']}
								aria-selected={detailTab === 'artifact'}
								onclick={() => (detailTab = 'artifact')}
							>
								Artifact
							</button>
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'files' && 'on']}
								aria-selected={detailTab === 'files'}
								onclick={() => openFilesTab()}
							>
								Files
							</button>
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'runtime' && 'on']}
								aria-selected={detailTab === 'runtime'}
								onclick={() => (detailTab = 'runtime')}
							>
								Runtime
							</button>
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'settings' && 'on']}
								aria-selected={detailTab === 'settings'}
								onclick={() => (detailTab = 'settings')}
							>
								Settings
							</button>
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'environment' && 'on']}
								aria-selected={detailTab === 'environment'}
								onclick={() => openEnvironmentTab()}
							>
								Environment
							</button>
							<button
								type="button"
								role="tab"
								class={['tab', detailTab === 'logs' && 'on']}
								aria-selected={detailTab === 'logs'}
								onclick={() => (detailTab = 'logs')}
							>
								Logs
							</button>
						</div>

						{#if detailTab === 'service'}
							<section class="pane">
								<ul class="wbr-facts">
									<li>
										<span>Public URL</span>
										<a href={selectedPublicUrl} target="_blank" rel="noopener noreferrer">{selectedPublicUrl}</a>
									</li>
									<li>
										<span>Target</span>
										<code>{selected.name || '—'}</code>
									</li>
									<li>
										<span>Path</span>
										<code>{selected.path || '/api'}</code>
									</li>
									<li>
										<span>Runtime</span>
										<span class="wbr-badge neutral">{runtimeBadge(selected)}</span>
									</li>
									<li>
										<span>Entry</span>
										<code>{selected.exec || '—'}</code>
									</li>
									<li>
										<span>Working directory</span>
										<code>{selectedWorkDir}</code>
									</li>
									<li>
										<span>Listen</span>
										<code>{selectedListen}</code>
									</li>
									<li>
										<span>Unit</span>
										<code>{selected.unit || '—'}</code>
									</li>
									<li>
										<span>Status</span>
										{#if selected.active}
											<span class="wbr-badge ok">running</span>
										{:else}
											<span class="wbr-badge warn">stopped</span>
										{/if}
									</li>
									<li>
										<span>HOST</span>
										<code>127.0.0.1</code>
									</li>
									<li>
										<span>PORT</span>
										<code>{selectedPortLabel}</code>
									</li>
									<li>
										<span>WBR_PORT</span>
										<code>{selectedPortLabel}</code>
									</li>
								</ul>
								<p class="pane-hint">Site environment variables are loaded into this process.</p>
							</section>
						{:else if detailTab === 'artifact'}
							<form class="pane" onsubmit={deployUpload}>
								<p class="pane-hint">
									Zip extracts into <code>{selectedDir}/</code>; binary installs as
									<code>{selectedDir}/server</code>. Browse those files on the Files tab.
								</p>
								<div class="seg" role="group" aria-label="Artifact type">
									<button
										type="button"
										class={['seg-btn', artifactKind === 'zip' && 'on']}
										disabled={deploying || busy}
										onclick={() => (artifactKind = 'zip')}
									>
										Zip
									</button>
									<button
										type="button"
										class={['seg-btn', artifactKind === 'binary' && 'on']}
										disabled={deploying || busy}
										onclick={() => (artifactKind = 'binary')}
									>
										Binary
									</button>
								</div>
								<FileDrop
									bind:file={upload}
									label={artifactKind === 'zip' ? 'Choose a zip' : 'Choose a binary'}
									accept={artifactKind === 'zip' ? '.zip,application/zip' : undefined}
									disabled={deploying || busy}
								/>
								<button class="wbr-btn" type="submit" disabled={deploying || busy || !upload}>
									<Icon name="upload" size={15} />
									{deploying ? 'Uploading…' : 'Upload'}
								</button>
							</form>
						{:else if detailTab === 'files'}
							<section class="pane">
								<p class="pane-hint">
									Deployed files for this path live under <code>{selectedDir}/</code>.
									The site Files page browses <code>public/</code>, not this folder.
								</p>
								<div class="fs-bar">
									<button
										type="button"
										class="wbr-btn wbr-btn-ghost sm"
										disabled={fsLoading || !fsCwd}
										onclick={() => void loadFs(fsParent(fsCwd))}
										aria-label="Up"
									>
										<Icon name="chevronLeft" size={14} />
									</button>
									<code class="fs-path">{selectedDir}/{fsCwd}</code>
									<button
										type="button"
										class="wbr-btn wbr-btn-ghost sm"
										disabled={fsLoading}
										onclick={() => void loadFs(fsCwd)}
										aria-label="Refresh"
									>
										<Icon name="refresh" size={14} />
									</button>
								</div>
								{#if fsError}
									<p class="fs-err">{fsError}</p>
								{:else if fsLoading}
									<p class="pane-hint">Loading…</p>
								{:else if !fsEntries.length}
									<p class="pane-hint">Empty directory. Upload a zip or binary, or ship with GitHub Actions.</p>
								{:else}
									<table class="fs-table">
										<thead>
											<tr>
												<th>Name</th>
												<th>Size</th>
												<th>Modified</th>
											</tr>
										</thead>
										<tbody>
											{#each fsEntries as e (e.name)}
												<tr>
													<td>
														{#if e.type === 'dir'}
															<button
																type="button"
																class="fs-item"
																onclick={() => void loadFs(fsJoin(fsCwd, e.name))}
															>
																<Icon name="folder" size={14} />
																<span>{e.name}/</span>
															</button>
														{:else}
															<span class="fs-item file">
																<Icon name="file" size={14} />
																<span>{e.name}</span>
															</span>
														{/if}
													</td>
													<td class="num">{e.type === 'dir' ? '—' : formatBytes(e.size)}</td>
													<td class="date">{e.mtime ? new Date(e.mtime * 1000).toLocaleString() : '—'}</td>
												</tr>
											{/each}
										</tbody>
									</table>
								{/if}
							</section>
						{:else if detailTab === 'runtime'}
							<form class="pane" onsubmit={saveRuntime}>
								<p class="pane-hint">
									Listen on <code>PORT</code> (Webor injects it). Working directory is
									<code>{selectedDir}/</code>.
								</p>
								<label class="wbr-field">
									<span>Interpreter</span>
									<select
										value={runtimeMode}
										disabled={savingRun || busy}
										onchange={(e) => onRuntimeModeChange(e.currentTarget.value as RuntimeMode)}
									>
										<option value="binary">Binary (raw ExecStart)</option>
										<option value="node">Node (managed)</option>
										<option value="custom">Node (custom path)</option>
									</select>
								</label>
								{#if runtimeMode === 'node'}
									<label class="wbr-field">
										<span>Node version</span>
										<select bind:value={nodeVersion} disabled={savingRun || busy}>
											{#each nodeChoices as v (v.id)}
												<option value={v.id}>{v.label}</option>
											{:else}
												<option value="20">Node 20</option>
												<option value="22">Node 22</option>
												<option value="24">Node 24</option>
											{/each}
										</select>
									</label>
								{/if}
								{#if runtimeMode === 'custom'}
									<label class="wbr-field">
										<span>Absolute path to node</span>
										<input
											bind:value={nodeCommand}
											placeholder="/usr/local/bin/node"
											disabled={savingRun || busy}
											spellcheck="false"
										/>
									</label>
								{/if}
								<label class="wbr-field">
									<span>{isNode ? 'Entry script' : 'Binary path'}</span>
									<div class="entry-row">
										<input
											bind:value={entry}
											placeholder={isNode ? 'server.js' : './server'}
											disabled={savingRun || busy}
											spellcheck="false"
										/>
										<button
											type="button"
											class="wbr-btn wbr-btn-ghost sm"
											disabled={savingRun || busy || !selected.name}
											onclick={() => (showPicker = !showPicker)}
										>
											<Icon name="search" size={14} />
											{showPicker ? 'Hide' : 'Browse'}
										</button>
									</div>
									{#if showPicker && fsListUrl}
										{#key fsListUrl}
											<EntryPicker
												listUrl={fsListUrl}
												value={entry}
												{preferExt}
												disabled={savingRun || busy}
												onselect={(path) => {
													entry = path;
												}}
												onclose={() => (showPicker = false)}
											/>
										{/key}
									{/if}
									<span class="hint">
										Relative to <code>{selectedDir}/</code>. Default
										<code>{defaultEntry(runtimeMode)}</code>.
									</span>
								</label>
								<button class="wbr-btn" type="submit" disabled={savingRun || busy}>
									<Icon name="check" size={15} />
									{savingRun ? 'Saving…' : 'Save runtime'}
								</button>
							</form>
						{:else if detailTab === 'settings'}
							<form class="pane" onsubmit={saveSettings}>
								<label class="wbr-field">
									<span>Path prefix</span>
									<input
										bind:value={prefix}
										placeholder="/api"
										disabled={saving || busy}
										spellcheck="false"
									/>
									<span class="hint">
										Use <code>/api</code> beside <code>public/</code>. Use <code>/</code> for SSR —
										that stops serving files from <code>public/</code>.
									</span>
								</label>
								{#if !isRootPrefix}
									<label class="wbr-field">
										<span>Extra paths (comma-separated)</span>
										<input
											bind:value={extraPaths}
											placeholder="/ws"
											disabled={saving || busy}
											spellcheck="false"
										/>
										<span class="hint">Additional path prefixes proxied to the same process.</span>
									</label>
								{/if}
								<label class="toggle">
									<input type="checkbox" bind:checked={websocket} disabled={saving || busy} />
									<span>
										<strong>WebSocket support</strong>
										<small>Allow WebSocket upgrades through these paths. No Caddy editing needed.</small>
									</span>
								</label>
								{#if selected?.handler === 'app'}
									<label class="toggle">
										<input type="checkbox" bind:checked={stripPrefix} disabled={saving || busy || isRootSelected} />
										<span>
											<strong>Strip path prefix</strong>
											<small>App sees <code>/users</code> instead of <code>/api/users</code>.</small>
										</span>
									</label>
								{:else if selected?.handler === 'static'}
									<label class="toggle">
										<input type="checkbox" bind:checked={spaFallback} disabled={saving || busy} />
										<span>
											<strong>SPA fallback</strong>
											<small>Unknown paths serve <code>index.html</code> for client routing.</small>
										</span>
									</label>
								{/if}
								<label class="wbr-field">
									<span>Keep these folders</span>
									<input
										bind:value={persistPaths}
										placeholder="uploads"
										disabled={saving || busy}
										spellcheck="false"
									/>
									<span class="hint">
										Comma-separated directories, relative to this path. Deploy will not overwrite or delete them.
										Example: <code>uploads</code>.
									</span>
								</label>
								<button class="wbr-btn" type="submit" disabled={saving || busy}>
									<Icon name="check" size={15} />
									{saving ? 'Saving…' : 'Save settings'}
								</button>
							</form>
						{:else if detailTab === 'environment'}
							{@render envEditor()}
						{:else if detailTab === 'logs' && detailLogUnit}
							<section class="pane logs-pane">
								{#if selected.unit}
									<p class="svc-line">Service <code>{selected.unit}</code></p>
								{/if}
								{#key detailLogUnit}
									<ApiLogPanel
										bind:unit={detailLogUnit}
										unitOptions={detailLogOptions}
										compact
										follow={true}
									/>
								{/key}
							</section>
						{/if}
						{/if}
					</div>
				{/if}
			</div>
		{/if}
	</Card>
{/if}

<style>
	.card-hint {
		margin: -0.35rem 0 1rem;
		font-size: 0.82rem;
		color: var(--muted);
		line-height: 1.45;
	}

	.static-status {
		display: grid;
		gap: 0.65rem;
		padding: 0.35rem 0 0.25rem;
	}

	.static-title {
		margin: 0;
		font-size: 1.05rem;
		font-weight: 700;
	}

	.static-body {
		margin: 0;
		max-width: 36rem;
	}

	.static-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}

	.static-detail {
		padding-top: 0.15rem;
	}

	.spa-strip {
		margin-bottom: 0.85rem;
		padding: 0.55rem 0;
		border-bottom: 1px solid var(--border);
	}

	.back-list {
		margin-bottom: 0.75rem;
	}

	.split {
		display: grid;
		grid-template-columns: 14rem minmax(0, 1fr);
		gap: 1rem;
		align-items: start;
	}

	.rail {
		display: grid;
		gap: 0.5rem;
		align-content: start;
	}

	.add-path {
		width: 100%;
		justify-content: center;
	}

	.path-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0.3rem;
	}

	.path-row {
		display: block;
		width: 100%;
		padding: 0.5rem 0.55rem;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: transparent;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: pointer;
	}

	.path-row:hover {
		background: var(--surface-2, var(--bg-elevated, var(--panel)));
	}

	.path-row.on {
		border-color: var(--accent);
		background: var(--accent-soft);
	}

	.path-meta {
		display: grid;
		gap: 0.3rem;
		min-width: 0;
	}

	.path-meta strong {
		font-family: var(--mono);
		font-size: 0.9rem;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.badges {
		display: flex;
		flex-wrap: wrap;
		gap: 0.3rem;
	}

	.detail {
		min-width: 0;
	}

	.detail-head {
		display: flex;
		align-items: flex-start;
		flex-wrap: wrap;
		gap: 0.65rem;
		margin-bottom: 0.85rem;
	}

	.title-block {
		flex: 1;
		min-width: 0;
		display: grid;
		gap: 0.35rem;
	}

	.path-title {
		margin: 0;
		font-family: var(--mono);
		font-size: 1.15rem;
		font-weight: 700;
	}

	.meta-line {
		margin: 0;
		font-size: 0.82rem;
		color: var(--muted);
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.35rem;
	}

	.meta-line a {
		color: var(--accent);
		text-decoration: none;
		word-break: break-all;
	}

	.meta-line a:hover {
		text-decoration: underline;
	}

	.meta-line .id {
		user-select: all;
	}

	.sep {
		opacity: 0.6;
	}

	.acts {
		display: flex;
		gap: 0.4rem;
		flex-shrink: 0;
	}

	.ssr-banner {
		margin-bottom: 0.85rem;
		padding: 0.75rem 0.85rem;
		border-radius: var(--radius);
		border: 1px solid color-mix(in srgb, var(--danger) 35%, var(--border));
		background: color-mix(in srgb, var(--danger) 8%, var(--surface));
		font-size: 0.86rem;
		line-height: 1.45;
	}

	.ssr-banner p {
		margin: 0;
	}

	.detail-tabs {
		display: flex;
		gap: 0.15rem;
		border-bottom: 1px solid var(--border);
		margin-bottom: 1rem;
		overflow-x: auto;
		scrollbar-width: none;
	}

	.detail-tabs .tab {
		padding: 0.55rem 0.75rem;
		border: 0;
		border-bottom: 2px solid transparent;
		margin-bottom: -1px;
		background: transparent;
		color: var(--muted);
		font: inherit;
		font-size: 0.88rem;
		font-weight: 700;
		cursor: pointer;
		white-space: nowrap;
		border-radius: 6px 6px 0 0;
	}

	.detail-tabs .tab:hover {
		color: var(--text);
		background: var(--surface-3, var(--surface-2, var(--panel)));
	}

	.detail-tabs .tab.on {
		color: var(--accent);
		border-bottom-color: var(--accent);
	}

	.pane {
		display: grid;
		gap: 0.75rem;
	}

	.pane-hint {
		margin: 0;
		font-size: 0.86rem;
		color: var(--muted);
		line-height: 1.45;
	}

	.entry-row {
		display: flex;
		gap: 0.45rem;
		align-items: center;
	}

	.entry-row input {
		flex: 1;
		min-width: 0;
	}

	.logs-pane {
		gap: 0.65rem;
	}

	.svc-line {
		margin: 0;
		font-size: 0.82rem;
		color: var(--muted);
	}

	.fs-bar {
		display: flex;
		align-items: center;
		gap: 0.35rem;
	}

	.fs-path {
		flex: 1;
		min-width: 0;
		font-size: 0.78rem;
		color: var(--muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.fs-err {
		margin: 0;
		color: var(--danger, #b42318);
		font-size: 0.86rem;
	}

	.fs-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.86rem;
	}

	.fs-table th,
	.fs-table td {
		padding: 0.45rem 0.4rem;
		border-bottom: 1px solid var(--border);
		text-align: left;
	}

	.fs-table th {
		color: var(--muted);
		font-size: 0.75rem;
		font-weight: 700;
	}

	.fs-table .num,
	.fs-table .date {
		white-space: nowrap;
		color: var(--muted);
	}

	.fs-item {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		padding: 0;
		border: 0;
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}

	.fs-item.file {
		cursor: default;
	}

	.seg {
		display: inline-flex;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		overflow: hidden;
		width: fit-content;
	}

	.seg-btn {
		padding: 0.4rem 0.85rem;
		border: 0;
		background: transparent;
		color: var(--muted);
		font: inherit;
		font-size: 0.86rem;
		cursor: pointer;
	}

	.seg-btn + .seg-btn {
		border-left: 1px solid var(--border);
	}

	.seg-btn.on {
		background: var(--accent-soft);
		color: var(--accent);
		font-weight: 600;
	}

	.toggle {
		display: flex;
		align-items: flex-start;
		gap: 0.55rem;
		font-size: 0.88rem;
		color: var(--text);
	}

	.toggle input {
		margin-top: 0.2rem;
	}

	.toggle span {
		display: grid;
		gap: 0.15rem;
	}

	.toggle strong {
		font-size: 0.88rem;
	}

	.toggle small {
		color: var(--muted);
		font-size: 0.8rem;
		font-weight: 400;
	}

	.env-static {
		margin-top: 1.15rem;
		padding-top: 1rem;
		border-top: 1px solid var(--border);
		display: grid;
		gap: 0.75rem;
	}

	.env-pane {
		min-width: 0;
	}

	.env-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0.75rem;
	}

	.env-row {
		display: grid;
		gap: 0.45rem;
		padding: 0.7rem 0.75rem;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		min-width: 0;
	}

	.env-head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 0.45rem;
	}

	.env-key {
		overflow-wrap: anywhere;
		font-size: 0.9rem;
	}

	.env-acts,
	.env-form-acts {
		display: flex;
		flex-wrap: wrap;
		gap: 0.35rem;
	}

	.env-hidden {
		color: var(--muted);
		letter-spacing: 0.08em;
	}

	.env-form {
		display: grid;
		gap: 0.65rem;
	}

	.add-env {
		padding-top: 0.35rem;
	}

	.env-add-title {
		margin: 0;
		font-size: 0.95rem;
		font-weight: 700;
	}

	.pane .wbr-facts a {
		color: var(--accent);
		text-decoration: none;
		overflow-wrap: anywhere;
	}

	@media (max-width: 800px) {
		.split {
			grid-template-columns: 1fr;
		}

		.rail {
			border-bottom: 1px solid var(--border);
			padding-bottom: 0.75rem;
		}

		.path-list {
			display: flex;
			gap: 0.35rem;
			overflow-x: auto;
			scrollbar-width: thin;
		}

		.path-list li {
			flex: 0 0 auto;
		}

		.path-row {
			min-width: 8.5rem;
		}
	}
</style>
