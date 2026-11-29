<script lang="ts">
	import { onDestroy, onMount } from 'svelte';
	import { EditorView, keymap, lineNumbers, highlightActiveLine, drawSelection } from '@codemirror/view';
	import { EditorState, Compartment } from '@codemirror/state';
	import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
	import { bracketMatching, defaultHighlightStyle, syntaxHighlighting, foldGutter, foldKeymap } from '@codemirror/language';
	import { html } from '@codemirror/lang-html';
	import { css } from '@codemirror/lang-css';
	import { javascript } from '@codemirror/lang-javascript';
	import { json } from '@codemirror/lang-json';
	import { markdown } from '@codemirror/lang-markdown';
	import { xml } from '@codemirror/lang-xml';

	type Props = {
		value?: string;
		filename?: string;
		disabled?: boolean;
		onsave?: () => void;
		onchange?: (value: string) => void;
	};

	let {
		value = $bindable(''),
		filename = '',
		disabled = false,
		onsave,
		onchange
	}: Props = $props();

	let host: HTMLDivElement | undefined = $state();
	let view: EditorView | undefined;
	let langCompartment = new Compartment();
	let editableCompartment = new Compartment();
	let syncing = false;

	function languageFor(name: string) {
		const n = name.toLowerCase();
		if (/\.(html?|svelte)$/.test(n)) return html();
		if (/\.css$/.test(n)) return css();
		if (/\.tsx?$/.test(n)) return javascript({ typescript: true, jsx: n.endsWith('x') });
		if (/\.jsx?$|\.mjs$|\.cjs$/.test(n)) return javascript({ jsx: n.endsWith('x') });
		if (/\.json$/.test(n)) return json();
		if (/\.md$|\.markdown$/.test(n)) return markdown();
		if (/\.xml$|\.svg$/.test(n)) return xml();
		return [];
	}

	function emitChange(next: string) {
		if (syncing) return;
		value = next;
		onchange?.(next);
	}

	onMount(() => {
		if (!host) return;
		view = new EditorView({
			parent: host,
			state: EditorState.create({
				doc: value,
				extensions: [
					lineNumbers(),
					highlightActiveLine(),
					foldGutter(),
					drawSelection(),
					history(),
					bracketMatching(),
					syntaxHighlighting(defaultHighlightStyle, { fallback: true }),
					keymap.of([
						indentWithTab,
						...defaultKeymap,
						...historyKeymap,
						...foldKeymap,
						{
							key: 'Mod-s',
							run: () => {
								onsave?.();
								return true;
							}
						}
					]),
					langCompartment.of(languageFor(filename)),
					editableCompartment.of(EditorView.editable.of(!disabled)),
					EditorView.updateListener.of((u) => {
						if (u.docChanged) emitChange(u.state.doc.toString());
					}),
					EditorView.theme({
						'&': {
							height: '100%',
							fontSize: '0.85rem',
							border: '1px solid var(--border)',
							borderRadius: 'var(--radius-sm)',
							background: 'var(--surface-2, var(--surface))'
						},
						'.cm-scroller': {
							fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
							minHeight: 'min(60vh, 28rem)',
							maxHeight: 'min(70vh, 36rem)',
							overflow: 'auto'
						},
						'.cm-content': { caretColor: 'var(--text)' },
						'.cm-gutters': {
							background: 'var(--surface-3, var(--surface-2))',
							color: 'var(--muted)',
							borderRight: '1px solid var(--border)'
						},
						'&.cm-focused': { outline: '2px solid var(--accent-soft)' }
					})
				]
			})
		});
	});

	$effect(() => {
		const next = value;
		if (!view) return;
		const cur = view.state.doc.toString();
		if (cur === next) return;
		syncing = true;
		view.dispatch({
			changes: { from: 0, to: cur.length, insert: next }
		});
		syncing = false;
	});

	$effect(() => {
		if (!view) return;
		view.dispatch({
			effects: langCompartment.reconfigure(languageFor(filename))
		});
	});

	$effect(() => {
		if (!view) return;
		view.dispatch({
			effects: editableCompartment.reconfigure(EditorView.editable.of(!disabled))
		});
	});

	onDestroy(() => {
		view?.destroy();
		view = undefined;
	});
</script>

<div class="code-editor" bind:this={host} role="textbox" aria-label={`Edit ${filename || 'file'}`}></div>

<style>
	.code-editor {
		width: 100%;
		min-height: min(60vh, 28rem);
	}

	.code-editor :global(.cm-editor) {
		width: 100%;
	}
</style>
