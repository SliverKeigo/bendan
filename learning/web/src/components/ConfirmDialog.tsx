import { Show, createEffect, onCleanup } from 'solid-js';
import { AlertTriangle, X } from 'lucide-solid';

export interface ConfirmOptions {
  title: string;
  description: string;
  confirmLabel: string;
  danger?: boolean;
  onConfirm: () => Promise<void> | void;
}

export function ConfirmDialog(props: {
  options: ConfirmOptions | null;
  busy: boolean;
  onClose: () => void;
  onExecute: () => void;
}) {
  createEffect(() => {
    if (!props.options) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape' && !props.busy) props.onClose();
    };
    window.addEventListener('keydown', onKey);
    onCleanup(() => window.removeEventListener('keydown', onKey));
  });

  return (
    <Show when={props.options}>
      {(opts) => (
        <div
          class="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4 backdrop-blur-[2px]"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget && !props.busy) props.onClose();
          }}
        >
          <div class="animate-rise w-full max-w-md border border-ink/20 bg-ivory shadow-2xl">
            <div class="flex items-start justify-between border-b border-rule px-5 py-4">
              <div class="flex items-center gap-2.5">
                <span
                  class={`flex h-8 w-8 items-center justify-center rounded-full ${
                    opts().danger ? 'bg-vermilion-soft text-vermilion' : 'bg-sand text-ink'
                  }`}
                >
                  <AlertTriangle class="h-4 w-4" />
                </span>
                <h3 class="text-base font-semibold text-ink">{opts().title}</h3>
              </div>
              <button
                type="button"
                aria-label="关闭弹窗"
                disabled={props.busy}
                onClick={props.onClose}
                class="rounded p-1 text-ink-faint transition-colors hover:bg-sand hover:text-ink"
              >
                <X class="h-4 w-4" />
              </button>
            </div>

            <div class="px-5 py-4 text-sm leading-relaxed text-ink-muted">
              {opts().description}
            </div>

            <div class="flex items-center justify-end gap-2.5 border-t border-rule bg-paper/60 px-5 py-3.5">
              <button
                type="button"
                disabled={props.busy}
                onClick={props.onClose}
                class="border border-rule-strong bg-ivory px-3.5 py-2 text-xs font-medium text-ink transition-colors hover:bg-sand disabled:opacity-50"
              >
                取消操作
              </button>
              <button
                type="button"
                disabled={props.busy}
                onClick={props.onExecute}
                class={`px-4 py-2 text-xs font-semibold text-ivory transition-colors disabled:opacity-50 ${
                  opts().danger
                    ? 'bg-vermilion hover:bg-vermilion-dark'
                    : 'bg-ink hover:bg-ink/85'
                }`}
              >
                {props.busy ? '执行中…' : opts().confirmLabel}
              </button>
            </div>
          </div>
        </div>
      )}
    </Show>
  );
}
