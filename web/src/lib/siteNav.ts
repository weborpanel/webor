import type { TabItem } from '#lib/components/Tabs.svelte';

export type SiteSection = TabItem & { key: string };

/** Per-site sub-navigation shared by the sidebar, site tabs and command palette. */
export function siteSections(name: string, type?: string): SiteSection[] {
	const base = `/sites/${encodeURIComponent(name)}`;
	const isApp = type === 'app';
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
