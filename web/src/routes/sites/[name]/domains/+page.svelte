<script lang="ts">
	import { onMount } from 'svelte';
	import Card from '#lib/components/Card.svelte';
	import CopyField from '#lib/components/CopyField.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import StatusPill from '#lib/components/StatusPill.svelte';
	import { getSite } from '#lib/site/context.svelte.ts';
	import { request, errorMessage } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { confirmDialog } from '#lib/stores/confirm.svelte.ts';
	import { overview } from '#lib/stores/overview.svelte.ts';
	import { isManagedProxy } from '#lib/siteNav.ts';
	import { siteStatus } from '#lib/siteStatus.ts';

	const site = getSite();

	type DnsItem = { record: string; host: string; want?: string; got?: string; status: string; detail?: string };

	function nonEmptyIPs(list?: string[] | null): string[] {
		return (list || []).map((s) => s.trim()).filter(Boolean);
	}

	let dnsItems = $state.raw<DnsItem[]>([]);
	let dnsCanCert = $state(false);
	let dnsChecked = $state(false);
	let dnsLoading = $state(false);
	let dnsError = $state('');
	let expectedA = $state('');

	let httpsBusy = $state(false);
	let httpsError = $state('');

	let subdomains = $state.raw<string[]>([]);
	let subLoading = $state(true);
	let subName = $state('');
	let subBusy = $state(false);
	let subRemoving = $state('');
	let managedQuery = $state('');
	let zoneBusy = $state(false);
	let proxyTargets = $state('');
	let reservedLabels = $state('');
	let siteManageBusy = $state(false);

	type PanelInfo = {
		domain?: string;
		parent_site?: string;
		port?: number;
		listen?: string;
		listen_host?: string;
		public_listen?: boolean;
		expected_a?: string[];
		expected_aaaa?: string[];
	};
	let panel = $state.raw<PanelInfo | null>(null);
	let panelLoading = $state(true);
	let panelLabel = $state('panel');
	let panelBusy = $state(false);
	let panelListenBusy = $state(false);
	let panelDnsBusy = $state(false);
	let panelDnsChecked = $state(false);
	let panelDnsCanCert = $state(false);
	let panelDnsError = $state('');
	/** Server public IPs for A/AAAA copy (independent of panel card load). */
	let serverIPv4s = $state.raw<string[]>([]);
	let serverIPv6s = $state.raw<string[]>([]);

	let subPreview = $derived.by(() => {
		const s = subName.trim().toLowerCase();
		if (!s) return '';
		return s.includes('.') ? s : `${s}.${site.name}`;
	});

	let panelPreview = $derived.by(() => {
		const label = panelLabel.trim().toLowerCase();
		if (!label) return '';
		return label.includes('.') ? label : `${label}.${site.name}`;
	});

	let panelOwnedHere = $derived(
		!!panel?.domain && (panel.parent_site || '').toLowerCase() === site.name.toLowerCase()
	);
	let showPanelCard = $derived(panelLoading || !panel?.domain || panelOwnedHere);
	let panelScheme = $derived(site.https ? 'https' : 'http');

	let serverIPv4 = $derived(serverIPv4s[0] || '');
	let hasServerIP = $derived(serverIPv4s.length > 0 || serverIPv6s.length > 0);

	let overviewReady = $derived(overview.data != null);
	let classifyingSubs = $derived(subdomains.length > 0 && !overviewReady);
	let primarySubs = $derived(
		subdomains.filter((sub) => {
			const child = childSite(sub);
			if (child) return !isManagedProxy(child);
			return overviewReady;
		})
	);
	let managedSubs = $derived(subdomains.filter((sub) => isManagedProxy(childSite(sub))));
	let filteredManagedSubs = $derived.by(() => {
		const q = managedQuery.trim().toLowerCase();
		if (!q) return managedSubs;
		return managedSubs.filter((sub) => sub.toLowerCase().includes(q));
	});

	function statusTone(s: string): 'ok' | 'warn' | 'danger' | 'neutral' {
		if (s === 'ok' || s === 'pass') return 'ok';
		if (s === 'warn' || s === 'missing') return 'warn';
		if (s === 'fail' || s === 'error' || s === 'mismatch') return 'danger';
		return 'neutral';
	}

	function mergeExpectedIPs(data: { expected_a?: string[]; expected_aaaa?: string[] }) {
		const a = nonEmptyIPs(data.expected_a);
		const aaaa = nonEmptyIPs(data.expected_aaaa);
		if (a.length) serverIPv4s = a;
		if (aaaa.length) serverIPv6s = aaaa;
		if (!expectedA.trim() && a[0]) expectedA = a[0];
	}

	async function checkDNS() {
		dnsLoading = true;
		dnsError = '';
		try {
			const q = expectedA.trim() ? `?a=${encodeURIComponent(expectedA.trim())}` : '';
			const r = await request<{
				can_issue_certificate?: boolean;
				reports?: { items: DnsItem[] }[];
				expected_a?: string[];
				expected_aaaa?: string[];
			}>(site.path(`/dns${q}`));
			if (!r.ok) {
				dnsError = r.data.error || 'DNS check failed';
				return;
			}
			dnsItems = r.data.reports?.[0]?.items || [];
			dnsCanCert = !!r.data.can_issue_certificate;
			dnsChecked = true;
			mergeExpectedIPs(r.data);
		} catch (e) {
			dnsError = errorMessage(e);
		} finally {
			dnsLoading = false;
		}
	}

	async function setHttps(enable: boolean) {
		if (!enable) {
			const ok = await confirmDialog({
				title: 'Disable HTTPS?',
				message: `${site.name} will be served over plain HTTP only.`,
				confirmLabel: 'Disable HTTPS',
				danger: true
			});
			if (!ok) return;
		}
		httpsBusy = true;
		httpsError = '';
		try {
			const r = await request<{ https?: boolean; lab_disabled?: boolean }>(site.path('/https'), {
				method: 'POST',
				json: { enable }
			});
			if (!r.ok) {
				const msg = r.data.error || r.data.message || 'Could not update HTTPS';
				if (r.data.lab_disabled || /\blab\b/i.test(msg)) site.labDisabled = true;
				httpsError = msg;
				return;
			}
			site.setHttps(r.data.https ?? enable);
			toasts.success(enable ? 'HTTPS enabled' : 'HTTPS disabled');
			void overview.refresh();
		} catch (e) {
			httpsError = errorMessage(e);
		} finally {
			httpsBusy = false;
		}
	}

	async function loadSubdomains() {
		if (site.isChild) {
			subLoading = false;
			return;
		}
		subLoading = true;
		try {
			const r = await request<{ subdomains?: string[] }>(site.path('/databases'));
			if (r.ok) subdomains = r.data.subdomains || [];
		} catch {
			// list stays as-is
		} finally {
			subLoading = false;
		}
	}

	async function loadPanel() {
		panelLoading = true;
		try {
			const r = await request<PanelInfo>('/api/panel');
			if (r.ok) {
				mergeExpectedIPs(r.data);
				if (!site.isChild) {
					panel = {
						domain: r.data.domain || '',
						parent_site: r.data.parent_site || '',
						port: r.data.port,
						listen: r.data.listen || '',
						listen_host: r.data.listen_host || '',
						public_listen: !!r.data.public_listen,
						expected_a: nonEmptyIPs(r.data.expected_a),
						expected_aaaa: nonEmptyIPs(r.data.expected_aaaa)
					};
				}
			}
		} catch {
			// panel card stays as-is
		} finally {
			panelLoading = false;
		}
	}

	async function enablePanel(e: SubmitEvent) {
		e.preventDefault();
		const raw = panelLabel.trim().toLowerCase();
		const label = raw.includes('.') ? raw.split('.')[0]! : raw;
		if (!label) return;
		const elsewhere =
			!!panel?.domain &&
			(panel.parent_site || '').toLowerCase() !== site.name.toLowerCase();
		if (elsewhere) {
			const ok = await confirmDialog({
				title: 'Move panel access?',
				message: `Panel is currently at ${panel?.domain} under ${panel?.parent_site}. Move it to ${panelPreview} on this site?`,
				confirmLabel: 'Move'
			});
			if (!ok) return;
		}
		panelBusy = true;
		try {
			const r = await request<PanelInfo & { label?: string }>('/api/panel/domain', {
				method: 'PUT',
				json: { parent: site.name, label }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not enable panel access');
				return;
			}
			toasts.success(
				elsewhere
					? `Panel moved to ${r.data.domain || panelPreview}`
					: `Panel published at ${r.data.domain || panelPreview}`
			);
			panelDnsChecked = false;
			panelDnsError = '';
			await loadPanel();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			panelBusy = false;
		}
	}

	async function disablePanel() {
		const domain = panel?.domain || 'panel domain';
		const ok = await confirmDialog({
			title: 'Disable panel access?',
			message: `${domain} will no longer serve the control panel. The high-port IP fallback will be restored.`,
			confirmLabel: 'Disable',
			danger: true
		});
		if (!ok) return;
		panelBusy = true;
		try {
			const r = await request<{ warning?: string }>('/api/panel/domain', { method: 'DELETE' });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not disable panel access');
				return;
			}
			toasts.success('Panel access disabled');
			if (r.data.warning) toasts.error(r.data.warning);
			panelDnsChecked = false;
			panelDnsError = '';
			await loadPanel();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			panelBusy = false;
		}
	}

	async function restrictPublicListen() {
		if (!panel?.domain) return;
		if (!panelDnsChecked || !panelDnsCanCert) {
			toasts.error('Check DNS first — Restrict is available when the A record is green.');
			return;
		}
		const panelURL = `${panelScheme}://${panel.domain}`;
		// Open hostname in a separate tab so the operator can verify before locking IP:port.
		window.open(panelURL, '_blank', 'noopener,noreferrer');
		const ok = await confirmDialog({
			title: 'Confirm panel hostname works?',
			message: `We opened ${panel.domain} in a new tab. Switch to that tab and confirm the panel loads. Only then approve — public IP:${panel.port || 'port'} will stop working and this tab may disconnect.`,
			details: [
				`Keep using ${panel.domain} after this`,
				'Disable Panel access or run sudo wbr panel listen -host 0.0.0.0 to restore IP access'
			],
			confirmLabel: 'Hostname works — close IP access',
			cancelLabel: 'Cancel',
			danger: true
		});
		if (!ok) return;
		panelListenBusy = true;
		try {
			const r = await request<PanelInfo & { restarting?: boolean }>('/api/panel/listen', {
				method: 'POST',
				json: { host: '127.0.0.1' }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not restrict public access');
				return;
			}
			toasts.success(`Public IP access closed. Continue on ${panel.domain} (panel is restarting).`);
			await new Promise((res) => setTimeout(res, 800));
			await loadPanel();
		} catch {
			// Restart can drop the in-flight connection; treat as likely success.
			toasts.success(`Restrict applied. If this tab dies, reopen ${panel.domain}.`);
			await new Promise((res) => setTimeout(res, 800));
			try {
				await loadPanel();
			} catch {
				/* ignore */
			}
		} finally {
			panelListenBusy = false;
		}
	}

	async function checkPanelDNS() {
		panelDnsBusy = true;
		panelDnsError = '';
		try {
			const q = expectedA.trim() ? `?a=${encodeURIComponent(expectedA.trim())}` : '';
			const r = await request<{
				can_issue_certificate?: boolean;
				expected_a?: string[];
				expected_aaaa?: string[];
			}>(`/api/panel/dns${q}`);
			if (!r.ok) {
				panelDnsError = r.data.error || 'DNS check failed';
				return;
			}
			panelDnsCanCert = !!r.data.can_issue_certificate;
			panelDnsChecked = true;
			mergeExpectedIPs(r.data);
		} catch (e) {
			panelDnsError = errorMessage(e);
		} finally {
			panelDnsBusy = false;
		}
	}

	async function addSubdomain(e: SubmitEvent) {
		e.preventDefault();
		const sub = subPreview;
		if (!sub) return;
		subBusy = true;
		try {
			const r = await request(site.path('/subdomains'), { method: 'POST', json: { name: sub } });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not add subdomain');
				return;
			}
			toasts.success(`Created ${sub}`);
			subName = '';
			await loadSubdomains();
			void overview.refresh();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			subBusy = false;
		}
	}

	function splitList(raw: string): string[] {
		return raw
			.split(/[\s,]+/)
			.map((s) => s.trim().toLowerCase())
			.filter(Boolean);
	}

	async function saveSiteManage(e: SubmitEvent) {
		e.preventDefault();
		siteManageBusy = true;
		try {
			const r = await request(site.path('/site-manage'), {
				method: 'PUT',
				json: {
					proxy_targets: splitList(proxyTargets),
					reserved_labels: splitList(reservedLabels)
				}
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not save site-manage settings');
				return;
			}
			toasts.success('Site-manage settings saved');
			await site.load();
		} catch (err) {
			toasts.error(errorMessage(err));
		} finally {
			siteManageBusy = false;
		}
	}

	async function setZone(on: boolean) {
		zoneBusy = true;
		try {
			const r = await request(site.path('/zone'), { method: 'PUT', json: { zone: on } });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not update zone');
				return;
			}
			site.setZone(on);
			toasts.success(on ? 'Zone enabled — this site can have subdomains' : 'Zone disabled');
			await loadSubdomains();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			zoneBusy = false;
		}
	}

	function childSite(name: string) {
		return overview.sites.find((s) => s.name.toLowerCase() === name.toLowerCase());
	}

	async function removeSubdomain(sub: string) {
		const child = childSite(sub);
		const managed = isManagedProxy(child);
		const ok = await confirmDialog({
			title: `Delete ${sub}?`,
			message: 'This permanently removes:',
			details: managed
				? [
						'Its reverse-proxy routes and panel record',
						`${child?.managed_by || 'The creating app'} may recreate this hostname`
					]
				: ['Its site user', `Files under /srv/sites/${sub}/`, 'Its routes'],
			confirmLabel: 'Delete subdomain',
			danger: true,
			typeToConfirm: sub
		});
		if (!ok) return;
		subRemoving = sub;
		try {
			const r = await request(site.path(`/subdomains/${encodeURIComponent(sub)}`), { method: 'DELETE' });
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not delete subdomain');
				return;
			}
			toasts.success(`Deleted ${sub}`);
			await loadSubdomains();
			void overview.refresh();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			subRemoving = '';
		}
	}

	onMount(() => {
		void loadSubdomains();
		void loadPanel();
		void overview.ensure(30_000);
		proxyTargets = (site.site?.site_manage?.proxy_targets || []).join(', ');
		reservedLabels = (site.site?.site_manage?.reserved_labels || []).join(', ');
	});
