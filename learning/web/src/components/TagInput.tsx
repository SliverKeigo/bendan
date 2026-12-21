import { For, Show, createSignal } from 'solid-js';
import { Plus, X } from 'lucide-solid';

export function TagInput(props: {
  label: string;
  hint: string;
  placeholder: string;
  values: string[];
  onChange: (next: string[]) => void;
  mono?: boolean;
}) {
  const [draft, setDraft] = createSignal('');

  const commit = (raw: string) => {
    const pieces = raw
      .split(/[\r\n,，]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    if (pieces.length === 0) return;
    const set = new Set(props.values);
    for (const p of pieces) set.add(p);
    props.onChange(Array.from(set));
    setDraft('');
  };

  const remove = (target: string) => {
    props.onChange(props.values.filter((v) => v !== target));
  };

  return (
    <div class="space-y-2">
      <div>
        <div class="flex items-baseline justify-between">
          <label class="text-sm font-medium text-ink">{props.label}</label>
          <span class="font-mono text-xs text-ink-faint tabular-nums">共 {props.values.length} 项</span>
        </div>
        <p class="mt-0.5 text-xs text-ink-muted">{props.hint}</p>
      </div>

      <div class="flex gap-2">
        <input
          type="text"
          value={draft()}
          onInput={(e) => setDraft(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              commit(draft());
            }
          }}
          onPaste={(e) => {
            const text = e.clipboardData?.getData('text') || '';
            if (text.includes('\n')) {
              e.preventDefault();
              commit(text);
            }
          }}
          placeholder={props.placeholder}
          class={`min-w-0 flex-1 border border-rule-strong bg-ivory px-3 py-2 text-sm text-ink placeholder:text-ink-faint focus:border-vermilion focus:outline-none ${
            props.mono ? 'font-mono' : ''
          }`}
        />
        <button
          type="button"
          onClick={() => commit(draft())}
          class="inline-flex items-center gap-1 border border-ink bg-ink px-3.5 py-2 text-xs font-medium text-ivory transition-colors hover:bg-ink/85"
        >
          <Plus class="h-3.5 w-3.5" />
          添加条目
        </button>
      </div>

      <div class="min-h-11 border border-rule bg-paper/60 p-2.5">
        <Show
          when={props.values.length > 0}
          fallback={<span class="text-xs text-ink-faint">暂无条目，输入后按回车或点击「添加条目」</span>}
        >
          <div class="flex flex-wrap gap-1.5">
            <For each={props.values}>
              {(item) => (
                <span
                  class={`inline-flex items-center gap-1 border border-rule-strong bg-ivory px-2 py-1 text-xs text-ink ${
                    props.mono ? 'font-mono' : ''
                  }`}
                >
                  {item}
                  <button
                    type="button"
                    aria-label={`移除 ${item}`}
                    onClick={() => remove(item)}
                    class="rounded p-0.5 text-ink-faint transition-colors hover:bg-vermilion-soft hover:text-vermilion"
                  >
                    <X class="h-3 w-3" />
                  </button>
                </span>
              )}
            </For>
          </div>
        </Show>
      </div>
    </div>
  );
}
