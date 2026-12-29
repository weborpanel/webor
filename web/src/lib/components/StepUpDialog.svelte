<script lang="ts" module>
	export type StepUpMethod = 'password' | 'totp';
</script>

<script lang="ts">
	import Modal from './Modal.svelte';
	import { request, errorMessage } from '#lib/api.ts';

	type Props = {
		open: boolean;
		method: StepUpMethod;
		onconfirmed: () => void;
	};

	let { open = $bindable(), method, onconfirmed }: Props = $props();

	let secret = $state('');
	let busy = $state(false);
	let error = $state('');

	let isTotp = $derived(method === 'totp');

	function reset() {
		secret = '';
		error = '';
		busy = false;
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!secret) return;
		busy = true;
		error = '';
		try {
			const r = await request('/api/auth/step-up', { json: { secret } });
			if (!r.ok) {
				error = r.data.error || 'Could not confirm';
				return;
			}
			open = false;
			reset();
			onconfirmed();
		} catch (err) {
			error = errorMessage(err);
		} finally {
			busy = false;
		}
	}
</script>

<Modal
	bind:open
	title="Confirm it's you"
	description={isTotp
		? 'Enter the code from your authenticator app to reveal secret values for the next 5 minutes.'
		: 'Enter your panel password to reveal secret values for the next 5 minutes.'}
	locked={busy}
	onclose={reset}
>
	<form class="step-up" onsubmit={submit}>
		<label class="wbr-field">
			<span>{isTotp ? 'Authenticator code' : 'Password'}</span>
			{#if isTotp}
				<input
					bind:value={secret}
					inputmode="numeric"
					autocomplete="one-time-code"
					maxlength="6"
					pattern="[0-9]*"
					disabled={busy}
					spellcheck="false"
				/>
			{:else}
				<input
					type="password"
					bind:value={secret}
					autocomplete="current-password"
					disabled={busy}
				/>
			{/if}
		</label>
		{#if error}<p class="wbr-error" role="alert">{error}</p>{/if}
		<div class="acts">
			<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => (open = false)}>
				Cancel
			</button>
			<button type="submit" class="wbr-btn sm" disabled={busy || !secret}>
				{busy ? 'Checking…' : 'Confirm'}
			</button>
		</div>
	</form>
</Modal>

<style>
	.step-up {
		display: grid;
		gap: 0.85rem;
	}

	.acts {
		display: flex;
		justify-content: flex-end;
		gap: 0.5rem;
	}
</style>
