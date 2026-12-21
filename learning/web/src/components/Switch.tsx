export function Switch(props: {
  checked: boolean;
  onChange: (next: boolean) => void;
  label: string;
  description?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={props.checked}
      onClick={() => props.onChange(!props.checked)}
      class="flex w-full items-start justify-between gap-4 border border-rule bg-ivory p-4 text-left transition-colors hover:border-rule-strong"
    >
      <div class="min-w-0">
        <div class="flex items-center gap-2">
          <span class="text-sm font-semibold text-ink">{props.label}</span>
          <span
            class={`px-1.5 py-0.5 font-mono text-[11px] font-medium ${
              props.checked
                ? 'bg-moss-soft text-moss'
                : 'bg-sand text-ink-muted'
            }`}
          >
            {props.checked ? '已开启' : '已关闭'}
          </span>
        </div>
        {props.description && (
          <p class="mt-1 text-xs leading-relaxed text-ink-muted">{props.description}</p>
        )}
      </div>

      <span
        class={`relative mt-0.5 inline-flex h-6 w-11 shrink-0 items-center rounded-full border transition-colors duration-200 ${
          props.checked
            ? 'border-vermilion bg-vermilion'
            : 'border-rule-strong bg-sand'
        }`}
      >
        <span
          class={`inline-block h-4 w-4 rounded-full bg-ivory transition-transform duration-200 ${
            props.checked ? 'translate-x-5.5' : 'translate-x-1'
          }`}
        />
      </span>
    </button>
  );
}
