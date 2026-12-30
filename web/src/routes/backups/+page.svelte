<script lang="ts">
	import { onMount } from 'svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Card from '#lib/components/Card.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import StatusPill from '#lib/components/StatusPill.svelte';
	import ScheduleField from '#lib/components/ScheduleField.svelte';
	import { request, errorMessage } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { ApprovalFlow } from '#lib/approval.svelte.ts';
	import ApprovalBanner from '#lib/components/ApprovalBanner.svelte';
	import { describeCron, isValidCron } from '#lib/schedule.ts';
	import LogViewer from '#lib/components/LogViewer.svelte';

	const backupStreams = [{ value: 'backup', label: 'Backup' }];

	type BackupSettings = {
		enabled?: boolean;
		configured?: boolean;
		restic_installed?: boolean;
		hint?: string;
		repository?: string;
		schedule?: string;
		s3?: { endpoint?: string; region?: string; bucket?: string; prefix?: string };
		retention?: { keep_daily?: number; keep_weekly?: number };
		include_logs?: boolean;
	};

	type ManifestSite = { name: string; parent?: string; type?: string };
	type Snapshot = {
		id?: string;
		short_id?: string;
		time?: string;
		hostname?: string;
		sites?: ManifestSite[];
	};

	let settings = $state.raw<BackupSettings | null>(null);
	let snapshots = $state.raw<Snapshot[]>([]);
	let loading = $state(true);
	let loadingSnapshots = $state(false);
	let saving = $state(false);
	let running = $state(false);
	let restoring = $state(false);
	let editing = $state(false);

	let endpoint = $state('https://s3.amazonaws.com');
	let region = $state('');
	let bucket = $state('');
	let prefix = $state('');
	let schedule = $state('0 3 * * *');
	let timezone = $state('');
	let keepDaily = $state(7);
	let keepWeekly = $state(4);
	let includeLogs = $state(false);
	let accessKey = $state('');
	let secretKey = $state('');
	let resticPassword = $state('');

	type StorageProvider = 's3' | 'r2' | 'other';
	let provider = $state<StorageProvider>('s3');
	let providerTouched = $state(false);
	let savedEndpoint = $state('');
	let savedRegion = $state('');
	let savedProvider = $state<StorageProvider>('s3');
	let moreOpen = $state(false);

	let selectedSnap = $state('');
	let selectedSites = $state.raw<string[]>([]);
	let manualSites = $state('');
	let includePanel = $state(false);
	let downloading = $state<'' | 'selected' | 'all'>('');
	let loadingSites = $state(false);

	const MIN_FILE_PASSWORD = 8;

	type ImportInfo = {
		token: string;
		hostname?: string;
		created_at?: string;
		webor_version?: string;
		sites: ManifestSite[];
		has_panel: boolean;
	};

	let downloadPassword = $state('');
	let filePassword = $state('');
	let filePasswordConfirm = $state('');
	let creatingFile = $state(false);
	let importFile = $state<File | null>(null);
	let importPassword = $state('');
	let uploadPct = $state(0);
	let uploading = $state(false);
	let opening = $state(false);
	let uploadedToken = $state('');
	let importInfo = $state.raw<ImportInfo | null>(null);
	let importSites = $state.raw<string[]>([]);
	let importPanel = $state(false);
	let importRestoring = $state(false);
	/** Snapshots whose manifest was read and lists no sites. */
	let emptySnapshots = $state.raw<string[]>([]);

	type ApprAction =
		| { kind: 'configure' }
		| { kind: 'restore'; snapshot_id: string; sites: string[]; include_panel: boolean }
		| { kind: 'import'; token: string; sites: string[]; include_panel: boolean };

	const approval = new ApprovalFlow<ApprAction>({
		operationFor: (a) =>
			a.kind === 'configure' ? 'BackupConfigure' : a.kind === 'import' ? 'BackupImportRestore' : 'BackupRestore',
		argsFor: (op, a) => {
			if (a?.kind === 'import') {
				return { token: a.token, sites: a.sites, include_panel: a.include_panel };
			}
			if (op === 'BackupConfigure' || a?.kind === 'configure') {
				const storage = storagePayload();
				return {
					endpoint: storage.endpoint,
					region: storage.region,
					bucket: storage.bucket,
					prefix: storage.prefix
				};
			}
			if (a?.kind === 'restore') {
				return {
					snapshot_id: a.snapshot_id,
					sites: a.sites,
					include_panel: a.include_panel
				};
			}
			return {};
		},
		resume: async (action, approvalId) => {
			if (action.kind === 'configure') await saveConfigure(approvalId);
			else if (action.kind === 'import') await doImportRestore(approvalId, action);
			else await doRestore(approvalId, action);
		},
		onError: (m) => toasts.error(m)
	});

	let activeSites = $derived.by(() => {
		const snap = snapshots.find((s) => s.id === selectedSnap || s.short_id === selectedSnap);
		return snap?.sites ?? [];
	});

	let showForm = $derived(!settings?.configured || editing);
	let canDownloadSelected = $derived(listedSites().length > 0 || includePanel);
	let downloadWhole = $derived(!canDownloadSelected);

	function inferProvider(raw: string): StorageProvider {
		const ep = raw.toLowerCase();
		if (ep.includes('r2.cloudflarestorage.com')) return 'r2';
		if (ep.includes('amazonaws.com') || !ep) return 's3';
		return 'other';
	}

	function syncForm(s: BackupSettings) {
		endpoint = s.s3?.endpoint || 'https://s3.amazonaws.com';
		region = s.s3?.region || '';
		bucket = s.s3?.bucket || '';
		prefix = s.s3?.prefix || '';
		schedule = s.schedule || '0 3 * * *';
		keepDaily = s.retention?.keep_daily ?? 7;
		keepWeekly = s.retention?.keep_weekly ?? 4;
		includeLogs = !!s.include_logs;
		provider = inferProvider(s.s3?.endpoint || '');
		savedEndpoint = endpoint;
		savedRegion = region;
		savedProvider = provider;
		providerTouched = false;
		moreOpen = !!(
			prefix.trim() ||
			includeLogs ||
			keepDaily !== 7 ||
			keepWeekly !== 4
		);
	}

	function resolvedEndpoint(): string {
		if (provider === 's3') {
			const reg = region.trim();
			if (!providerTouched && reg === savedRegion.trim() && savedEndpoint.trim()) {
				return savedEndpoint.trim();
			}
			return reg ? `https://s3.${reg}.amazonaws.com` : '';
		}
		return endpoint.trim();
	}

	function resolvedRegion(): string {
		if (provider === 'r2') {
			if (!providerTouched && savedProvider === 'r2' && savedRegion.trim()) return savedRegion.trim();
			return 'auto';
		}
		return region.trim();
	}

	function storagePayload() {
		return {
			endpoint: resolvedEndpoint(),
			region: resolvedRegion(),
			bucket: bucket.trim(),
			prefix: prefix.trim()
		};
	}

	function onProviderChange(event: Event) {
		const next = (event.currentTarget as HTMLSelectElement).value;
		providerTouched = true;
		if (next === 'r2' && endpoint.toLowerCase().includes('amazonaws.com')) endpoint = '';
	}

	function snapId(s: Snapshot): string {
		return s.id || s.short_id || '';
	}

	function newestFirst(list: Snapshot[]): Snapshot[] {
		return [...list].sort((a, b) => {
			const ta = a.time ? Date.parse(a.time) : 0;
			const tb = b.time ? Date.parse(b.time) : 0;
			return (Number.isNaN(tb) ? 0 : tb) - (Number.isNaN(ta) ? 0 : ta);
		});
	}

	function formatSnapTime(iso?: string): string {
		if (!iso) return 'Unknown time';
		const d = new Date(iso);
		if (Number.isNaN(d.getTime())) return iso;
		return d.toLocaleString(undefined, {
			timeZone: timezone || undefined,
			day: 'numeric',
			month: 'short',
			year: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		});
	}

	async function loadSnapshots() {
		loadingSnapshots = true;
		try {
			const sn = await request<{ snapshots?: Snapshot[] }>('/api/backup/snapshots');
			snapshots = sn.ok ? newestFirst(sn.data.snapshots ?? []) : [];
		} catch {
			snapshots = [];
		} finally {
			loadingSnapshots = false;
		}
		const stillThere = snapshots.some((s) => snapId(s) === selectedSnap);
		if (!stillThere) {
			selectedSnap = snapshots[0] ? snapId(snapshots[0]) : '';
			if (selectedSnap) await onSnapshotChange();
			else {
				selectedSites = [];
				manualSites = '';
			}
		}
	}

	function pickSnapshot(id: string) {
		if (selectedSnap === id) return;
		selectedSnap = id;
		void onSnapshotChange();
	}

	async function onSnapshotChange() {
		selectedSites = [];
		manualSites = '';
		const id = selectedSnap;
		if (!id) return;
		const snap = snapshots.find((s) => s.id === id || s.short_id === id);
		if (snap?.sites && snap.sites.length > 0) return;
		loadingSites = true;
		try {
			const r = await request<{ sites?: ManifestSite[] }>(
				`/api/backup/snapshots/${encodeURIComponent(id)}`
			);
			if (!r.ok) return;
			const sites = r.data.sites ?? [];
			snapshots = snapshots.map((s) =>
				s.id === id || s.short_id === id ? { ...s, sites } : s
			);
			if (!sites.length) emptySnapshots = [...emptySnapshots, id];
		} catch {
			/* keep manual entry fallback */
		} finally {
			loadingSites = false;
		}
	}

	async function load() {
		void request<{ timezone?: string }>('/api/panel').then((pr) => {
			if (pr.ok && pr.data.timezone) timezone = pr.data.timezone;
		});
		loading = true;
		try {
			const r = await request<BackupSettings>('/api/backup');
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not load backup settings');
				return;
			}
			settings = r.data;
			syncForm(r.data);
			if (r.data.configured || r.data.enabled) {
				await loadSnapshots();
			} else {
				snapshots = [];
			}
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			loading = false;
		}
	}

	function startEdit() {
		if (settings) syncForm(settings);
		accessKey = '';
		secretKey = '';
		resticPassword = '';
		editing = true;
	}

	function cancelEdit() {
		if (settings) syncForm(settings);
		accessKey = '';
		secretKey = '';
		resticPassword = '';
		editing = false;
	}

	async function saveConfigure(approvalId?: string) {
		const trimmedSchedule = schedule.trim();
		if (!trimmedSchedule || !isValidCron(trimmedSchedule)) {
			toasts.error('Enter a valid 5-field cron schedule');
			return;
		}
		if (provider === 's3' && !region.trim()) {
			toasts.error('Enter an AWS region');
			return;
		}
		const storage = storagePayload();
		if (!storage.endpoint) {
			toasts.error('Enter an S3 endpoint');
			return;
		}
		saving = true;
		try {
			const r = await request('/api/backup', {
				method: 'PUT',
				json: {
					endpoint: storage.endpoint,
					region: storage.region,
					bucket: storage.bucket,
					prefix: storage.prefix,
					schedule: trimmedSchedule,
					keep_daily: keepDaily,
					keep_weekly: keepWeekly,
					include_logs: includeLogs,
					access_key: accessKey,
					secret_key: secretKey,
					restic_password: resticPassword,
					approval_id: approvalId || undefined
				}
			});
			if (!r.ok) {
				if (r.status === 403 || r.data.approval_operation) {
					await approval.begin(r.data, { kind: 'configure' });
					return;
				}
				toasts.error(r.data.error || 'Configure failed');
				return;
			}
			approval.clear();
			accessKey = '';
			secretKey = '';
			resticPassword = '';
			editing = false;
			toasts.success('Backup storage configured');
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			saving = false;
		}
	}

	async function runBackup() {
		running = true;
		try {
			const r = await request<{ snapshot_id?: string }>('/api/backup/run', { method: 'POST' });
			if (!r.ok) {
				toasts.error(r.data.error || 'Backup failed');
				return;
			}
			toasts.success(r.data.snapshot_id ? `Snapshot ${r.data.snapshot_id.slice(0, 8)}…` : 'Backup complete');
			await loadSnapshots();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			running = false;
		}
	}

	function listedSites(): string[] {
		if (activeSites.length) return selectedSites;
		const out: string[] = [];
		for (const part of manualSites.split(/[\s,]+/)) {
			const name = part.trim().toLowerCase();
			if (!name || out.includes(name)) continue;
			out.push(name);
		}
		return out;
	}

	function selectAllSites() {
		selectedSites = activeSites.map((site) => site.name);
	}

	function toggleSite(name: string) {
		if (selectedSites.includes(name)) {
			selectedSites = selectedSites.filter((s) => s !== name);
		} else {
			selectedSites = [...selectedSites, name];
		}
	}

	async function startRestore() {
		if (!selectedSnap) {
			toasts.error('Choose a snapshot');
			return;
		}
		const sites = listedSites();
		if (!sites.length && !includePanel) {
			toasts.error('Select at least one site or panel state');
			return;
		}
		const action: ApprAction = {
			kind: 'restore',
			snapshot_id: selectedSnap,
			sites,
			include_panel: includePanel
		};
		await doRestore(undefined, action);
	}

	async function doRestore(approvalId: string | undefined, action: Extract<ApprAction, { kind: 'restore' }>) {
		restoring = true;
		try {
			const r = await request('/api/backup/restore', {
				method: 'POST',
				json: {
					snapshot_id: action.snapshot_id,
					sites: action.sites,
					include_panel: action.include_panel,
					approval_id: approvalId || undefined
				}
			});
			if (!r.ok) {
				if (r.status === 403) {
					await approval.begin(r.data, action);
					return;
				}
				approval.clear();
				toasts.error(r.data.error || 'Restore failed');
				return;
			}
			approval.clear();
			toasts.success('Restore complete');
			selectedSites = [];
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			restoring = false;
		}
	}

	async function downloadArchive(all: boolean) {
		if (!selectedSnap || downloading) return;
		const sites = all ? [] : listedSites();
		if (!all && !sites.length && !includePanel) {
			toasts.error('Select at least one site or panel state');
			return;
		}
		if (downloadPassword.length < MIN_FILE_PASSWORD) {
			toasts.error(`Enter a file password of at least ${MIN_FILE_PASSWORD} characters`);
			return;
		}
		downloading = all ? 'all' : 'selected';
		try {
			const r = await request<{ token?: string; filename?: string }>('/api/backup/download', {
				method: 'POST',
				json: {
					snapshot_id: selectedSnap,
					sites,
					include_panel: all ? false : includePanel,
					all,
					password: downloadPassword
				}
			});
			if (!r.ok || !r.data.token) {
				toasts.error(r.data.error || 'Could not prepare archive');
				return;
			}
			window.location.assign(`/api/backup/download/${encodeURIComponent(r.data.token)}`);
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			downloading = '';
		}
	}

	async function createBackupFile() {
		if (filePassword.length < MIN_FILE_PASSWORD) {
			toasts.error(`Use a password of at least ${MIN_FILE_PASSWORD} characters`);
			return;
		}
		if (filePassword !== filePasswordConfirm) {
			toasts.error('Passwords do not match');
			return;
		}
		creatingFile = true;
		try {
			const r = await request<{ token?: string }>('/api/backup/file', {
				method: 'POST',
				json: { password: filePassword }
			});
			if (!r.ok || !r.data.token) {
				toasts.error(r.data.error || 'Could not create backup file');
				return;
			}
			filePassword = '';
			filePasswordConfirm = '';
			window.location.assign(`/api/backup/download/${encodeURIComponent(r.data.token)}`);
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			creatingFile = false;
		}
	}

	function uploadBackupFile(file: File): Promise<string> {
		return new Promise((resolve, reject) => {
			const xhr = new XMLHttpRequest();
			xhr.open('POST', '/api/backup/imports');
			xhr.setRequestHeader('Content-Type', 'application/octet-stream');
			xhr.upload.onprogress = (e) => {
				if (e.lengthComputable) uploadPct = Math.round((e.loaded / e.total) * 100);
			};
			xhr.onload = () => {
				let data: { token?: string; error?: string } = {};
				try {
					data = JSON.parse(xhr.responseText);
				} catch {
					/* non-JSON error page */
				}
				if (xhr.status === 200 && data.token) resolve(data.token);
				else reject(new Error(data.error || `Upload failed (${xhr.status})`));
			};
			xhr.onerror = () => reject(new Error('Upload failed: could not reach the panel'));
			xhr.send(file);
		});
	}

	async function openBackupFile() {
		if (!importFile) {
			toasts.error('Choose a backup file');
			return;
		}
		if (!importPassword) {
			toasts.error('Enter the backup file password');
			return;
		}
		try {
			if (!uploadedToken) {
				uploading = true;
				uploadPct = 0;
				uploadedToken = await uploadBackupFile(importFile);
				uploading = false;
			}
			const token = uploadedToken;
			opening = true;
			const r = await request<{ import?: ImportInfo }>(
				`/api/backup/imports/${encodeURIComponent(token)}/open`,
				{ method: 'POST', json: { password: importPassword } }
			);
			if (!r.ok || !r.data.import) {
				toasts.error(r.data.error || 'Could not open backup file');
				// Keep the upload for a password retry; anything else needs a fresh upload.
				if (!/password/i.test(r.data.error || '')) {
					uploadedToken = '';
					await discardImport(token);
				}
				return;
			}
			uploadedToken = '';
			importInfo = r.data.import;
			importSites = r.data.import.sites.map((s) => s.name);
			importPanel = false;
			importPassword = '';
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			uploading = false;
			opening = false;
		}
	}

	async function discardImport(token: string) {
		try {
			await request(`/api/backup/imports/${encodeURIComponent(token)}`, { method: 'DELETE' });
		} catch {
			/* stale uploads are swept on the server */
		}
	}

	async function closeImport() {
		const token = importInfo?.token || uploadedToken;
		importInfo = null;
		uploadedToken = '';
		importSites = [];
		importPanel = false;
		importFile = null;
		if (token) await discardImport(token);
	}

	function toggleImportSite(name: string) {
		importSites = importSites.includes(name)
			? importSites.filter((s) => s !== name)
			: [...importSites, name];
	}

	async function startImportRestore() {
		if (!importInfo) return;
		if (!importSites.length && !importPanel) {
			toasts.error('Select at least one site or panel state');
			return;
		}
		await doImportRestore(undefined, {
			kind: 'import',
			token: importInfo.token,
			sites: importSites,
			include_panel: importPanel
		});
	}

	async function doImportRestore(approvalId: string | undefined, action: Extract<ApprAction, { kind: 'import' }>) {
		importRestoring = true;
		try {
			const r = await request<{ warning?: string }>(
				`/api/backup/imports/${encodeURIComponent(action.token)}/restore`,
				{
					method: 'POST',
					json: {
						sites: action.sites,
						include_panel: action.include_panel,
						approval_id: approvalId || undefined
					}
				}
			);
			if (!r.ok) {
				if (r.status === 403) {
					await approval.begin(r.data, action);
					return;
				}
				approval.clear();
				toasts.error(r.data.error || 'Restore failed');
				return;
			}
			approval.clear();
			if (r.data.warning) toasts.error(`Restored with warnings: ${r.data.warning}`);
			else toasts.success(`Restored ${action.sites.length} site${action.sites.length === 1 ? '' : 's'}`);
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			importRestoring = false;
		}
	}

	function onImportFileChange(event: Event) {
		const file = (event.currentTarget as HTMLInputElement).files?.[0] ?? null;
		if (importInfo || uploadedToken) void closeImport();
		importFile = file;
	}

	onMount(() => {
		void load();
	});
