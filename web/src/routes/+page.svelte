<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { fetchAuthStatus, HOME_PATH } from '#lib/auth.ts';

	onMount(async () => {
		let target = '/login';
		try {
			const status = await fetchAuthStatus();
			if (status.needs_setup) target = '/setup';
			else if (status.authenticated) target = HOME_PATH;
		} catch {
			// fall through to log in
		}
		await goto(target, { replaceState: true });
	});
</script>

<svelte:head>
	<title>Webor</title>
</svelte:head>

<p class="wbr-muted opening">Opening panel…</p>

<style>
	.opening {
		margin: auto;
	}
</style>
