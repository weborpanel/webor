<script lang="ts">
	import { goto } from '$app/navigation';
	import Modal from './Modal.svelte';
	import { api, errorMessage } from '#lib/api.ts';
	import { overview } from '#lib/stores/overview.svelte.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';

	type Props = { open: boolean };

	let { open = $bindable() }: Props = $props();

	let name = $state('');
	let submitting = $state(false);
	let error = $state('');

	const HOST_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$/;

	let domain = $derived(name.trim().toLowerCase());
	let invalid = $derived(domain.length > 0 && !HOST_RE.test(domain));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		if (!HOST_RE.test(domain)) {
			error = 'Enter a valid hostname, e.g. example.com';
			return;
		}
		submitting = true;
		try {
			await api('/api/sites', { method: 'POST', json: { name: domain } });
			toasts.success(`Created ${domain}`);
			open = false;
			name = '';
			void overview.refresh();
			await goto(`/sites/${encodeURIComponent(domain)}?setup=1`);
		} catch (err) {
			error = errorMessage(err, 'Could not add site');
		} finally {
			submitting = false;
		}
	}
</script>

<Modal
	bind:open
	title="Add site"
	description="Creates the site user, public/ directory and Caddy route. Choose how it serves traffic on the next screen."
	locked={submitting}
	onclose={() => (error = '')}
>
	<form id="add-site-form" class="form" onsubmit={submit}>
		<label class="wbr-field">
			<span>Domain</span>
			<!-- svelte-ignore a11y_autofocus -->
			<input
				bind:value={name}
				placeholder="example.com"
				autocomplete="off"
				spellcheck="false"
				required
				autofocus
				aria-invalid={invalid}
			/>
			{#if invalid}
				<span class="hint bad">Lowercase letters, digits and hyphens, with at least one dot.</span>
			{:else}
				<span class="hint">Point its DNS A record at this server, then enable HTTPS from Domains &amp; SSL.</span>
			{/if}
		</label>

		{#if error}<p class="wbr-error" role="alert">{error}</p>{/if}
	</form>

	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" disabled={submitting} onclick={() => (open = false)}>
			Cancel
		</button>
		<button type="submit" form="add-site-form" class="wbr-btn" disabled={submitting || invalid}>
			{submitting ? 'Creating…' : 'Create site'}
		</button>
	{/snippet}
</Modal>

<style>
	.form {
		display: grid;
		gap: 1rem;
	}

	.hint.bad {
		color: var(--danger);
	}
</style>
