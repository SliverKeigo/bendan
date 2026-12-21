import { For, createMemo } from 'solid-js';
import { Smile, ZoomIn } from 'lucide-solid';

type Segment =
  | { kind: 'text'; value: string }
  | { kind: 'meme'; id: string }
  | { kind: 'face'; id: string };

const TOKEN_RE = /\[(meme:[0-9a-f]{24}\.(?:jpg|png|gif|webp)|face:\d+)\]/g;

function parseSegments(canonical: string): Segment[] {
  const out: Segment[] = [];
  let last = 0;
  TOKEN_RE.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = TOKEN_RE.exec(canonical)) !== null) {
    if (match.index > last) {
      out.push({ kind: 'text', value: canonical.slice(last, match.index) });
    }
    const tok = match[1];
    if (tok.startsWith('meme:')) {
      out.push({ kind: 'meme', id: tok.slice(5) });
    } else if (tok.startsWith('face:')) {
      out.push({ kind: 'face', id: tok.slice(5) });
    }
    last = match.index + match[0].length;
  }
  if (last < canonical.length) {
    out.push({ kind: 'text', value: canonical.slice(last) });
  }
  return out;
}

export function RichText(props: {
  text: string;
  onPreviewMeme?: (mediaID: string) => void;
  compact?: boolean;
}) {
  const segments = createMemo(() => parseSegments(props.text || ''));

  return (
    <span class="inline-flex flex-wrap items-center gap-1.5 break-all leading-relaxed">
      <For each={segments()}>
        {(seg) => {
          if (seg.kind === 'text') {
            return <span class="whitespace-pre-wrap">{seg.value}</span>;
          }
          if (seg.kind === 'face') {
            return (
              <span class="inline-flex items-center gap-1 rounded border border-amber-ink/20 bg-amber-soft px-1.5 py-0.5 font-mono text-[11px] font-medium text-amber-ink">
                <Smile class="h-3 w-3 shrink-0" />
                QQ表情 #{seg.id}
              </span>
            );
          }
          const src = `/learning/api/media/${encodeURIComponent(seg.id)}`;
          return (
            <button
              type="button"
              onClick={() => props.onPreviewMeme?.(seg.id)}
              title="点击放大查看已缓存的表情包"
              class="group relative inline-flex overflow-hidden rounded-md border border-rule bg-sand/60 transition-colors hover:border-vermilion"
            >
              <img
                src={src}
                alt={`缓存表情包 ${seg.id}`}
                loading="lazy"
                class={props.compact ? 'h-12 w-12 object-cover' : 'max-h-20 max-w-24 object-contain'}
              />
              <span class="pointer-events-none absolute inset-0 flex items-center justify-center bg-ink/45 text-ivory opacity-0 transition-opacity duration-150 group-hover:opacity-100">
                <ZoomIn class="h-4 w-4" />
              </span>
            </button>
          );
        }}
      </For>
    </span>
  );
}
