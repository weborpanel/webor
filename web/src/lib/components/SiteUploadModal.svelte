<script lang="ts">
	import Modal from './Modal.svelte';
	import FileDrop from './FileDrop.svelte';
	import { request, errorMessage, sitePath } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';

	type Props = {
		open: boolean;
		siteName: string;
		tree: string;
		dest: string;
		ondone?: () => void;
	};

	let { open = $bindable(), siteName, tree, dest, ondone }: Props = $props();

	let uploadFile = $state<File | null>(null);
	let uploading = $state(false);
	/** When the chosen upload is an archive, extract instead of storing the archive. */
	let uploadExtract = $state(true);

	const uploadIsArchive = $derived(!!uploadFile && isArchive(uploadFile.name));
	const uploadWillExtract = $derived(uploadIsArchive && uploadExtract);
	const destLabel = $derived(`${tree}/${dest ? `${dest}/` : ''}`);

	function isArchive(name: string) {
		const n = name.toLowerCase();
		return n.endsWith('.zip') || n.endsWith('.tar') || n.endsWith('.tar.gz') || n.endsWith('.tgz');
	}

	function reset() {
		uploadFile = null;
		uploadExtract = true;
	}

	function close() {
		if (uploading) return;
		open = false;
		reset();
	}

	function onUploadFileSelect(f: File | null) {
		uploadFile = f;
		if (f && isArchive(f.name)) uploadExtract = true;
	}

	async function doUpload() {
		if (!uploadFile) {
			toasts.error('Choose a file');
			return;
		}
		uploading = true;
		try {
			const fd = new FormData();
			fd.set('tree', tree);
			if (uploadWillExtract) {
				fd.set('dest', dest);
				fd.set('file', uploadFile);
				const r = await request(sitePath(siteName, '/fs/extract'), {
					method: 'POST',
					body: fd
				});
				if (!r.ok) {
					toasts.error(r.data.error || 'Extract failed');
					return;
				}
				toasts.success(`Extracted into ${destLabel}`);
			} else {
				fd.set('path', dest);
				fd.set('file', uploadFile);
				const r = await request<{ path?: string }>(sitePath(siteName, '/fs/upload'), {
					method: 'POST',
					body: fd
				});
				if (!r.ok) {
					toasts.error(r.data.error || 'Upload failed');
					return;
				}
				toasts.success(`Uploaded ${r.data.path || uploadFile.name}`);
			}
			open = false;
			reset();
			ondone?.();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			uploading = false;
		}
	}
</script>

<Modal
	bind:open
	title="Upload"
	locked={uploading}
	onclose={() => {
		reset();
	}}
>
	<p class="wbr-muted dest">Destination: <code>{destLabel}</code></p>
	<FileDrop
		bind:file={uploadFile}
		label="Choose a file"
		disabled={uploading}
		onselect={onUploadFileSelect}
	/>
	{#if uploadIsArchive}
		<div class="extract-opt" role="group" aria-label="Archive handling">
			<label>
				<input type="radio" bind:group={uploadExtract} value={true} disabled={uploading} />
				Extract contents into this folder
			</label>
			<label>
				<input type="radio" bind:group={uploadExtract} value={false} disabled={uploading} />
				Upload archive as a file
			</label>
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" disabled={uploading} onclick={close}>
			Cancel
		</button>
		<button type="button" class="wbr-btn" disabled={uploading || !uploadFile} onclick={doUpload}>
			{#if uploading}
				{uploadWillExtract ? 'Extracting…' : 'Uploading…'}
			{:else}
				{uploadWillExtract ? 'Extract' : 'Upload'}
			{/if}
		</button>
	{/snippet}
</Modal>

<style>
	.dest {
		margin: 0 0 0.75rem;
		font-size: 0.88rem;
	}

	.extract-opt {
		display: grid;
		gap: 0.4rem;
		margin: 0.85rem 0 0;
		font-size: 0.88rem;
		color: var(--muted);
	}

	.extract-opt label {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		cursor: pointer;
		color: var(--text);
		font-weight: 500;
	}

	.extract-opt input {
		margin: 0;
		accent-color: var(--accent);
	}
</style>
