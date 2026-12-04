export type ToastKind = 'success' | 'error' | 'info' | 'warn';

export type ToastAction = {
	label: string;
	onclick: () => void | Promise<void>;
};

export type Toast = {
	id: number;
	kind: ToastKind;
	message: string;
	action?: ToastAction;
};

class ToastStore {
	items = $state<Toast[]>([]);
	#next = 1;

	push(
		kind: ToastKind,
		message: string,
		timeoutMs = kind === 'error' ? 7000 : 4000,
		action?: ToastAction
	) {
		const id = this.#next++;
		this.items.push({ id, kind, message, action });
		if (timeoutMs > 0) setTimeout(() => this.dismiss(id), timeoutMs);
		return id;
	}

	success(message: string) {
		return this.push('success', message);
	}

	/** Success toast with a single action button (e.g. Undo). Lingers a bit longer. */
	successWithAction(message: string, action: ToastAction, timeoutMs = 10000) {
		return this.push('success', message, timeoutMs, action);
	}

	error(message: string) {
		return this.push('error', message);
	}

	info(message: string) {
		return this.push('info', message);
	}

	dismiss(id: number) {
		const i = this.items.findIndex((t) => t.id === id);
		if (i >= 0) this.items.splice(i, 1);
	}
}

export const toasts = new ToastStore();
