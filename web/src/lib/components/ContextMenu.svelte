<script lang="ts">
	import type { Snippet } from 'svelte';
	import { onMount } from 'svelte';

	export type ContextMenuItem = {
		id: string;
		label: string;
		danger?: boolean;
		disabled?: boolean;
		separator?: boolean;
	};

	type Props = {
		open?: boolean;
		x?: number;
		y?: number;
		items?: ContextMenuItem[];
		onselect?: (id: string) => void;
		onclose?: () => void;
		children?: Snippet;
	};

	let {
		open = $bindable(false),
		x = 0,
		y = 0,
		items = [],
		onselect,
		onclose,
		children
	}: Props = $props();

	let menuEl: HTMLDivElement | undefined = $state();
	let left = $state(0);
	let top = $state(0);

	function close() {
		if (!open) return;
		open = false;
		onclose?.();
	}

	function place() {
		if (!menuEl || typeof window === 'undefined') {
			left = x;
			top = y;
			return;
		}
		const pad = 8;
		const rect = menuEl.getBoundingClientRect();
		left = Math.min(x, window.innerWidth - rect.width - pad);
		top = Math.min(y, window.innerHeight - rect.height - pad);
		left = Math.max(pad, left);
		top = Math.max(pad, top);
	}

	$effect(() => {
		if (!open) return;
		left = x;
		top = y;
		queueMicrotask(place);
	});

	onMount(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape') close();
		};
		const onScroll = () => close();
		window.addEventListener('keydown', onKey);
		window.addEventListener('scroll', onScroll, true);
		return () => {
			window.removeEventListener('keydown', onKey);
			window.removeEventListener('scroll', onScroll, true);
		};
	});
</script>

{#if open}
	<button
		type="button"
		class="backdrop"
		aria-label="Close menu"
		onclick={close}
		oncontextmenu={(e) => {
			e.preventDefault();
			close();
		}}
	></button>
	<div
		class="menu"
		bind:this={menuEl}
		style:left="{left}px"
		style:top="{top}px"
		role="menu"
		tabindex="-1"
	>
		{#if children}
			{@render children()}
		{:else}
			{#each items as item (item.id + (item.separator ? '-sep' : ''))}
				{#if item.separator}
					<hr class="sep" />
				{:else}
					<button
						type="button"
						class={['item', item.danger && 'danger']}
						role="menuitem"
						disabled={item.disabled}
						onclick={() => {
							if (item.disabled) return;
							onselect?.(item.id);
							close();
						}}
					>
						{item.label}
					</button>
				{/if}
			{/each}
		{/if}
	</div>
{/if}

<style>
	.backdrop {
		position: fixed;
		inset: 0;
		z-index: 80;
		border: 0;
		padding: 0;
		margin: 0;
		background: transparent;
		cursor: default;
	}

	.menu {
		position: fixed;
		z-index: 81;
		min-width: 11rem;
		padding: 0.3rem;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		box-shadow: 0 10px 28px rgb(0 0 0 / 0.18);
		display: grid;
		gap: 0.1rem;
	}

	.item {
		display: block;
		width: 100%;
		text-align: left;
		border: 0;
		background: none;
		padding: 0.4rem 0.65rem;
		border-radius: var(--radius-sm);
		font: inherit;
		font-size: 0.88rem;
		color: var(--text);
		cursor: pointer;
	}

	.item:hover:not(:disabled) {
		background: var(--accent-soft);
	}

	.item:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}

	.item.danger {
		color: var(--danger);
	}

	.item.danger:hover:not(:disabled) {
		background: var(--danger-soft);
	}

	.sep {
		border: 0;
		border-top: 1px solid var(--border);
		margin: 0.25rem 0.2rem;
	}
</style>
