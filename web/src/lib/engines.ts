import type { StatusTone } from '#lib/siteStatus.ts';

export type EngineName = 'postgres' | 'mariadb' | 'valkey' | 'sqlite';

export type EngineSiteUse = { site: string; ids?: string[] };

export type Engine = {
	engine: EngineName;
	label: string;
	kind: 'database' | 'cache';
	builtin?: boolean;
	installed: boolean;
	active: boolean;
	version?: string;
	unit?: string;
	message?: string;
	installing?: boolean;
	install_error?: string;
	install_hint?: string;
	start_hint?: string;
	sites: EngineSiteUse[];
};

export type EnginesResponse = { os?: string; engines?: Engine[] };

/** Human status for an engine row. */
export function engineStatus(e: Engine): { tone: StatusTone; label: string; pulse?: boolean } {
	if (e.installing) return { tone: 'info', label: 'Installing', pulse: true };
	if (e.builtin) return { tone: 'ok', label: 'Built in' };
	if (e.installed && e.active) return { tone: 'ok', label: 'Running' };
	if (e.installed) return { tone: 'warn', label: 'Stopped' };
	return { tone: 'neutral', label: 'Not installed' };
}
