import { Show, createEffect, onCleanup } from 'solid-js';
import { ExternalLink, X } from 'lucide-solid';

export function Lightbox(props: { mediaID: string | null; onClose: () => void }) {
  createEffect(() => {
    if (!props.mediaID) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') props.onClose();
    };
    window.addEventListener('keydown', onKey);
    onCleanup(() => window.removeEventListener('keydown', onKey));
  });

  return (
    <Show when={props.mediaID}>
      {(id) => {
        const url = () => `/learning/api/media/${encodeURIComponent(id())}`;
        return (
          <div
            class="fixed inset-0 z-50 flex items-center justify-center bg-ink/75 p-4 backdrop-blur-xs"
            role="dialog"
            aria-modal="true"
            onClick={(e) => {
              if (e.target === e.currentTarget) props.onClose();
            }}
          >
            <div class="animate-rise relative flex max-h-[90vh] max-w-2xl flex-col border border-rule-strong bg-ivory">
              <div class="flex items-center justify-between gap-4 border-b border-rule px-4 py-2.5">
                <div class="min-w-0">
                  <div class="text-xs font-medium text-ink">本地缓存表情包原图</div>
                  <div class="truncate font-mono text-[11px] text-ink-faint">{id()}</div>
                </div>
                <div class="flex items-center gap-1.5">
                  <a
                    href={url()}
                    target="_blank"
                    rel="noreferrer"
                    class="inline-flex items-center gap-1 border border-rule bg-paper px-2.5 py-1 text-xs text-ink transition-colors hover:bg-sand"
                  >
                    <ExternalLink class="h-3.5 w-3.5" />
                    新标签打开
                  </a>
                  <button
                    type="button"
                    aria-label="关闭图片预览"
                    onClick={props.onClose}
                    class="border border-rule bg-paper p-1.5 text-ink transition-colors hover:bg-sand"
                  >
                    <X class="h-4 w-4" />
                  </button>
                </div>
              </div>
              <div class="paper-grid flex items-center justify-center overflow-auto p-6">
                <img
                  src={url()}
                  alt={`缓存表情包 ${id()}`}
                  class="max-h-[70vh] max-w-full object-contain"
                />
              </div>
            </div>
          </div>
        );
      }}
    </Show>
  );
}
