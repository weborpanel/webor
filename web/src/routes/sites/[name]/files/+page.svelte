<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import Card from '#lib/components/Card.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import EmptyState from '#lib/components/EmptyState.svelte';
	import Modal from '#lib/components/Modal.svelte';
	import CodeEditor from '#lib/components/CodeEditor.svelte';
	import ContextMenu, { type ContextMenuItem } from '#lib/components/ContextMenu.svelte';
	import SiteUploadModal from '#lib/components/SiteUploadModal.svelte';
	import TrashPanel from '#lib/components/TrashPanel.svelte';
	import { getSite } from '#lib/site/context.svelte.ts';
	import { request, errorMessage, sitePath } from '#lib/api.ts';
	import { toasts } from '#lib/stores/toasts.svelte.ts';
	import { confirmDialog } from '#lib/stores/confirm.svelte.ts';
	import { formatBytes } from '#lib/format.ts';

	const site = getSite();

	type FsTree = 'public' | 'crons' | 'processes' | 'logs' | 'errors';
	type Entry = { name: string; type: 'file' | 'dir'; size: number; mtime: number; mode?: string };
	type Clip = { mode: 'copy' | 'cut'; paths: string[] };

	const TREES: FsTree[] = ['public', 'crons', 'processes', 'logs', 'errors'];

	function parseTree(raw: string | null): FsTree {
		if (raw && (TREES as string[]).includes(raw)) return raw as FsTree;
		return 'public';
	}

	const APP_NOTE_KEY = 'webor.files.appNote.dismissed';

	let tree = $state<FsTree>(parseTree(page.url.searchParams.get('tree')));
	let cwd = $state(page.url.searchParams.get('path') || '');
	let entries = $state.raw<Entry[]>([]);
	let loading = $state(true);
	let loadError = $state('');
	let selected = $state.raw<string[]>([]);
	let lastClicked = $state<string | null>(null);
	let clipboard = $state.raw<Clip | null>(null);
	let busy = $state(false);
	let zipBusy = $state(false);
	let view = $state<'files' | 'trash'>('files');
	let trashCount = $state<number | null>(null);
	let appNoteDismissed = $state(
		typeof localStorage !== 'undefined' && localStorage.getItem(APP_NOTE_KEY) === '1'
	);

	function dismissAppNote() {
		appNoteDismissed = true;
		try {
			localStorage.setItem(APP_NOTE_KEY, '1');
		} catch {
			/* ignore quota / private mode */
		}
	}

	let uploadOpen = $state(false);

	let mkdirOpen = $state(false);
	let mkdirName = $state('');
	let mkdirBusy = $state(false);

	let renameOpen = $state(false);
	let renameFrom = $state('');
	let renameTo = $state('');
	let renameBusy = $state(false);

	let editorOpen = $state(false);
	let editorPath = $state('');
	let editorName = $state('');
	let editorContent = $state('');
	let editorOriginal = $state('');
	let editorLoading = $state(false);
	let editorSaving = $state(false);
	let editorIsNew = $state(false);
	let newFileOpen = $state(false);
	let newFileName = $state('');

	let previewOpen = $state(false);
	let previewPath = $state('');
	let previewName = $state('');

	let menuOpen = $state(false);
	let menuX = $state(0);
	let menuY = $state(0);
	let menuKind = $state<'row' | 'blank'>('blank');

	const canWrite = $derived(tree !== 'logs');
	/** Deletes in every tree except logs go to the trash (restorable for 30 days). */
	const canTrash = $derived(tree !== 'logs');
	const editorDirty = $derived(editorContent !== editorOriginal);
	const editorBytes = $derived(new TextEncoder().encode(editorContent).length);
	const maxEditBytes = 1024 * 1024;
	const selectedSet = $derived(new Set(selected));
	const selectedEntries = $derived(entries.filter((e) => selectedSet.has(e.name)));
	const allSelected = $derived(entries.length > 0 && selected.length === entries.length);
	const canExtractSelected = $derived(
		canWrite &&
			selectedEntries.length === 1 &&
			selectedEntries[0].type === 'file' &&
			isArchive(selectedEntries[0].name)
	);
	const browseLabel = $derived(`${tree}/${cwd}`);
	const browseDescription = $derived(
		tree === 'errors'
			? 'Optional HTML error pages. Create 404.html for missing files, or 50x.html when the app is down. Inline the CSS in the file.'
			: tree === 'public'
				? `Browsing ${browseLabel}. Node and binary deploys are under Serving paths → Files.`
				: `Browsing ${browseLabel}`
	);
	const emptyDescription = $derived(
		tree === 'errors'
			? 'Create 404.html for missing files, or 50x.html when the app is down. Inline the CSS in the file.'
			: canWrite
				? 'Upload files (archives can extract into this folder). Trees: public, crons, processes, logs, errors. Right-click for more actions.'
				: 'This logs tree is read-only for writes (delete still available). Trees: public, crons, processes, logs, errors.'
	);

	let crumbs = $derived.by(() => {
		const parts = cwd.split('/').filter(Boolean);
		const out: { label: string; path: string }[] = [{ label: tree, path: '' }];
		let acc = '';
		for (const p of parts) {
			acc = acc ? `${acc}/${p}` : p;
			out.push({ label: p, path: acc });
		}
		return out;
	});

	let menuItems = $derived.by((): ContextMenuItem[] => {
		if (menuKind === 'blank') {
			if (!canWrite) return [];
			const items: ContextMenuItem[] = [];
			if (clipboard) items.push({ id: 'paste', label: 'Paste' });
			items.push(
				{ id: 'new-file', label: 'New file' },
				{ id: 'new-folder', label: 'New folder' },
				{ id: 'upload', label: 'Upload' }
			);
			return items;
		}
		const n = selectedEntries.length;
		const items: ContextMenuItem[] = [];
		if (n === 1) {
			const e = selectedEntries[0];
			if (e.type === 'dir') {
				items.push({ id: 'open', label: 'Open' }, { id: 'download-zip', label: 'Download as zip' });
			} else {
				if (isImage(e.name)) items.push({ id: 'preview', label: 'Preview' });
				else if (isProbablyText(e.name)) items.push({ id: 'edit', label: 'Edit' });
				items.push({ id: 'download', label: 'Download' });
				if (canWrite && isArchive(e.name)) items.push({ id: 'extract', label: 'Extract here' });
			}
			if (canWrite) items.push({ id: 'rename', label: 'Rename' });
			if (canWrite) items.push({ id: 'sep1', label: '', separator: true });
		} else if (n > 1) {
			items.push({ id: 'download-zip', label: `Download ${n} items as zip` });
			items.push({ id: 'sep0', label: '', separator: true });
		}
		if (canWrite) {
			items.push({ id: 'copy', label: 'Copy' }, { id: 'cut', label: 'Cut' });
			if (clipboard) items.push({ id: 'paste', label: 'Paste' });
			items.push({ id: 'sep2', label: '', separator: true });
		}
		items.push({ id: 'delete', label: canTrash ? 'Move to trash' : 'Delete', danger: true });
		if (canTrash) items.push({ id: 'delete-permanent', label: 'Delete permanently', danger: true });
		return items;
	});

	function joinPath(dir: string, name: string) {
		return dir ? `${dir}/${name}` : name;
	}

	function isArchive(name: string) {
		const n = name.toLowerCase();
		return n.endsWith('.zip') || n.endsWith('.tar') || n.endsWith('.tar.gz') || n.endsWith('.tgz');
	}

	function isImage(name: string) {
		return /\.(png|jpe?g|gif|webp|svg|ico|avif)$/i.test(name);
	}

	function isProbablyText(name: string) {
		const n = name.toLowerCase();
		if (n.endsWith('.min.js') || n.endsWith('.min.css') || n.endsWith('.map')) return false;
		return /\.(html?|css|js|mjs|cjs|json|md|txt|svg|xml|ya?ml|toml|env|conf|cfg|ini|sh|bash|py|go|rs|ts|tsx|jsx|svelte|vue|php|rb|sql|log|csv|tsv|htaccess|gitignore|dockerignore|editorconfig|nvmrc|npmrc)$/i.test(
			n
		);
	}

	function syncUrl(nextTree: FsTree, nextPath: string, replace = false) {
		const q = new URLSearchParams();
		if (nextTree !== 'public') q.set('tree', nextTree);
		if (nextPath) q.set('path', nextPath);
		const qs = q.toString();
		const href = `${page.url.pathname}${qs ? `?${qs}` : ''}`;
		void goto(href, { replace, reset: false });
	}

	function rawUrl(path: string, inline = false) {
		const q = new URLSearchParams({ path, tree });
		if (inline) q.set('inline', '1');
		return `${sitePath(site.name, '/fs/raw')}?${q}`;
	}

	async function load(path = cwd, opts?: { tree?: FsTree; replaceUrl?: boolean; pushUrl?: boolean }) {
		const nextTree = opts?.tree ?? tree;
		loading = true;
		loadError = '';
		selected = [];
		lastClicked = null;
		try {
			const q = new URLSearchParams({ tree: nextTree });
			if (path) q.set('path', path);
			const r = await request<{ entries?: Entry[]; path?: string }>(
				`${sitePath(site.name, '/fs')}?${q}`
			);
			if (!r.ok) {
				loadError = r.data.error || 'Could not list files';
				entries = [];
				return;
			}
			tree = nextTree;
			cwd = path;
			entries = [...(r.data.entries || [])].sort((a, b) => {
				if (a.type !== b.type) return a.type === 'dir' ? -1 : 1;
				return a.name.localeCompare(b.name);
			});
			if (opts?.replaceUrl) syncUrl(nextTree, path, true);
			else if (opts?.pushUrl) syncUrl(nextTree, path, false);
		} catch (e) {
			loadError = errorMessage(e);
			entries = [];
		} finally {
			loading = false;
		}
	}

	function switchTree(next: FsTree) {
		if (view === 'trash') view = 'files';
		else if (next === tree) return;
		selected = [];
		clipboard = null;
		lastClicked = null;
		void load('', { tree: next, replaceUrl: true });
	}

	function openDir(name: string) {
		void load(joinPath(cwd, name), { pushUrl: true });
	}

	function goCrumb(path: string) {
		void load(path, { pushUrl: true });
	}

	function toggleSelect(name: string, e: MouseEvent) {
		if (e.shiftKey && lastClicked) {
			const names = entries.map((x) => x.name);
			const a = names.indexOf(lastClicked);
			const b = names.indexOf(name);
			if (a >= 0 && b >= 0) {
				const [lo, hi] = a < b ? [a, b] : [b, a];
				selected = names.slice(lo, hi + 1);
				return;
			}
		}
		if (e.metaKey || e.ctrlKey) {
			if (selectedSet.has(name)) selected = selected.filter((n) => n !== name);
			else selected = [...selected, name];
		} else {
			selected = selectedSet.has(name) && selected.length === 1 ? [] : [name];
		}
		lastClicked = name;
	}

	function toggleAll() {
		selected = allSelected ? [] : entries.map((e) => e.name);
	}

	function setClipboard(mode: 'copy' | 'cut') {
		if (!canWrite) return;
		if (!selected.length) {
			toasts.error('Select files first');
			return;
		}
		clipboard = { mode, paths: selected.map((n) => joinPath(cwd, n)) };
		toasts.success(mode === 'copy' ? `Copied ${selected.length}` : `Cut ${selected.length}`);
	}

	async function doPaste() {
		if (!canWrite || !clipboard?.paths.length) return;
		busy = true;
		try {
			const endpoint = clipboard.mode === 'cut' ? '/fs/move' : '/fs/copy';
			const r = await request(sitePath(site.name, endpoint), {
				method: 'POST',
				json: { paths: clipboard.paths, dest: cwd, tree }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Paste failed');
				return;
			}
			toasts.success(clipboard.mode === 'cut' ? 'Moved' : 'Copied');
			if (clipboard.mode === 'cut') clipboard = null;
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	function openUpload() {
		if (!canWrite) return;
		uploadOpen = true;
	}

	async function doMkdir() {
		if (!canWrite) return;
		const name = mkdirName.trim().replace(/^\/+|\/+$/g, '');
		if (!name || name.includes('..') || name.includes('/')) {
			toasts.error('Enter a single folder name');
			return;
		}
		mkdirBusy = true;
		try {
			const path = joinPath(cwd, name);
			const r = await request(sitePath(site.name, '/fs/mkdir'), {
				method: 'POST',
				json: { path, tree }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not create folder');
				return;
			}
			toasts.success(`Created ${path}`);
			mkdirOpen = false;
			mkdirName = '';
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			mkdirBusy = false;
		}
	}

	async function doRename() {
		if (!canWrite) return;
		const toName = renameTo.trim();
		if (!toName || toName.includes('..')) {
			toasts.error('Enter a valid name');
			return;
		}
		renameBusy = true;
		try {
			const from = joinPath(cwd, renameFrom);
			const to = joinPath(cwd, toName);
			const r = await request(sitePath(site.name, '/fs/rename'), {
				method: 'POST',
				json: { from, to, tree }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Rename failed');
				return;
			}
			toasts.success('Renamed');
			renameOpen = false;
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			renameBusy = false;
		}
	}

	type BatchResult = { path?: string; id?: string; ok: boolean; error?: string };
	type BatchResponse = {
		results?: BatchResult[];
		trashed?: boolean;
		succeeded?: number;
		failed?: number;
	};

	async function undoTrash(ids: string[]) {
		try {
			const r = await request(sitePath(site.name, '/fs/trash/restore'), {
				method: 'POST',
				json: { ids }
			});
			if (!r.ok) toasts.error(r.data.error || 'Could not restore');
			else toasts.success('Restored');
		} catch (e) {
			toasts.error(errorMessage(e));
		}
		if (view === 'files') await load();
	}

	async function doDeleteSelected(list = selectedEntries, permanent = false) {
		if (!list.length) return;
		const multi = list.length > 1;
		const hasDir = list.some((e) => e.type === 'dir');
		const toTrash = canTrash && !permanent;
		const what = multi ? `${list.length} items` : list[0].name;
		const ok = await confirmDialog(
			toTrash
				? {
						title: multi ? `Move ${list.length} items to trash?` : `Move ${what} to trash?`,
						message: hasDir
							? 'Folders and their contents move to the trash. You can restore them for 30 days.'
							: 'You can restore these from the trash for 30 days.',
						confirmLabel: 'Move to trash'
					}
				: {
						title: multi
							? `Delete ${list.length} items permanently?`
							: list[0].type === 'dir'
								? `Delete folder ${list[0].name} permanently?`
								: `Delete ${list[0].name} permanently?`,
						message: hasDir
							? 'Folders and their contents will be removed permanently. This cannot be undone.'
							: 'Selected files will be removed permanently. This cannot be undone.',
						confirmLabel: 'Delete permanently',
						danger: true,
						typeToConfirm: !multi && list[0].type === 'dir' ? list[0].name : undefined
					}
		);
		if (!ok) return;
		busy = true;
		try {
			const r = await request<BatchResponse>(sitePath(site.name, '/fs/delete-batch'), {
				method: 'POST',
				json: {
					tree,
					paths: list.map((e) => joinPath(cwd, e.name)),
					recursive: hasDir,
					permanent: !toTrash
				}
			});
			const results = r.data.results ?? [];
			const done = results.filter((x) => x.ok);
			const failed = results.filter((x) => !x.ok);
			if (!results.length) {
				toasts.error(r.data.error || 'Delete failed');
			} else if (failed.length) {
				const first = failed[0];
				toasts.error(
					`${done.length ? `${done.length} deleted, ` : ''}${failed.length} failed: ${first.path ?? ''} ${first.error ?? ''}`.trim()
				);
			} else if (toTrash) {
				const ids = done.map((x) => x.id).filter((id): id is string => !!id);
				const msg = done.length === 1 ? `Moved ${what} to trash` : `Moved ${done.length} items to trash`;
				if (ids.length) toasts.successWithAction(msg, { label: 'Undo', onclick: () => undoTrash(ids) });
				else toasts.success(msg);
				if (trashCount !== null) trashCount += done.length;
			} else {
				toasts.success('Deleted');
			}
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	function triggerDownload(href: string) {
		const a = document.createElement('a');
		a.href = href;
		a.rel = 'noopener';
		document.body.appendChild(a);
		a.click();
		a.remove();
	}

	/** Single file downloads directly; anything else is zipped server-side. */
	async function downloadSelected(list = selectedEntries) {
		if (!list.length || zipBusy) return;
		if (list.length === 1 && list[0].type === 'file') {
			download(list[0]);
			return;
		}
		zipBusy = true;
		try {
			const r = await request<{ token?: string; filename?: string }>(
				sitePath(site.name, '/fs/archive'),
				{ method: 'POST', json: { tree, dir: cwd, names: list.map((e) => e.name) } }
			);
			if (!r.ok || !r.data.token) {
				toasts.error(r.data.error || 'Could not create zip');
				return;
			}
			const q = new URLSearchParams({ filename: r.data.filename || 'download.zip' });
			triggerDownload(`${sitePath(site.name, `/fs/archive/${r.data.token}`)}?${q}`);
			toasts.success(`Downloading ${r.data.filename ?? 'zip'}`);
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			zipBusy = false;
		}
	}

	function openTrash() {
		selected = [];
		view = 'trash';
	}

	function closeTrash() {
		view = 'files';
		void load();
	}

	async function doExtractSelected() {
		if (!canExtractSelected) return;
		const entry = selectedEntries[0];
		const path = joinPath(cwd, entry.name);
		busy = true;
		try {
			const r = await request(sitePath(site.name, '/fs/extract'), {
				method: 'POST',
				json: { path, dest: cwd, tree }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Extract failed');
				return;
			}
			toasts.success(`Extracted ${entry.name}`);
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			busy = false;
		}
	}

	function download(entry: Entry) {
		window.open(rawUrl(joinPath(cwd, entry.name)), '_blank');
	}

	function startRename(entry: Entry) {
		if (!canWrite) return;
		renameFrom = entry.name;
		renameTo = entry.name;
		renameOpen = true;
	}

	function openPreview(entry: Entry) {
		previewPath = joinPath(cwd, entry.name);
		previewName = entry.name;
		previewOpen = true;
	}

	async function openEditor(entry: Entry) {
		if (entry.type !== 'file') return;
		if (entry.size > maxEditBytes) {
			toasts.error('File is too large to edit in the panel — download it instead');
			return;
		}
		const path = joinPath(cwd, entry.name);
		editorOpen = true;
		editorIsNew = false;
		editorPath = path;
		editorName = entry.name;
		editorContent = '';
		editorOriginal = '';
		editorLoading = true;
		try {
			const q = new URLSearchParams({ path, tree });
			const r = await request<{ content?: string; name?: string }>(
				`${sitePath(site.name, '/fs/content')}?${q}`
			);
			if (!r.ok) {
				toasts.error(r.data.error || 'Could not open file');
				editorOpen = false;
				return;
			}
			editorContent = r.data.content ?? '';
			editorOriginal = editorContent;
			if (r.data.name) editorName = r.data.name;
		} catch (e) {
			toasts.error(errorMessage(e));
			editorOpen = false;
		} finally {
			editorLoading = false;
		}
	}

	function startNewFile() {
		if (!canWrite) return;
		newFileName = '';
		newFileOpen = true;
	}

	function createNewFile() {
		if (!canWrite) return;
		const name = newFileName.trim().replace(/^\/+|\/+$/g, '');
		if (!name || name.includes('..') || name.includes('/')) {
			toasts.error('Enter a single file name');
			return;
		}
		newFileOpen = false;
		editorIsNew = true;
		editorPath = joinPath(cwd, name);
		editorName = name;
		editorContent = '';
		editorOriginal = '';
		editorLoading = false;
		editorOpen = true;
	}

	async function saveEditor() {
		if (!canWrite || !editorPath) return;
		if (editorBytes > maxEditBytes) {
			toasts.error(`Content exceeds ${formatBytes(maxEditBytes)} editor limit`);
			return;
		}
		editorSaving = true;
		try {
			const r = await request(sitePath(site.name, '/fs/content'), {
				method: 'PUT',
				json: { path: editorPath, content: editorContent, tree }
			});
			if (!r.ok) {
				toasts.error(r.data.error || 'Save failed');
				return;
			}
			editorOriginal = editorContent;
			editorIsNew = false;
			toasts.success(`Saved ${editorName}`);
			await load();
		} catch (e) {
			toasts.error(errorMessage(e));
		} finally {
			editorSaving = false;
		}
	}

	function requestCloseEditor() {
		if (editorSaving) return;
		editorOpen = false;
	}

	async function onEditorModalClose() {
		if (editorSaving) {
			editorOpen = true;
			return;
		}
		if (!editorDirty) return;
		const ok = await confirmDialog({
			title: 'Discard changes?',
			message: `${editorName} has unsaved changes.`,
			confirmLabel: 'Discard',
			danger: true
		});
		if (!ok) {
			editorOpen = true;
			return;
		}
		editorContent = editorOriginal;
	}

	function activateEntry(entry: Entry) {
		if (entry.type === 'dir') {
			openDir(entry.name);
			return;
		}
		if (isImage(entry.name)) {
			openPreview(entry);
			return;
		}
		if (isProbablyText(entry.name)) {
			void openEditor(entry);
			return;
		}
		download(entry);
	}

	function onRowContextMenu(e: MouseEvent, entry: Entry) {
		e.preventDefault();
		e.stopPropagation();
		if (!selectedSet.has(entry.name)) selected = [entry.name];
		lastClicked = entry.name;
		menuKind = 'row';
		menuX = e.clientX;
		menuY = e.clientY;
		menuOpen = true;
	}

	function onBlankContextMenu(e: MouseEvent) {
		e.preventDefault();
		if (!canWrite) return;
		menuKind = 'blank';
		menuX = e.clientX;
		menuY = e.clientY;
		menuOpen = true;
	}

	function onMenuSelect(id: string) {
		switch (id) {
			case 'open':
				if (selectedEntries[0]?.type === 'dir') openDir(selectedEntries[0].name);
				break;
			case 'edit':
				if (selectedEntries[0]) void openEditor(selectedEntries[0]);
				break;
			case 'preview':
				if (selectedEntries[0]) openPreview(selectedEntries[0]);
				break;
			case 'download':
				if (selectedEntries[0]?.type === 'file') download(selectedEntries[0]);
				break;
			case 'extract':
				void doExtractSelected();
				break;
			case 'rename':
				if (selectedEntries[0]) startRename(selectedEntries[0]);
				break;
			case 'copy':
				setClipboard('copy');
				break;
			case 'cut':
				setClipboard('cut');
				break;
			case 'paste':
				void doPaste();
				break;
			case 'download-zip':
				void downloadSelected();
				break;
			case 'delete':
				void doDeleteSelected();
				break;
			case 'delete-permanent':
				void doDeleteSelected(selectedEntries, true);
				break;
			case 'new-file':
				startNewFile();
				break;
			case 'new-folder':
				mkdirOpen = true;
				break;
			case 'upload':
				openUpload();
				break;
		}
	}

	async function refreshTrashCount() {
		if (!canTrash) return;
		try {
			const r = await request<{ items?: unknown[] }>(sitePath(site.name, '/fs/trash'));
			if (r.ok) trashCount = r.data.items?.length ?? 0;
		} catch {
			/* badge is best effort */
		}
	}

	onMount(() => {
		void load(cwd, { replaceUrl: true });
		void refreshTrashCount();
	});
</script>

{#if site.isApp && !appNoteDismissed}
	<div class="note" role="note">
		<Icon name="rocket" size={16} />
		<p>
			App releases go through
			<a href={site.href('/deploy')}>Deploy</a>. This browser manages site trees
			(<code>public/</code>, <code>crons/</code>, <code>processes/</code>, <code>logs/</code>,
			<code>errors/</code>) —
			not <code>data/</code> or binaries outside those trees.
		</p>
		<button type="button" class="note-dismiss" aria-label="Dismiss" onclick={dismissAppNote}>
			<Icon name="x" size={14} />
		</button>
	</div>
{/if}

<Card title="Files" description={browseDescription}>
	{#snippet actions()}
		<div class="toolbar">
			<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={loading || busy} onclick={() => load()} aria-label="Refresh">
				<Icon name="refresh" size={14} />
			</button>
			{#if view === 'trash'}
				<button type="button" class="wbr-btn wbr-btn-ghost sm" onclick={closeTrash}>
					Back to files
				</button>
			{:else}
			{#if canWrite}
				<button type="button" class="wbr-btn wbr-btn-ghost sm" onclick={startNewFile}>
					<Icon name="file" size={14} /> New file
				</button>
				<button type="button" class="wbr-btn wbr-btn-ghost sm" onclick={() => (mkdirOpen = true)}>
					<Icon name="plus" size={14} /> Folder
				</button>
				<button type="button" class="wbr-btn wbr-btn-ghost sm" onclick={openUpload}>
					<Icon name="upload" size={14} /> Upload
				</button>
			{/if}
			{#if selected.length}
				<span class="sep-bar" aria-hidden="true"></span>
				{#if canWrite}
					<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => setClipboard('copy')}>
						<Icon name="copy" size={14} /> Copy
					</button>
					<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => setClipboard('cut')}>
						<Icon name="cut" size={14} /> Cut
					</button>
					{#if canExtractSelected}
						<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => doExtractSelected()}>
							<Icon name="box" size={14} /> Extract
						</button>
					{/if}
				{/if}
				<button
					type="button"
					class="wbr-btn wbr-btn-ghost sm"
					disabled={busy || zipBusy}
					onclick={() => downloadSelected()}
				>
					<Icon name="download" size={14} />
					{zipBusy ? 'Zipping…' : selected.length === 1 && selectedEntries[0]?.type === 'file' ? 'Download' : 'Download zip'}
				</button>
				<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => doDeleteSelected()}>
					<Icon name="trash" size={14} /> {canTrash ? 'Trash' : 'Delete'}
				</button>
			{/if}
			{#if canWrite && clipboard}
				<button type="button" class="wbr-btn wbr-btn-ghost sm" disabled={busy} onclick={() => doPaste()}>
					<Icon name="clipboard" size={14} /> Paste ({clipboard.paths.length})
				</button>
			{/if}
			{/if}
		</div>
	{/snippet}

	<div class="tree-switch" role="tablist" aria-label="Filesystem tree">
		{#each TREES as t (t)}
			<button
				type="button"
				role="tab"
				class={['tree-btn', view === 'files' && tree === t && 'on']}
				aria-selected={view === 'files' && tree === t}
				disabled={loading || busy}
				onclick={() => switchTree(t)}
			>
				{t}
			</button>
		{/each}
		<button
			type="button"
			role="tab"
			class={['tree-btn', 'trash-btn', view === 'trash' && 'on']}
			aria-selected={view === 'trash'}
			disabled={busy}
			onclick={openTrash}
		>
			<Icon name="trash" size={13} /> trash{#if trashCount}<span class="badge">{trashCount}</span>{/if}
		</button>
	</div>

	{#if view === 'trash'}
		<TrashPanel
			siteName={site.name}
			oncount={(n) => (trashCount = n)}
			onrestored={() => void load()}
		/>
	{:else}
	<nav class="crumbs" aria-label="Path">
		{#each crumbs as c, i (c.path)}
			{#if i > 0}<span class="sep">/</span>{/if}
			<button type="button" class={['crumb', c.path === cwd && 'current']} onclick={() => goCrumb(c.path)}>
				{c.label}
			</button>
		{/each}
	</nav>

	{#if loadError}
		<p class="wbr-error" role="alert">{loadError}</p>
	{/if}

	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="listing-wrap" oncontextmenu={onBlankContextMenu}>
		{#if loading && entries.length === 0}
			<Skeleton lines={5} />
		{:else if entries.length === 0}
			<EmptyState
				icon="file"
				title="Empty folder"
				description={emptyDescription}
			>
				{#if canWrite}
					<button type="button" class="wbr-btn" onclick={openUpload}>
						<Icon name="upload" size={15} /> Upload
					</button>
				{/if}
			</EmptyState>
		{:else}
			<table class="listing">
				<thead>
					<tr>
						<th class="check">
							<input
								type="checkbox"
								checked={allSelected}
								indeterminate={selected.length > 0 && !allSelected}
								onchange={toggleAll}
								aria-label="Select all"
							/>
						</th>
						<th>Name</th>
						<th class="num">Size</th>
						<th class="date">Modified</th>
						<th class="acts"></th>
					</tr>
				</thead>
				<tbody>
					{#each entries as e (e.name)}
						<tr
							class={['row', selectedSet.has(e.name) && 'sel', clipboard?.mode === 'cut' && clipboard.paths.includes(joinPath(cwd, e.name)) && 'cut']}
							oncontextmenu={(ev) => onRowContextMenu(ev, e)}
						>
							<td class="check">
								<input
									type="checkbox"
									checked={selectedSet.has(e.name)}
									onchange={(ev) => {
										const checked = (ev.currentTarget as HTMLInputElement).checked;
										selected = checked
											? [...new Set([...selected, e.name])]
											: selected.filter((n) => n !== e.name);
										lastClicked = e.name;
									}}
									aria-label={`Select ${e.name}`}
								/>
							</td>
							<td>
								<button
									type="button"
									class="name"
									onclick={(ev) => {
										if (e.type === 'dir' && !ev.metaKey && !ev.ctrlKey && !ev.shiftKey) {
											openDir(e.name);
											return;
										}
										toggleSelect(e.name, ev);
									}}
									ondblclick={() => activateEntry(e)}
								>
									<Icon
										name={e.type === 'dir' ? 'folder' : isImage(e.name) ? 'image' : 'file'}
										size={15}
									/>
									<span>{e.name}</span>
								</button>
							</td>
							<td class="num">{e.type === 'dir' ? '—' : formatBytes(e.size)}</td>
							<td class="date">{e.mtime ? new Date(e.mtime * 1000).toLocaleString() : '—'}</td>
							<td class="acts">
								{#if e.type === 'dir'}
									<button
										type="button"
										class="icon-btn"
										title="Download as zip"
										disabled={zipBusy}
										onclick={() => downloadSelected([e])}
									>
										<Icon name="download" size={14} />
									</button>
								{:else}
									{#if isImage(e.name)}
										<button type="button" class="icon-btn" title="Preview" onclick={() => openPreview(e)}>
											<Icon name="image" size={14} />
										</button>
									{:else}
										<button type="button" class="icon-btn" title="Edit" onclick={() => openEditor(e)}>
											<Icon name="pencil" size={14} />
										</button>
									{/if}
									<button type="button" class="icon-btn" title="Download" onclick={() => download(e)}>
										<Icon name="download" size={14} />
									</button>
								{/if}
								{#if canWrite}
									<button type="button" class="icon-btn" title="Rename" onclick={() => startRename(e)}>
										<Icon name="file" size={14} />
									</button>
								{/if}
								<button
									type="button"
									class="icon-btn danger"
									title={canTrash ? 'Move to trash' : 'Delete'}
									onclick={() => doDeleteSelected([e])}
								>
									<Icon name="trash" size={14} />
								</button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</div>
	{/if}
</Card>

<ContextMenu bind:open={menuOpen} x={menuX} y={menuY} items={menuItems} onselect={onMenuSelect} />

<SiteUploadModal bind:open={uploadOpen} siteName={site.name} {tree} dest={cwd} ondone={load} />

<Modal bind:open={mkdirOpen} title="New folder" locked={mkdirBusy}>
	<label class="wbr-field">
		<span>Folder name</span>
		<input bind:value={mkdirName} placeholder="assets" required autocomplete="off" />
	</label>
	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" disabled={mkdirBusy} onclick={() => (mkdirOpen = false)}>
			Cancel
		</button>
		<button type="button" class="wbr-btn" disabled={mkdirBusy || !mkdirName.trim()} onclick={doMkdir}>
			{mkdirBusy ? 'Creating…' : 'Create'}
		</button>
	{/snippet}
</Modal>

<Modal bind:open={renameOpen} title="Rename" locked={renameBusy}>
	<label class="wbr-field">
		<span>New name</span>
		<input bind:value={renameTo} required autocomplete="off" />
	</label>
	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" disabled={renameBusy} onclick={() => (renameOpen = false)}>
			Cancel
		</button>
		<button type="button" class="wbr-btn" disabled={renameBusy || !renameTo.trim()} onclick={doRename}>
			{renameBusy ? 'Saving…' : 'Rename'}
		</button>
	{/snippet}
</Modal>

<Modal bind:open={newFileOpen} title="New file">
	<label class="wbr-field">
		<span>File name</span>
		<input
			bind:value={newFileName}
			placeholder="index.html"
			required
			autocomplete="off"
			onkeydown={(e) => {
				if (e.key === 'Enter') {
					e.preventDefault();
					createNewFile();
				}
			}}
		/>
	</label>
	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" onclick={() => (newFileOpen = false)}>Cancel</button>
		<button type="button" class="wbr-btn" disabled={!newFileName.trim()} onclick={createNewFile}>Create</button>
	{/snippet}
</Modal>

<Modal
	bind:open={editorOpen}
	title={editorIsNew ? `New file · ${editorName}` : editorName}
	description={`${tree}/${editorPath}${editorDirty ? ' · unsaved' : ''}`}
	width="52rem"
	locked={editorSaving}
	onclose={() => {
		void onEditorModalClose();
	}}
>
	{#if editorLoading}
		<Skeleton lines={8} />
	{:else}
		<CodeEditor
			bind:value={editorContent}
			filename={editorName}
			disabled={editorSaving || !canWrite}
			onsave={() => {
				if (canWrite) void saveEditor();
			}}
		/>
		<p class="editor-meta wbr-muted">
			{formatBytes(editorBytes)}
			{#if editorDirty}<span class="dirty">· modified</span>{/if}
			{#if canWrite}<span class="hint">Ctrl/⌘+S to save</span>{/if}
		</p>
	{/if}
	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" disabled={editorSaving} onclick={requestCloseEditor}>
			Close
		</button>
		{#if canWrite}
			<button
				type="button"
				class="wbr-btn"
				disabled={editorSaving || editorLoading || (!editorDirty && !editorIsNew)}
				onclick={saveEditor}
			>
				{editorSaving ? 'Saving…' : 'Save'}
			</button>
		{/if}
	{/snippet}
</Modal>

<Modal bind:open={previewOpen} title={previewName} description={`${tree}/${previewPath}`} width="42rem">
	<div class="preview">
		<img src={rawUrl(previewPath, true)} alt={previewName} />
	</div>
	{#snippet footer()}
		<button type="button" class="wbr-btn wbr-btn-ghost" onclick={() => (previewOpen = false)}>Close</button>
		<a class="wbr-btn" href={rawUrl(previewPath)} target="_blank" rel="noopener">
			<Icon name="download" size={14} /> Download
		</a>
	{/snippet}
</Modal>

<style>
	.note {
		display: flex;
		gap: 0.65rem;
		align-items: flex-start;
		padding: 0.8rem 1rem;
		margin-bottom: 1rem;
		border-radius: var(--radius);
		background: var(--info-soft);
		color: var(--info);
	}

	.note p {
		margin: 0;
		flex: 1;
		color: var(--text);
		font-size: 0.9rem;
	}

	.note-dismiss {
		flex-shrink: 0;
		background: none;
		border: 0;
		color: var(--subtle);
		padding: 0.2rem;
		border-radius: 6px;
		cursor: pointer;
	}

	.note-dismiss:hover {
		background: var(--surface-3);
		color: var(--text);
	}

	.toolbar {
		display: flex;
		flex-wrap: wrap;
		gap: 0.35rem;
		align-items: center;
	}

	.sep-bar {
		width: 1px;
		height: 1.2rem;
		background: var(--border);
		margin: 0 0.15rem;
	}

	.tree-switch {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem;
		margin-bottom: 0.75rem;
	}

	.tree-btn {
		border: 1px solid var(--border);
		background: transparent;
		padding: 0.3rem 0.7rem;
		border-radius: var(--radius-sm);
		font: inherit;
		font-size: 0.82rem;
		font-weight: 700;
		color: var(--muted);
		cursor: pointer;
		text-transform: lowercase;
	}

	.tree-btn:hover:not(:disabled) {
		background: var(--surface-3);
		color: var(--text);
	}

	.tree-btn.on {
		background: var(--accent-soft);
		border-color: transparent;
		color: var(--accent);
	}

	.trash-btn {
		margin-left: auto;
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}

	.badge {
		min-width: 1.1rem;
		padding: 0 0.3rem;
		border-radius: 999px;
		background: var(--accent);
		color: var(--bg, #fff);
		font-size: 0.7rem;
		line-height: 1.1rem;
		text-align: center;
	}

	.tree-btn:disabled {
		opacity: 0.55;
		cursor: default;
	}

	.crumbs {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.15rem;
		margin-bottom: 0.85rem;
		font-size: 0.88rem;
	}

	.crumb {
		background: none;
		border: 0;
		padding: 0.15rem 0.35rem;
		border-radius: var(--radius-sm);
		font: inherit;
		font-weight: 700;
		color: var(--accent);
		cursor: pointer;
	}

	.crumb:hover {
		background: var(--accent-soft);
	}

	.crumb.current {
		color: var(--text);
		cursor: default;
	}

	.sep {
		color: var(--subtle);
	}

	.listing-wrap {
		min-height: 8rem;
	}

	.listing {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.9rem;
	}

	.listing th,
	.listing td {
		text-align: left;
		padding: 0.45rem 0.35rem;
		border-bottom: 1px solid var(--border);
	}

	.listing th {
		font-size: 0.75rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--muted);
	}

	.listing tr.sel {
		background: var(--accent-soft);
	}

	.listing tr.cut .name span {
		opacity: 0.55;
		font-style: italic;
	}

	.check {
		width: 1.75rem;
	}

	.name {
		display: inline-flex;
		align-items: center;
		gap: 0.45rem;
		background: none;
		border: 0;
		padding: 0;
		font: inherit;
		font-weight: 700;
		color: var(--text);
		cursor: pointer;
		text-align: left;
	}

	.num,
	.date {
		white-space: nowrap;
		color: var(--muted);
		font-variant-numeric: tabular-nums;
	}

	.acts {
		text-align: right;
		white-space: nowrap;
	}

	.icon-btn {
		background: none;
		border: 0;
		padding: 0.3rem;
		border-radius: var(--radius-sm);
		color: var(--muted);
		cursor: pointer;
	}

	.icon-btn:hover {
		background: var(--surface-3);
		color: var(--text);
	}

	.icon-btn.danger:hover {
		background: var(--danger-soft);
		color: var(--danger);
	}

	.editor-meta {
		display: flex;
		flex-wrap: wrap;
		gap: 0.35rem 0.75rem;
		margin: 0.55rem 0 0;
		font-size: 0.8rem;
	}

	.dirty {
		color: var(--warn, #b45309);
		font-weight: 700;
	}

	.hint {
		margin-left: auto;
		opacity: 0.75;
	}

	.preview {
		display: grid;
		place-items: center;
		min-height: 12rem;
		background: var(--surface-2, var(--surface));
		border: 1px solid var(--border);
		border-radius: var(--radius);
		padding: 1rem;
	}

	.preview img {
		max-width: 100%;
		max-height: min(60vh, 28rem);
		object-fit: contain;
	}
</style>
