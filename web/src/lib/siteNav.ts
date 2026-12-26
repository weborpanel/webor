import type { TabItem } from '#lib/components/Tabs.svelte';

export type SiteSection = TabItem & { key: string };

/** Fields used to decide which site tabs apply. */
export type SiteNavHint = {
	type?: string;
	managed_by?: string;
	proxy_only?: boolean;
};

/** API/zone-managed hostname that only reverse-proxies to another site. */
export function isManagedProxy(hint?: SiteNavHint | null): boolean {
	return Boolean(hint?.managed_by?.trim()) && hint?.proxy_only === true;
}

/** Sites the panel treats as first-class apps and static hosts. */
export function isPrimarySite(hint?: SiteNavHint | null): boolean {
	return !isManagedProxy(hint);
}

export function managedProxyLabel(count: number): string {
	return count === 1 ? '1 managed host' : `${count} managed hosts`;
}

export function managedHostHref(): string {
	return '/sites?view=managed';
}

export function siteNavHint(site?: SiteNavHint | null): SiteNavHint {
	return {
		type: site?.type,
		managed_by: site?.managed_by,
		proxy_only: site?.proxy_only
	};
}

/** Per-site sub-navigation shared by the sidebar, site tabs and command palette. */
export function siteSections(name: string, hint?: string | SiteNavHint): SiteSection[] {
	const info: SiteNavHint = typeof hint === 'string' || hint == null ? { type: hint } : hint;
	const base = `/sites/${encodeURIComponent(name)}`;
	if (isManagedProxy(info)) {
		return [
			{ key: 'overview', href: base, label: 'Overview', icon: 'dashboard', exact: true },
			{ key: 'domains', href: `${base}/domains`, label: 'Domains & SSL', icon: 'globe' },
			{ key: 'logs', href: `${base}/logs`, label: 'Logs', icon: 'terminal' },
			{ key: 'settings', href: `${base}/settings`, label: 'Settings', icon: 'settings' }
		];
	}
	const isApp = info.type === 'app';
	const sections: SiteSection[] = [
		{ key: 'overview', href: base, label: 'Overview', icon: 'dashboard', exact: true },
		{ key: 'metrics', href: `${base}/metrics`, label: 'Metrics', icon: 'chart' },
		{ key: 'files', href: `${base}/files`, label: 'Files', icon: 'file' }
	];
	// Serving paths for static sites. Legacy type=app keeps /deploy as a deep link only (no tab).
	if (!isApp) {
		sections.push({
			key: 'api',
			href: `${base}/api`,
			label: 'Serving paths',
			icon: 'server'
		});
	}
	sections.push(
		{ key: 'cron', href: `${base}/cron`, label: 'Crons', icon: 'clock' },
		{ key: 'processes', href: `${base}/processes`, label: 'Processes', icon: 'activity' },
		{ key: 'databases', href: `${base}/databases`, label: 'Databases', icon: 'database' },
		{ key: 'cache', href: `${base}/cache`, label: 'Cache', icon: 'zap' },
		{ key: 'domains', href: `${base}/domains`, label: 'Domains & SSL', icon: 'globe' },
		{ key: 'logs', href: `${base}/logs`, label: 'Logs', icon: 'terminal' },
		{ key: 'ci', href: `${base}/ci`, label: 'Deploy', icon: 'rocket' },
		{ key: 'settings', href: `${base}/settings`, label: 'Settings', icon: 'settings' }
	);
	return sections;
}

/** First path segment under /sites/<name>, or "overview". */
export function siteSectionKey(pathname: string, name: string): string {
	const base = `/sites/${encodeURIComponent(name)}`;
	const p = pathname.replace(/\/+$/, '') || '/';
	if (p === base) return 'overview';
	if (!p.startsWith(`${base}/`)) return 'overview';
	return p.slice(base.length + 1).split('/').filter(Boolean)[0] || 'overview';
}

/** Decodes the site name from a /sites/<name>/… path, or '' when not on a site. */
export function siteFromPath(pathname: string): string {
	const m = /^\/sites\/([^/]+)/.exec(pathname);
	if (!m) return '';
	try {
		return decodeURIComponent(m[1]);
	} catch {
		return m[1];
	}
}

/** localStorage key for dismissing the post-create setup wizard. */
export function setupDoneKey(siteName: string): string {
	return `webor.setup.${siteName.toLowerCase()}`;
}
