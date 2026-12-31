export const ENV_PASTE_MAX_BYTES = 64 * 1024;
export const ENV_KEY_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

const INJECTED = new Set(['HOST', 'PORT', 'WBR_PORT', 'WEBOR_MANAGE_SOCKET']);

export type EnvPasteEntry = { key: string; value: string };
export type EnvPasteResult =
	| { ok: true; entries: EnvPasteEntry[] }
	| { ok: false; error: string };

export function parseEnvPaste(content: string): EnvPasteResult {
	if (content.length > ENV_PASTE_MAX_BYTES) {
		return { ok: false, error: 'paste is larger than 64 KiB' };
	}
	const seen = new Map<string, number>();
	const entries: EnvPasteEntry[] = [];
	const lines = content.split('\n');
	for (let i = 0; i < lines.length; i++) {
		const lineNo = i + 1;
		const trim = lines[i].replace(/\r$/, '').trim();
		if (!trim || trim.startsWith('#')) continue;
		let line = trim;
		if (line.startsWith('export') && line.length > 6 && (line[6] === ' ' || line[6] === '\t')) {
			line = line.slice(6).trim();
			if (!line) return { ok: false, error: `line ${lineNo}: expected KEY=value` };
		}
		const eq = line.indexOf('=');
		if (eq < 0) return { ok: false, error: `line ${lineNo}: expected KEY=value` };
		const key = line.slice(0, eq).trim();
		if (!ENV_KEY_RE.test(key)) return { ok: false, error: `line ${lineNo}: invalid env key` };
		if (INJECTED.has(key)) return { ok: false, error: `line ${lineNo}: ${key} is injected by Webor` };
		const parsed = parseEnvPasteValue(line.slice(eq + 1));
		if (!parsed.ok) return { ok: false, error: `line ${lineNo}: ${parsed.error}` };
		const existing = seen.get(key);
		if (existing != null) {
			entries[existing].value = parsed.value;
			continue;
		}
		seen.set(key, entries.length);
		entries.push({ key, value: parsed.value });
	}
	if (entries.length === 0) return { ok: false, error: 'paste has no variables' };
	return { ok: true, entries };
}

function parseEnvPasteValue(rest: string): { ok: true; value: string } | { ok: false; error: string } {
	if (/[\r\n]/.test(rest)) return { ok: false, error: 'value must be one line' };
	const value = rest.trim();
	if (!value) return { ok: false, error: 'value is required' };
	const quote = value[0];
	if (quote === '"' || quote === "'") {
		if (value.length < 2 || value[value.length - 1] !== quote) {
			return { ok: false, error: 'unclosed quote' };
		}
		const inner = value.slice(1, -1);
		if (!inner) return { ok: false, error: 'value is required' };
		if (inner.includes(quote)) return { ok: false, error: 'unclosed quote' };
		return { ok: true, value: inner };
	}
	return { ok: true, value };
}
