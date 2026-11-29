/** IANA zones for the Account panel-timezone picker. */

const EXTRA = [
	'UTC',
	'Asia/Kolkata',
	'Asia/Calcutta',
	'America/New_York',
	'America/Chicago',
	'America/Denver',
	'America/Los_Angeles',
	'America/Sao_Paulo',
	'Europe/London',
	'Europe/Berlin',
	'Europe/Paris',
	'Europe/Moscow',
	'Africa/Cairo',
	'Africa/Johannesburg',
	'Asia/Dubai',
	'Asia/Singapore',
	'Asia/Tokyo',
	'Asia/Shanghai',
	'Australia/Sydney',
	'Pacific/Auckland'
] as const;

let cached: string[] | null = null;
const offsetCache = new Map<string, string>();

/** Full IANA list from the runtime, plus a few common aliases browsers may omit. */
export function listTimeZones(): string[] {
	if (cached) return cached;
	const set = new Set<string>();
	try {
		if (typeof Intl !== 'undefined' && 'supportedValuesOf' in Intl) {
			for (const z of Intl.supportedValuesOf('timeZone')) set.add(z);
		}
	} catch {
		/* ignore */
	}
	for (const z of EXTRA) set.add(z);
	cached = [...set].sort((a, b) => a.localeCompare(b));
	return cached;
}

/**
 * Current UTC offset for an IANA zone, e.g. "+05:30" or "-08:00".
 * Reflects DST at "now" (or `at`).
 */
export function utcOffsetLabel(timeZone: string, at = new Date()): string {
	const key = `${timeZone}|${at.getUTCFullYear()}-${at.getUTCMonth()}-${at.getUTCDate()}`;
	const hit = offsetCache.get(key);
	if (hit !== undefined) return hit;

	let label = '';
	try {
		const parts = new Intl.DateTimeFormat('en-US', {
			timeZone,
			timeZoneName: 'longOffset'
		}).formatToParts(at);
		const raw = parts.find((p) => p.type === 'timeZoneName')?.value ?? '';
		if (raw === 'GMT' || raw === 'UTC') {
			label = '+00:00';
		} else {
			const m = raw.match(/GMT([+-])(\d{1,2})(?::?(\d{2}))?/i);
			if (m) {
				const sign = m[1];
				const hh = m[2].padStart(2, '0');
				const mm = (m[3] ?? '00').padStart(2, '0');
				label = `${sign}${hh}:${mm}`;
			}
		}
	} catch {
		label = '';
	}
	offsetCache.set(key, label);
	return label;
}

/** Empty query returns the full list; otherwise matches zone name or offset (e.g. +5:30). */
export function filterTimeZones(query: string): string[] {
	const all = listTimeZones();
	const raw = query.trim().toLowerCase();
	if (!raw) return all;
	const qName = raw.replace(/\s+/g, '_');
	const qOff = raw.replace(/\s+/g, '').replace(/^utc/, '').replace(/^gmt/, '');
	return all.filter((z) => {
		if (z.toLowerCase().includes(qName)) return true;
		if (!qOff) return false;
		const off = utcOffsetLabel(z).toLowerCase();
		if (!off) return false;
		if (off.includes(qOff)) return true;
		// "+5:30" vs "+05:30"
		const loose = off.replace(/^([+-])0(\d)/, '$1$2');
		return loose.includes(qOff) || off.replace(':', '').includes(qOff.replace(':', ''));
	});
}
