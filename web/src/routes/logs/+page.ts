import { redirect } from '@sveltejs/kit';

/** Old host-log page; backup runs now live on Backups. */
export function load() {
	redirect(307, '/backups');
}