</script>

<PageHeader
	title="Backups"
	subtitle="Restore sites from an S3 snapshot or a backup file. Downloads are password-protected."
/>

{#if approval.active}
	<ApprovalBanner flow={approval} />
{/if}

{#if loading && !settings}
	<Skeleton lines={6} />
{:else}
	<div class={['layout', { refreshing: loading && !!settings }]} aria-busy={loading}>
		{#if loading && settings}
			<p class="refresh" role="status">Refreshing…</p>
		{/if}

		<Card title="Storage" description="BYO bucket (AWS, R2, MinIO). Credentials are stored on the host, not in config.yaml.">
			{#if settings && !settings.restic_installed}
				<div class="warn" role="status">
					<p>Install restic on the host:</p>
					{#if settings.hint}
						<pre class="cmd">{settings.hint}</pre>
					{:else}
						<p>
							<code>sudo apt-get install -y restic</code>
							or
							<code>sudo dnf install -y epel-release restic</code>
						</p>
					{/if}
				</div>
			{/if}

			{#if showForm}
				<form
					class="form"
					onsubmit={(e) => {
						e.preventDefault();
						void saveConfigure();
					}}
				>
					<label class="wbr-field">
						<span>Provider</span>
						<select bind:value={provider} onchange={onProviderChange}>
							<option value="s3">Amazon S3</option>
							<option value="r2">Cloudflare R2</option>
							<option value="other">Other S3-compatible</option>
						</select>
					</label>
					{#if provider === 's3'}
						<label class="wbr-field">
							<span>Region</span>
							<input bind:value={region} placeholder="ap-south-1" required spellcheck="false" />
							<span class="hint">Repository URL is https://s3.{region.trim() || 'region'}.amazonaws.com</span>
						</label>
					{:else}
						<label class="wbr-field">
							<span>Endpoint</span>
							<input
								bind:value={endpoint}
								required
								placeholder={provider === 'r2'
									? 'https://ACCOUNT.r2.cloudflarestorage.com'
									: 'https://s3.example.com'}
								spellcheck="false"
							/>
							{#if provider === 'r2'}
								<span class="hint">Account endpoint from the R2 dashboard. Region is stored as auto.</span>
							{/if}
						</label>
						{#if provider === 'other'}
							<label class="wbr-field">
								<span>Region</span>
								<input bind:value={region} placeholder="us-east-1" spellcheck="false" />
							</label>
						{/if}
					{/if}
					<label class="wbr-field">
						<span>Bucket</span>
						<input bind:value={bucket} required spellcheck="false" />
					</label>

					<ScheduleField bind:value={schedule} timezone={timezone} />

					<details class="more" bind:open={moreOpen}>
						<summary>More options</summary>
						<div class="more-body">
							<label class="wbr-field">
								<span>Prefix (optional)</span>
								<input bind:value={prefix} placeholder="prod/vps-1" spellcheck="false" />
							</label>
							<div class="row">
								<label class="wbr-field">
									<span>Keep daily</span>
									<input type="number" min="1" bind:value={keepDaily} />
								</label>
								<label class="wbr-field">
									<span>Keep weekly</span>
									<input type="number" min="1" bind:value={keepWeekly} />
								</label>
							</div>
							<label class="toggle-field">
								<input type="checkbox" bind:checked={includeLogs} />
								<span>
									Include log files in backups
									<small class="hint">Site logs under each site’s logs/ plus /var/log/webor. Off by default to keep snapshots smaller.</small>
								</span>
							</label>
						</div>
					</details>
					<label class="wbr-field">
						<span>Access key</span>
						<input bind:value={accessKey} autocomplete="off" spellcheck="false" />
						{#if settings?.configured}
							<span class="hint">Leave blank to keep the existing key.</span>
						{/if}
					</label>
					<label class="wbr-field">
						<span>Secret key</span>
						<input type="password" bind:value={secretKey} autocomplete="new-password" />
						{#if settings?.configured}
							<span class="hint">Leave blank to keep the existing key.</span>
						{/if}
					</label>
					<label class="wbr-field">
						<span>Restic password</span>
						<input type="password" bind:value={resticPassword} autocomplete="new-password" />
						<span class="hint">
							{settings?.configured
								? 'Leave blank to keep the existing password.'
								: 'Encrypts the repository. Required on first configure.'}
						</span>
					</label>
					{#if settings?.repository}
						<p class="repo"><code>{settings.repository}</code></p>
					{/if}
					<div class="form-actions">
						<button class="wbr-btn" type="submit" disabled={saving}>
							<Icon name="check" size={15} />
							{saving ? 'Saving…' : 'Save (requires approval)'}
						</button>
						{#if settings?.configured}
							<button class="wbr-btn wbr-btn-ghost" type="button" disabled={saving} onclick={cancelEdit}>
								Cancel
							</button>
						{/if}
					</div>
				</form>
			{:else if settings}
				<div class="summary">
					<div class="summary-head">
						{#if !settings.restic_installed}
							<StatusPill tone="warn" label="restic missing" />
						{:else if settings.enabled || settings.configured}
							<StatusPill tone="ok" label="Configured" />
						{:else}
							<StatusPill tone="neutral" label="Not configured" />
						{/if}
					</div>
					<dl class="facts">
						<div>
							<dt>Bucket</dt>
							<dd>{settings.s3?.bucket || '—'}</dd>
						</div>
						<div>
							<dt>Endpoint</dt>
							<dd>{settings.s3?.endpoint || '—'}</dd>
						</div>
						{#if settings.s3?.region}
							<div>
								<dt>Region</dt>
								<dd>{settings.s3.region}</dd>
							</div>
						{/if}
						{#if settings.s3?.prefix}
							<div>
								<dt>Prefix</dt>
								<dd>{settings.s3.prefix}</dd>
							</div>
						{/if}
						<div>
							<dt>Schedule</dt>
							<dd>
								{describeCron(settings.schedule, timezone || undefined)}
								{#if settings.schedule}
									<code class="cron-raw">{settings.schedule}</code>
								{/if}
							</dd>
						</div>
						<div>
							<dt>Retention</dt>
							<dd>
								{settings.retention?.keep_daily ?? 7} daily · {settings.retention?.keep_weekly ?? 4} weekly
							</dd>
						</div>
						<div>
							<dt>Include logs</dt>
							<dd>{settings.include_logs ? 'Yes' : 'No'}</dd>
						</div>
						{#if settings.repository}
							<div class="wide">
								<dt>Repository</dt>
								<dd><code>{settings.repository}</code></dd>
							</div>
						{/if}
					</dl>
					<button class="wbr-btn wbr-btn-ghost" type="button" onclick={startEdit}>
						<Icon name="pencil" size={15} />
						Edit
					</button>
				</div>
			{/if}
		</Card>

		<div class="stack">
			<Card title="Run backup" description="Always a full snapshot of this VPS.">
				<button class="wbr-btn" type="button" disabled={running || !settings?.configured} onclick={runBackup}>
					<Icon name="upload" size={15} />
					{running ? 'Backing up…' : 'Backup now'}
				</button>
				{#if !settings?.configured}
					<p class="hint">Configure storage first, or download a backup file below (no S3 needed).</p>
				{/if}
			</Card>

			<Card title="Restore from S3" description="Newest snapshot first. Choose sites, then restore. Requires root approval.">
				{#if loadingSnapshots}
					<Skeleton lines={4} />
				{:else if !snapshots.length}
					<EmptyState
						icon="server"
						title="No snapshots yet"
						description={settings?.configured
							? 'Run a backup to create the first snapshot.'
							: 'Configure S3 storage, or use Restore from file below.'}
					/>
				{:else}
					<div class="snap-pick">
						<span class="snap-label" id="snap-list-label">Snapshot</span>
						<div class="snap-list" role="listbox" aria-labelledby="snap-list-label">
							{#each snapshots as s, i (snapId(s))}
								<button
									type="button"
									class="snap-row"
									class:active={selectedSnap === snapId(s)}
									role="option"
									aria-selected={selectedSnap === snapId(s)}
									onclick={() => pickSnapshot(snapId(s))}
								>
									<span class="snap-when">
										{formatSnapTime(s.time)}
										{#if i === 0}<small>Latest</small>{/if}
									</span>
									<span class="snap-meta">
										{s.short_id || s.id?.slice(0, 8) || '?'}{#if s.hostname} · {s.hostname}{/if}
									</span>
								</button>
							{/each}
						</div>
					</div>
					{#if loadingSites}
						<p class="hint">Loading sites…</p>
					{:else if activeSites.length}
						<div class="site-tools">
							<button class="wbr-btn wbr-btn-ghost sm" type="button" onclick={selectAllSites}>Select all</button>
							<button class="wbr-btn wbr-btn-ghost sm" type="button" onclick={() => (selectedSites = [])}>
								Clear
							</button>
						</div>
						<div class="sites">
							{#each activeSites as site (site.name)}
								<label class="check">
									<input
										type="checkbox"
										checked={selectedSites.includes(site.name)}
										onchange={() => toggleSite(site.name)}
									/>
									<span>{site.name}{#if site.type}<small> · {site.type}</small>{/if}</span>
								</label>
							{/each}
						</div>
					{:else if emptySnapshots.includes(selectedSnap)}
						<p class="hint">This snapshot contains no sites. Tick “Include panel state” to restore panel settings only.</p>
					{:else if selectedSnap}
						<label class="wbr-field">
							<span>Site names</span>
							<textarea
								bind:value={manualSites}
								rows="3"
								placeholder="one site per line, or comma-separated"
								spellcheck="false"
							></textarea>
						</label>
						<p class="hint">This snapshot has no site list. Enter the site names to restore or download.</p>
					{/if}
					<label class="check">
						<input type="checkbox" bind:checked={includePanel} />
						<span>Include panel state (SQLite)</span>
					</label>
					<label class="wbr-field">
						<span>File password</span>
						<input type="password" bind:value={downloadPassword} autocomplete="new-password" />
						<span class="hint">The download is encrypted with this password. Webor does not keep it.</span>
					</label>
					<div class="form-actions">
						<button class="wbr-btn" type="button" disabled={restoring || downloading !== '' || !selectedSnap} onclick={startRestore}>
							{restoring ? 'Restoring…' : 'Restore selected'}
						</button>
						<button
							class="wbr-btn wbr-btn-ghost"
							type="button"
							disabled={downloading !== '' || restoring || !selectedSnap}
							onclick={() => downloadArchive(downloadWhole)}
						>
							<Icon name="download" size={15} />
							{#if downloading}
								Preparing archive…
							{:else if downloadWhole}
								Download snapshot
							{:else}
								Download selected
							{/if}
						</button>
					</div>
					<p class="hint">
						{downloadWhole
							? 'No sites checked, so the download is the whole snapshot. Check sites to download only those.'
							: 'The download includes the checked sites' + (includePanel ? ' and panel state.' : '.')}
					</p>
				{/if}
			</Card>
		</div>
	</div>

	<div class="files">
		<Card
			title="Download backup file"
			description="An encrypted file with every site, its databases and the panel settings. No S3 needed."
		>
			<form
				class="form"
				onsubmit={(e) => {
					e.preventDefault();
					void createBackupFile();
				}}
			>
				<label class="wbr-field">
					<span>File password</span>
					<input type="password" bind:value={filePassword} autocomplete="new-password" required />
				</label>
				<label class="wbr-field">
					<span>Confirm password</span>
					<input type="password" bind:value={filePasswordConfirm} autocomplete="new-password" required />
					<span class="hint">
						At least {MIN_FILE_PASSWORD} characters. Keep it safe: without it the file cannot be restored.
					</span>
				</label>
				<div class="form-actions">
					<button class="wbr-btn" type="submit" disabled={creatingFile}>
						<Icon name="download" size={15} />
						{creatingFile ? 'Creating backup file…' : 'Create and download'}
					</button>
				</div>
			</form>
		</Card>

		<Card
			title="Restore from file"
			description="Upload a Webor backup file (.tar.gz.age) from this or another server. Requires root approval."
		>
			{#if !importInfo}
				<form
					class="form"
					onsubmit={(e) => {
						e.preventDefault();
						void openBackupFile();
					}}
				>
					<label class="wbr-field">
						<span>Backup file</span>
						<input type="file" accept=".age" onchange={onImportFileChange} required />
					</label>
					<label class="wbr-field">
						<span>File password</span>
						<input type="password" bind:value={importPassword} autocomplete="off" required />
					</label>
					{#if uploading}
						<progress max="100" value={uploadPct} aria-label="Upload progress"></progress>
					{/if}
					<div class="form-actions">
						<button class="wbr-btn" type="submit" disabled={uploading || opening || !importFile}>
							<Icon name="upload" size={15} />
							{uploading ? `Uploading… ${uploadPct}%` : opening ? 'Opening…' : 'Upload and open'}
						</button>
					</div>
				</form>
			{:else}
				<div class="form">
					<p class="import-meta">
						From <strong>{importInfo.hostname || 'unknown server'}</strong>
						{#if importInfo.created_at}· {new Date(importInfo.created_at).toLocaleString()}{/if}
						{#if importInfo.webor_version}· Webor {importInfo.webor_version}{/if}
					</p>
					{#if importInfo.sites.length}
						<div class="sites">
							{#each importInfo.sites as site (site.name)}
								<label class="check">
									<input
										type="checkbox"
										checked={importSites.includes(site.name)}
										onchange={() => toggleImportSite(site.name)}
									/>
									<span>{site.name}{#if site.type}<small> · {site.type}</small>{/if}</span>
								</label>
							{/each}
						</div>
					{:else}
						<p class="hint">This file contains no sites.</p>
					{/if}
					{#if importInfo.has_panel}
						<label class="check">
							<input type="checkbox" bind:checked={importPanel} />
							<span>Include panel state (SQLite)</span>
						</label>
					{/if}
					<p class="hint">Restoring overwrites the selected sites’ files. Install any database engines they use from the Databases page first.</p>
					<div class="form-actions">
						<button class="wbr-btn" type="button" disabled={importRestoring} onclick={startImportRestore}>
							<Icon name="download" size={15} />
							{importRestoring ? 'Restoring…' : 'Restore selected'}
						</button>
						<button class="wbr-btn wbr-btn-ghost" type="button" disabled={importRestoring} onclick={closeImport}>
							Close file
						</button>
					</div>
				</div>
			{/if}
		</Card>
	</div>

	<section class="logs" aria-labelledby="backup-logs-heading">
		<div class="logs-head">
			<h2 id="backup-logs-heading">Run logs</h2>
			<p>Host backup runs under /var/log/webor.</p>
		</div>
		<LogViewer
			listUrl="/api/system/log-files"
			readUrl={(file, lines) => `/api/system/log-files/${encodeURIComponent(file)}?lines=${lines}`}
			streams={backupStreams}
			downloadPrefix="backup"
		/>
	</section>
{/if}

<style>
	.layout {
		display: grid;
		grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
		gap: 1rem;
		align-items: start;
		position: relative;
	}
	.layout.refreshing {
		opacity: 0.72;
		pointer-events: none;
	}
	.refresh {
		position: absolute;
		top: -0.15rem;
		right: 0;
		margin: 0;
		font-size: 0.78rem;
		font-weight: 600;
		color: var(--muted);
		z-index: 1;
	}
	.stack {
		display: grid;
		gap: 1rem;
	}
	.files {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(22rem, 100%), 1fr));
		gap: 1rem;
		align-items: start;
		margin-top: 1rem;
	}
	.import-meta {
		margin: 0;
		font-size: 0.88rem;
		color: var(--muted);
	}
	progress {
		width: 100%;
	}
	.logs {
		display: grid;
		gap: 0.65rem;
		margin-top: 1rem;
	}
	.logs-head h2 {
		margin: 0;
		font-size: 1rem;
	}
	.logs-head p {
		margin: 0.2rem 0 0;
		font-size: 0.85rem;
		color: var(--muted);
	}
	.form {
		display: grid;
		gap: 0.75rem;
	}
	.form-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}
	.more {
		border: 1px solid var(--border, #e5e7eb);
		border-radius: var(--radius);
		padding: 0.65rem 0.75rem;
	}
	.more summary {
		cursor: pointer;
		font-weight: 600;
		font-size: 0.9rem;
	}
	.more-body {
		display: grid;
		gap: 0.75rem;
		margin-top: 0.75rem;
	}
	.site-tools {
		display: flex;
		flex-wrap: wrap;
		gap: 0.35rem;
		margin-top: 0.35rem;
	}
	textarea {
		width: 100%;
		resize: vertical;
		font: inherit;
	}
	.row {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 0.75rem;
	}
	.hint {
		margin: 0.35rem 0 0;
		font-size: 0.8rem;
		color: var(--muted);
	}
	.toggle-field {
		display: flex;
		align-items: flex-start;
		gap: 0.65rem;
		font-size: 0.9rem;
		font-weight: 600;
		color: var(--text);
	}
	.toggle-field input {
		margin-top: 0.2rem;
	}
	.toggle-field .hint {
		display: block;
		font-weight: 400;
	}
	.warn {
		margin: 0 0 0.85rem;
		padding: 0.7rem 0.85rem;
		border-radius: var(--radius);
		background: var(--warn-soft, #fef3c7);
		color: var(--text);
		font-size: 0.9rem;
	}
	.warn p {
		margin: 0;
	}
	.warn .cmd {
		margin: 0.4rem 0 0;
		padding: 0.5rem 0.65rem;
		overflow: auto;
		font-size: 0.8rem;
		white-space: pre-wrap;
		background: var(--surface, #fff);
		border-radius: calc(var(--radius) - 2px);
	}
	.repo {
		margin: 0;
		font-size: 0.8rem;
		word-break: break-all;
		color: var(--muted);
	}
	.summary {
		display: grid;
		gap: 0.85rem;
	}
	.summary-head {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}
	.facts {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: 0.65rem 1rem;
		margin: 0;
	}
	.facts .wide {
		grid-column: 1 / -1;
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
		word-break: break-word;
	}
	.cron-raw {
		margin-left: 0.35rem;
		font-size: 0.78rem;
		color: var(--muted);
	}
	.snap-pick {
		display: grid;
		gap: 0.35rem;
		margin-bottom: 0.75rem;
	}
	.snap-label {
		font-size: 0.82rem;
		font-weight: 700;
	}
	.snap-list {
		display: grid;
		gap: 0.3rem;
		max-height: 14rem;
		overflow: auto;
		padding: 0.25rem;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface-2, var(--surface));
	}
	.snap-row {
		display: grid;
		gap: 0.1rem;
		width: 100%;
		padding: 0.45rem 0.55rem;
		border: 0;
		border-radius: calc(var(--radius) - 2px);
		background: transparent;
		color: var(--text);
		text-align: left;
		cursor: pointer;
		font: inherit;
	}
	.snap-row:hover {
		background: var(--surface-3, var(--surface));
	}
	.snap-row.active {
		background: var(--accent-soft, #e8eefc);
	}
	.snap-when {
		font-size: 0.9rem;
		font-weight: 650;
	}
	.snap-when small {
		margin-left: 0.35rem;
		font-size: 0.72rem;
		font-weight: 700;
		color: var(--accent, #2b3fd6);
	}
	.snap-meta {
		font-size: 0.78rem;
		color: var(--muted);
	}
	.sites {
		display: grid;
		gap: 0.35rem;
		margin: 0.5rem 0 0.75rem;
		max-height: 12rem;
		overflow: auto;
	}
	.check {
		display: flex;
		align-items: flex-start;
		gap: 0.5rem;
		font-size: 0.88rem;
	}
	.check small {
		color: var(--muted);
	}
	@media (max-width: 960px) {
		.layout {
			grid-template-columns: 1fr;
		}
	}
</style>
