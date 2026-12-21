import { For } from 'solid-js';
import { AlertCircle, CheckCircle2, X } from 'lucide-solid';

export interface ToastItem {
  id: number;
  kind: 'success' | 'error';
  message: string;
}

export function ToastStack(props: { items: ToastItem[]; onDismiss: (id: number) => void }) {
  return (
    <div
      class="pointer-events-none fixed right-5 bottom-5 z-50 flex w-full max-w-sm flex-col gap-2"
      aria-live="polite"
    >
      <For each={props.items}>
        {(item) => (
          <div
            class={`animate-rise pointer-events-auto flex items-start gap-2.5 border px-4 py-3 text-sm shadow-lg ${
              item.kind === 'error'
                ? 'border-vermilion bg-ivory text-ink'
                : 'border-ink bg-ink text-ivory'
            }`}
          >
            {item.kind === 'error' ? (
              <AlertCircle class="mt-0.5 h-4 w-4 shrink-0 text-vermilion" />
            ) : (
              <CheckCircle2 class="mt-0.5 h-4 w-4 shrink-0 text-emerald-400" />
            )}
            <span class="flex-1 leading-snug">{item.message}</span>
            <button
              type="button"
              aria-label="关闭通知"
              onClick={() => props.onDismiss(item.id)}
              class="opacity-65 transition-opacity hover:opacity-100"
            >
              <X class="h-3.5 w-3.5" />
            </button>
          </div>
        )}
      </For>
    </div>
  );
}