</script>

<div class="layout">
	<div class="col">
		<Card title="HTTPS" description="Certificates are issued and renewed automatically by Caddy">
			<div class="https">
				<span class={['shield', site.https && 'on']} aria-hidden="true">
					<Icon name={site.https ? 'lock' : 'shield'} size={22} />
				</span>
				<div class="https-text">
					<strong>{site.https ? 'HTTPS is on' : 'HTTPS is off'}</strong>
					<span>
						{#if site.https}
							Visitors are redirected to <code>https://{site.name}</code>.
						{:else if site.labDisabled}
							Enabling HTTPS is disabled in this lab environment.
						{:else if dnsChecked && dnsCanCert}
							DNS is ready. You can enable HTTPS now.
						{:else}
							Run the DNS check first; issuance needs a correct A record.
						{/if}
					</span>
				</div>
				{#if site.https}
					<button class="wbr-btn wbr-btn-ghost sm" type="button" disabled={httpsBusy} onclick={() => setHttps(false)}>
						{httpsBusy ? 'Working…' : 'Disable'}
					</button>
				{:else if !site.labDisabled}
					<button
						class="wbr-btn sm"
						type="button"
						disabled={httpsBusy || !dnsCanCert}
						title={dnsCanCert ? undefined : 'Run a passing DNS check first'}
						onclick={() => setHttps(true)}
					>
						{httpsBusy ? 'Enabling…' : 'Enable HTTPS'}
					</button>
				{/if}
			</div>
			{#if httpsError}<p class="wbr-error" role="alert">{httpsError}</p>{/if}
		</Card>

		<Card title="DNS check" description="Point the domain at this server, then check the records">
			{#if hasServerIP}
				<div class="dns-ip" role="note">
					<p class="dns-ip-lead">Point an A record for this domain to:</p>
					{#each serverIPv4s as ip (ip)}
						<CopyField label="A" value={ip} />
					{/each}
					{#each serverIPv6s as ip (ip)}
						<CopyField label="AAAA" value={ip} />
					{/each}
				</div>
			{:else}
				<p class="wbr-muted dns-ip-missing">
					Server IP not configured yet — enter the public IP below or set Expected A during install.
				</p>
			{/if}
			<form
				class="dns-form"
				onsubmit={(e) => {
					e.preventDefault();
					void checkDNS();
				}}
			>
				<label class="wbr-field">
					<span>Expected A (override)</span>
					<input
						bind:value={expectedA}
						placeholder={serverIPv4 || 'public IPv4'}
						spellcheck="false"
					/>
				</label>
				<button class="wbr-btn" type="submit" disabled={dnsLoading}>
					<Icon name="search" size={15} />
					{dnsLoading ? 'Checking…' : 'Check DNS'}
				</button>
			</form>
			{#if dnsError}<p class="wbr-error" role="alert">{dnsError}</p>{/if}
			{#if dnsLoading && !dnsChecked}
				<Skeleton lines={3} />
			{:else if dnsChecked}
				<div class={['summary', dnsCanCert ? 'good' : 'bad']} role="status">
					<Icon name={dnsCanCert ? 'check' : 'alert'} size={16} />
					{dnsCanCert ? 'DNS is ready for certificate issuance' : 'DNS is not ready for HTTPS yet'}
				</div>
				{#if dnsItems.length}
					<div class="table-wrap">
						<table class="wbr-table">
							<thead>
								<tr><th>Record</th><th>Host</th><th>Status</th><th>Value</th></tr>
							</thead>
							<tbody>
								{#each dnsItems as item, i (item.record + item.host + i)}
									<tr>
										<td><code>{item.record}</code></td>
										<td class="host">{item.host}</td>
										<td><StatusPill tone={statusTone(item.status)} label={item.status} /></td>
										<td class="val">
											{item.got || item.detail || '—'}
											{#if item.want && item.got && item.want !== item.got}
												<span class="want">want {item.want}</span>
											{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}
			{/if}
		</Card>
	</div>

	<div class="col">
		{#if site.isChild && !site.zone}
			<Card title="Subdomain">
				{#if site.managedProxy}
					<p class="wbr-muted">
						This hostname is a subdomain of
						<a href={`/sites/${encodeURIComponent(site.parent)}/domains`}>{site.parent}</a> and is managed by
						<a href={`/sites/${encodeURIComponent(site.managedBy)}`}>{site.managedBy}</a>. DNS and HTTPS stay
						here. Zone hosting does not apply to a reverse-proxied tenant.
					</p>
				{:else}
					<p class="wbr-muted">
						This site is a subdomain of
						<a href={`/sites/${encodeURIComponent(site.parent)}/domains`}>{site.parent}</a>. Manage subdomains on
						the parent — or enable <strong>Zone</strong> below to host tenants under this hostname (e.g.
						<code>app.{site.name}</code>).
					</p>
					<div class="zone-row">
						<label class="zone-toggle">
							<input
								type="checkbox"
								checked={false}
								disabled={zoneBusy}
								onchange={(e) => setZone((e.currentTarget as HTMLInputElement).checked)}
							/>
							<span>Zone — allow subdomains under this site</span>
						</label>
					</div>
				{/if}
			</Card>
		{:else}
			{#if site.zone}
				<Card title="Zone">
					<p class="wbr-muted">
						This site is a zone under
						<a href={`/sites/${encodeURIComponent(site.parent)}/domains`}>{site.parent}</a>. SDK managers
						create tenants here; disable zone only after removing children.
					</p>
					<button class="wbr-btn-danger sm" type="button" disabled={zoneBusy} onclick={() => setZone(false)}>
						{zoneBusy ? '…' : 'Disable zone'}
					</button>
				</Card>
			{/if}
			<Card title="Subdomains" description="Separate sites that share this site's databases and cache" flush>
				{#if (subLoading && subdomains.length === 0) || classifyingSubs}
					<div class="pad"><Skeleton lines={2} /></div>
				{:else if primarySubs.length === 0 && managedSubs.length === 0}
					<EmptyState icon="globe" title="No subdomains" description={`e.g. app.${site.name} or api.${site.name}`} compact />
				{:else if primarySubs.length}
					<ul class="subs">
						{#each primarySubs as sub (sub)}
							<li>
								<Icon name="globe" size={15} />
								<a href={`/sites/${encodeURIComponent(sub)}`}>{sub}</a>
								<button
									class="wbr-btn-danger sm"
									type="button"
									disabled={subRemoving === sub}
									onclick={() => removeSubdomain(sub)}
									aria-label={`Delete ${sub}`}
								>
									{#if subRemoving === sub}…{:else}<Icon name="trash" size={13} />{/if}
								</button>
							</li>
						{/each}
					</ul>
				{/if}
				{#snippet footer()}
					<form class="add-sub" onsubmit={addSubdomain}>
						<label class="wbr-field">
							<span class="visually-hidden">New subdomain</span>
							<input
								name="subdomain"
								bind:value={subName}
								placeholder={`app.${site.name}`}
								autocomplete="off"
								spellcheck="false"
								disabled={subBusy}
								required
							/>
							{#if subPreview && subPreview !== subName.trim().toLowerCase()}
								<span class="hint">Creates <code>{subPreview}</code></span>
							{/if}
						</label>
						<button class="wbr-btn" type="submit" disabled={subBusy || !subPreview}>
							<Icon name="plus" size={15} />
							{subBusy ? 'Adding…' : 'Add'}
						</button>
					</form>
				{/snippet}
			</Card>

			{#if managedSubs.length}
				<Card title="Managed hosts" description="Reverse-proxied hostnames created for this zone" flush>
					{#snippet actions()}
						<span class="wbr-badge info">{managedSubs.length}</span>
					{/snippet}
					<div class="managed-toolbar">
						<label class="managed-search">
							<Icon name="search" size={14} />
							<span class="visually-hidden">Search managed hosts</span>
							<input
								bind:value={managedQuery}
								placeholder="Search hostnames…"
								autocomplete="off"
								spellcheck="false"
							/>
						</label>
						<span class="managed-count">{filteredManagedSubs.length} of {managedSubs.length}</span>
					</div>
					{#if filteredManagedSubs.length === 0}
						<p class="wbr-muted managed-empty">No managed hosts match.</p>
					{:else}
						<div class="table-wrap">
							<table class="wbr-table managed-table">
								<thead>
									<tr>
										<th>Hostname</th>
										<th>HTTPS</th>
										<th>Status</th>
										<th><span class="visually-hidden">Actions</span></th>
									</tr>
								</thead>
								<tbody>
									{#each filteredManagedSubs as sub (sub)}
										{@const child = childSite(sub)}
										<tr>
											<td>
												<a class="managed-host" href={`/sites/${encodeURIComponent(sub)}`}>{sub}</a>
												{#if child?.managed_by}
													<span class="wbr-badge info" title={`Managed by ${child.managed_by}`}>
														managed by {child.managed_by}
													</span>
												{/if}
											</td>
											<td>
												{#if child?.https}
													<span class="wbr-badge ok"><Icon name="lock" size={11} /> HTTPS</span>
												{:else if child}
													<span class="wbr-badge warn">HTTP only</span>
												{:else}
													<span class="wbr-muted">—</span>
												{/if}
											</td>
											<td>
												{#if child}
													{@const st = siteStatus(child)}
													<StatusPill tone={st.tone} label={st.label} />
												{:else}
													<span class="wbr-muted">—</span>
												{/if}
											</td>
											<td class="managed-actions">
												<button
													class="wbr-btn-danger sm"
													type="button"
													disabled={subRemoving === sub}
													onclick={() => removeSubdomain(sub)}
													aria-label={`Delete ${sub}`}
												>
													{#if subRemoving === sub}…{:else}<Icon name="trash" size={13} />{/if}
												</button>
											</td>
										</tr>
									{/each}
								</tbody>
							</table>
						</div>
					{/if}
				</Card>
			{/if}

			{#if showPanelCard}
				<Card title="Panel access" description="Publish the control panel on a subdomain of this site">
					{#if panelLoading}
						<Skeleton lines={2} />
					{:else if panelOwnedHere && panel}
						<div class="panel-active">
							<a class="panel-host" href={`${panelScheme}://${panel.domain}`} target="_blank" rel="noopener noreferrer">
								{panel.domain}
							</a>
							<div class="panel-dns-note">
								{#if hasServerIP}
									<p class="wbr-muted">
										Point an A record for <code>{panel.domain}</code> to:
									</p>
									<div class="dns-ip panel-dns-ips">
										{#each serverIPv4s as ip (ip)}
											<CopyField label="A" value={ip} />
										{/each}
										{#each serverIPv6s as ip (ip)}
											<CopyField label="AAAA" value={ip} />
										{/each}
									</div>
									<p class="wbr-muted">
										Then Check DNS. When DNS is green, verify the panel in a new tab, then approve closing
										public IP access.
									</p>
								{:else}
									<p class="wbr-muted">
										Point an A/AAAA record for <code>{panel.domain}</code> at this server, then Check DNS.
										When DNS is green, verify the panel in a new tab, then approve closing public IP access.
									</p>
								{/if}
							</div>
							<div class="panel-actions">
								<button
									class="wbr-btn wbr-btn-ghost sm"
									type="button"
									disabled={panelDnsBusy}
									onclick={() => void checkPanelDNS()}
								>
									<Icon name="search" size={15} />
									{panelDnsBusy ? 'Checking…' : 'Check DNS'}
								</button>
								{#if !panel.public_listen}
									<span class="panel-locked wbr-muted">Public IP closed (localhost only)</span>
								{:else if panelDnsChecked && panelDnsCanCert}
									<button
										class="wbr-btn wbr-btn-ghost sm"
										type="button"
										disabled={panelListenBusy || panelBusy}
										onclick={() => void restrictPublicListen()}
									>
										<Icon name="lock" size={15} />
										{panelListenBusy ? 'Restricting…' : 'Restrict public access'}
									</button>
								{:else if panelDnsChecked}
									<span class="panel-locked wbr-muted">Fix DNS, then Restrict appears</span>
								{:else}
									<span class="panel-locked wbr-muted">Check DNS first to close IP access</span>
								{/if}
								<button
									class="wbr-btn wbr-btn-ghost sm"
									type="button"
									disabled={panelBusy || panelListenBusy}
									onclick={() => void disablePanel()}
								>
									{panelBusy ? 'Working…' : 'Disable'}
								</button>
							</div>
							{#if panelDnsError}<p class="wbr-error" role="alert">{panelDnsError}</p>{/if}
							{#if panelDnsChecked}
								<div class="panel-status" role="status">
									<StatusPill
										tone={panelDnsCanCert ? 'ok' : 'warn'}
										label={panelDnsCanCert ? 'DNS ready' : 'DNS not ready'}
									/>
								</div>
							{/if}
						</div>
					{:else}
						<form class="panel-form" onsubmit={enablePanel}>
							<label class="wbr-field">
								<span>Subdomain label</span>
								<input
									bind:value={panelLabel}
									placeholder="panel"
									autocomplete="off"
									spellcheck="false"
									disabled={panelBusy}
									required
								/>
								{#if panelPreview}
									<span class="hint">Publishes at <code>{panelPreview}</code></span>
								{/if}
							</label>
							<button class="wbr-btn" type="submit" disabled={panelBusy || !panelPreview}>
								{panelBusy ? 'Enabling…' : 'Enable'}
							</button>
						</form>
					{/if}
				</Card>
			{/if}
		{/if}
		<Card title="Site-manage grants" description="Allow this site process to reverse-proxy new hostnames to another app, and reserve extra DNS labels on a zone.">
			<form class="site-manage-form" onsubmit={saveSiteManage}>
				<label class="wbr-field">
					<span>Proxy targets</span>
					<input
						bind:value={proxyTargets}
						placeholder="guest.example.com"
						autocomplete="off"
						spellcheck="false"
						disabled={siteManageBusy}
					/>
					<span class="hint">Comma-separated hostnames this site may use as <code>upstream_site</code>. Empty means proxy only to itself.</span>
				</label>
				<label class="wbr-field">
					<span>Reserved labels</span>
					<input
						bind:value={reservedLabels}
						placeholder="www, api, app"
						autocomplete="off"
						spellcheck="false"
						disabled={siteManageBusy}
					/>
					<span class="hint">Extra labels blocked for SDK <code>AddSubdomain</code> under this zone. Built-in names such as <code>admin</code> and <code>www</code> are always reserved.</span>
				</label>
				<button class="wbr-btn" type="submit" disabled={siteManageBusy}>
					{siteManageBusy ? 'Saving…' : 'Save grants'}
				</button>
			</form>
		</Card>
	</div>
</div>

<style>
	.layout {
		display: grid;
		grid-template-columns: minmax(0, 1.4fr) minmax(17rem, 1fr);
		gap: 1rem;
		align-items: start;
	}

	.col {
		display: grid;
		gap: 1rem;
		min-width: 0;
	}

	.https {
		display: flex;
		align-items: center;
		gap: 0.85rem;
		flex-wrap: wrap;
	}

	.shield {
		display: grid;
		place-items: center;
		width: 2.8rem;
		height: 2.8rem;
		border-radius: 12px;
		background: var(--warn-soft);
		color: var(--warn);
	}

	.shield.on {
		background: var(--ok-soft);
		color: var(--ok);
	}

	.https-text {
		display: grid;
		flex: 1;
		min-width: 12rem;
	}

	.https-text span {
		font-size: 0.85rem;
		color: var(--muted);
	}

	.dns-ip {
		display: flex;
		flex-wrap: wrap;
		gap: 0.45rem;
		align-items: center;
		margin-bottom: 0.85rem;
	}

	.dns-ip-lead {
		margin: 0;
		width: 100%;
		font-size: 0.85rem;
		font-weight: 600;
	}

	.dns-ip-missing {
		margin: 0 0 0.85rem;
		font-size: 0.85rem;
	}

	.dns-form {
		display: flex;
		gap: 0.6rem;
		align-items: flex-end;
		flex-wrap: wrap;
		margin-bottom: 0.9rem;
	}

	.dns-form .wbr-field {
		flex: 1;
		min-width: 12rem;
	}

	.summary {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.6rem 0.8rem;
		border-radius: var(--radius-sm);
		font-weight: 700;
		font-size: 0.88rem;
		margin-bottom: 0.75rem;
	}

	.summary.good {
		background: var(--ok-soft);
		color: var(--ok);
	}

	.summary.bad {
		background: var(--warn-soft);
		color: var(--warn);
	}

	.table-wrap {
		overflow-x: auto;
	}

	.host,
	.val {
		font-size: 0.84rem;
		overflow-wrap: anywhere;
	}

	.want {
		display: block;
		color: var(--subtle);
		font-size: 0.76rem;
	}

	.pad {
		padding: 1rem 1.25rem;
	}

	.subs {
		list-style: none;
		margin: 0;
		padding: 0;
	}

	.subs li {
		display: flex;
		gap: 0.6rem;
		align-items: center;
		padding: 0.6rem 1.25rem;
		border-top: 1px solid var(--border);
		color: var(--subtle);
	}

	.subs li:first-child {
		border-top: 0;
	}

	.subs a {
		flex: 1;
		min-width: 0;
		font-weight: 700;
		text-decoration: none;
		overflow-wrap: anywhere;
	}

	.managed-toolbar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.6rem;
		padding: 0.65rem 1.25rem 0.75rem;
		border-bottom: 1px solid var(--border);
	}

	.managed-search {
		flex: 1 1 12rem;
		display: flex;
		align-items: center;
		gap: 0.4rem;
		padding: 0.35rem 0.55rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface-2);
		color: var(--subtle);
	}

	.managed-search input {
		flex: 1;
		min-width: 0;
		border: 0;
		background: none;
		font: inherit;
		font-size: 0.85rem;
		color: var(--text);
		outline: none;
	}

	.managed-count {
		font-size: 0.8rem;
		color: var(--subtle);
		white-space: nowrap;
	}

	.managed-empty {
		margin: 0;
		padding: 0.85rem 1.25rem;
		font-size: 0.88rem;
	}

	.managed-table td:first-child {
		display: grid;
		gap: 0.25rem;
	}

	.managed-host {
		font-weight: 800;
		color: var(--text);
		text-decoration: none;
		overflow-wrap: anywhere;
	}

	.managed-host:hover {
		color: var(--accent);
	}

	.managed-actions {
		text-align: right;
		white-space: nowrap;
	}

	.site-manage-form {
		display: flex;
		flex-direction: column;
		gap: 0.75rem;
	}
	.site-manage-form .hint {
		display: block;
		margin-top: 0.25rem;
		font-size: 0.8rem;
		color: var(--wbr-muted, #6b7280);
	}

	.zone-row {
		margin-top: 0.75rem;
	}
	.zone-toggle {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		font-size: 0.9rem;
		cursor: pointer;
	}

	.add-sub {
		display: flex;
		gap: 0.5rem;
		align-items: flex-start;
		width: 100%;
	}

	.add-sub .wbr-field {
		flex: 1;
	}

	.panel-form {
		display: flex;
		gap: 0.5rem;
		align-items: flex-start;
		flex-wrap: wrap;
	}

	.panel-form .wbr-field {
		flex: 1;
		min-width: 10rem;
	}

	.hint {
		display: block;
		margin-top: 0.35rem;
		font-size: 0.8rem;
		color: var(--muted);
	}

	.panel-active {
		display: grid;
		gap: 0.65rem;
	}

	.panel-host {
		font-weight: 700;
		overflow-wrap: anywhere;
	}

	.panel-dns-note {
		display: grid;
		gap: 0.45rem;
		font-size: 0.85rem;
	}

	.panel-dns-note p {
		margin: 0;
	}

	.panel-dns-ips {
		margin-bottom: 0;
	}

	.panel-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.45rem;
		align-items: center;
	}

	.panel-locked {
		font-size: 0.8rem;
	}

	.panel-status {
		display: flex;
		align-items: center;
	}

	@media (max-width: 1000px) {
		.layout {
			grid-template-columns: 1fr;
		}
	}
</style>
