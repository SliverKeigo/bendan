import { For, Show, createEffect, createSignal } from 'solid-js';
import { ChevronLeft, ChevronRight, Globe, Search, ShieldBan, Undo2 } from 'lucide-solid';
import { api, formatTime } from '../api';
import { RichText } from '../components/RichText';
import type { ConfirmOptions } from '../components/ConfirmDialog';
import type { BlacklistEntry } from '../types';

export function BlacklistPage(props: {
  onPreviewMeme: (mediaID: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onToast: (kind: 'success' | 'error', msg: string) => void;
  onDataChanged: () => void;
}) {
  const [newKeyword, setNewKeyword] = createSignal('');
  const [query, setQuery] = createSignal('');
  const [appliedQuery, setAppliedQuery] = createSignal('');
  const [page, setPage] = createSignal(1);
  const [items, setItems] = createSignal<BlacklistEntry[]>([]);
  const [total, setTotal] = createSignal(0);
  const [loading, setLoading] = createSignal(false);
  const perPage = 20;

  const load = async () => {
    setLoading(true);
    try {
      const res = await api.queryBlacklist(appliedQuery(), page(), perPage);
      setItems(res.items || []);
      setTotal(res.total || 0);
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '加载黑名单失败');
    } finally {
      setLoading(false);
    }
  };

  createEffect(() => {
    appliedQuery();
    page();
    load();
  });

  const maxPage = () => Math.max(1, Math.ceil(total() / perPage));

  const requestGlobalBan = (e: Event) => {
    e.preventDefault();
    const kw = newKeyword().trim();
    if (!kw) return;
    props.onConfirm({
      title: '确认全局禁用该关键词？',
      description: `将「${kw}」写入全局黑名单，并立即从所有群的学习库中删除与之关联的触发上文和回复。`,
      confirmLabel: '写入全局黑名单并清理语录',
      danger: true,
      onConfirm: async () => {
        await api.ban({ type: 'keyword', keywords: kw, force_global: true });
        setNewKeyword('');
        props.onToast('success', `已全局禁用「${kw}」`);
        await load();
        props.onDataChanged();
      },
    });
  };

  const requestUnban = (entry: BlacklistEntry) => {
    props.onConfirm({
      title: '解除该条目的禁用限制？',
      description: `从黑名单中移除「${entry.keywords}」后，机器人以后可以重新学习并回复这条语录。`,
      confirmLabel: '确认解除禁用',
      danger: false,
      onConfirm: async () => {
        await api.deleteItem('blacklist', entry.id);
        props.onToast('success', `已解除「${entry.keywords}」的禁用限制`);
        await load();
        props.onDataChanged();
      },
    });
  };

  return (
    <div class="animate-rise space-y-5">
      <div class="border-b border-rule pb-5">
        <p class="font-mono text-[11px] tracking-widest uppercase text-vermilion">
          BLACKLIST · 禁用黑名单台账
        </p>
        <h1 class="mt-1 font-serif text-2xl font-semibold text-ink sm:text-3xl">
          已禁用语录与表情包
        </h1>
        <p class="mt-1 text-xs text-ink-muted">
          单群禁用仅屏蔽该群；同一关键词在 2 个及以上群被禁用时会自动升级为全局禁用。
        </p>
      </div>

      <div class="grid gap-4 border border-rule bg-ivory p-4 lg:grid-cols-12">
        <form onSubmit={requestGlobalBan} class="flex gap-2 lg:col-span-7">
          <input
            type="text"
            value={newKeyword()}
            onInput={(e) => setNewKeyword(e.currentTarget.value)}
            placeholder="输入要全局禁用的关键词或 [meme:...] 标识"
            class="min-w-0 flex-1 border border-rule-strong bg-paper/45 px-3 py-2 text-sm text-ink placeholder:text-ink-faint focus:border-vermilion focus:bg-ivory focus:outline-none"
          />
          <button
            type="submit"
            class="inline-flex items-center gap-1.5 bg-vermilion px-4 py-2 text-xs font-semibold text-ivory transition-colors hover:bg-vermilion-dark"
          >
            <ShieldBan class="h-3.5 w-3.5" />
            加入全局禁用
          </button>
        </form>

        <form
          onSubmit={(e) => {
            e.preventDefault();
            setPage(1);
            setAppliedQuery(query().trim());
          }}
          class="flex gap-2 lg:col-span-5"
        >
          <div class="relative flex-1">
            <Search class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-ink-faint" />
            <input
              type="text"
              value={query()}
              onInput={(e) => setQuery(e.currentTarget.value)}
              placeholder="搜索黑名单…"
              class="w-full border border-rule-strong bg-paper/45 py-2 pr-3 pl-9 text-sm text-ink placeholder:text-ink-faint focus:border-vermilion focus:bg-ivory focus:outline-none"
            />
          </div>
          <button
            type="submit"
            class="border border-ink bg-ink px-3.5 py-2 text-xs font-medium text-ivory hover:bg-ink/85"
          >
            搜索
          </button>
        </form>
      </div>

      <div class="border border-rule bg-ivory">
        <Show
          when={!loading() || items().length > 0}
          fallback={<div class="p-10 text-center text-sm text-ink-muted">正在加载黑名单…</div>}
        >
          <Show
            when={items().length > 0}
            fallback={<div class="p-12 text-center text-sm text-ink-muted">黑名单为空。</div>}
          >
            <div class="divide-y divide-rule">
              <For each={items()}>
                {(entry) => (
                  <div class="flex flex-wrap items-center justify-between gap-4 px-5 py-4 transition-colors hover:bg-paper/45">
                    <div class="min-w-0 flex-1 space-y-1.5">
                      <div class="text-sm font-medium text-ink">
                        <RichText text={entry.keywords} onPreviewMeme={props.onPreviewMeme} />
                      </div>
                      <div class="flex flex-wrap items-center gap-2 text-xs">
                        {entry.global_ban ? (
                          <span class="inline-flex items-center gap-1 bg-vermilion-soft px-2 py-0.5 font-medium text-vermilion">
                            <Globe class="h-3 w-3" />
                            全局禁用
                          </span>
                        ) : (
                          <span class="border border-rule-strong bg-paper px-2 py-0.5 font-mono text-ink-muted">
                            仅限群：{(entry.ban_group_ids || []).join(', ')}
                          </span>
                        )}
                        <span class="font-mono text-[11px] text-ink-faint">
                          更新于 {formatTime(entry.updated_at)}
                        </span>
                      </div>
                    </div>

                    <button
                      type="button"
                      onClick={() => requestUnban(entry)}
                      class="inline-flex items-center gap-1.5 border border-rule-strong bg-ivory px-3 py-1.5 text-xs font-medium text-ink transition-colors hover:border-ink hover:bg-sand"
                    >
                      <Undo2 class="h-3.5 w-3.5" />
                      解除禁用（重新允许学习）
                    </button>
                  </div>
                )}
              </For>
            </div>
          </Show>
        </Show>

        <div class="flex items-center justify-between border-t border-rule bg-paper/60 px-5 py-3 text-xs text-ink-muted">
          <span class="tabular-nums">
            共 {total()} 条记录 · 第 {page()} / {maxPage()} 页
          </span>
          <div class="flex items-center gap-1.5">
            <button
              type="button"
              disabled={page() <= 1}
              onClick={() => setPage((p) => Math.max(1, p - 1))}
              class="inline-flex items-center gap-1 border border-rule-strong bg-ivory px-2.5 py-1 text-ink transition-colors hover:bg-sand disabled:opacity-40"
            >
              <ChevronLeft class="h-3.5 w-3.5" />
              上一页
            </button>
            <button
              type="button"
              disabled={page() >= maxPage()}
              onClick={() => setPage((p) => p + 1)}
              class="inline-flex items-center gap-1 border border-rule-strong bg-ivory px-2.5 py-1 text-ink transition-colors hover:bg-sand disabled:opacity-40"
            >
              下一页
              <ChevronRight class="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}
