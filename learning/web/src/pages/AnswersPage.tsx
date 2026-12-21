import { For, Show, createEffect, createSignal } from 'solid-js';
import { ArrowRight, ChevronLeft, ChevronRight, Search, ShieldBan, Trash2 } from 'lucide-solid';
import { api, formatTime } from '../api';
import { RichText } from '../components/RichText';
import type { ConfirmOptions } from '../components/ConfirmDialog';
import type { ChatAnswer, GroupInfo } from '../types';

export function AnswersPage(props: {
  groups: GroupInfo[];
  learnMaxCount: number;
  initialGroupID: string;
  onPreviewMeme: (mediaID: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onToast: (kind: 'success' | 'error', msg: string) => void;
  onDataChanged: () => void;
}) {
  const [groupID, setGroupID] = createSignal(props.initialGroupID);
  const [query, setQuery] = createSignal('');
  const [appliedQuery, setAppliedQuery] = createSignal('');
  const [page, setPage] = createSignal(1);
  const [items, setItems] = createSignal<ChatAnswer[]>([]);
  const [total, setTotal] = createSignal(0);
  const [loading, setLoading] = createSignal(false);
  const perPage = 15;

  createEffect(() => {
    if (props.initialGroupID) {
      setGroupID(props.initialGroupID);
      setPage(1);
    }
  });

  const load = async () => {
    setLoading(true);
    try {
      const res = await api.queryAnswers({
        groupID: groupID(),
        q: appliedQuery(),
        page: page(),
        perPage,
      });
      setItems(res.items || []);
      setTotal(res.total || 0);
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '加载语录失败');
    } finally {
      setLoading(false);
    }
  };

  createEffect(() => {
    groupID();
    appliedQuery();
    page();
    load();
  });

  const maxPage = () => Math.max(1, Math.ceil(total() / perPage));

  const requestBan = (item: ChatAnswer) => {
    props.onConfirm({
      title: '禁用该条已学回复？',
      description: `将关键词「${item.keywords}」加入群 ${item.group_id} 的禁用黑名单（若 ≥2 个群禁用将自动升级全局禁用），并从学习库删除对应记录，之后机器人不会再学习或回复此内容。`,
      confirmLabel: '确认禁用并从学习库删除',
      danger: true,
      onConfirm: async () => {
        await api.ban({ type: 'answer', id: item.id });
        props.onToast('success', `已禁用「${item.keywords}」并清理对应语录`);
        await load();
        props.onDataChanged();
      },
    });
  };

  const requestDelete = (item: ChatAnswer) => {
    props.onConfirm({
      title: '仅删除此条语录记录？',
      description: `这会删除「${item.context_keywords || ''} → ${item.keywords}」的当前学习记录，但不会加入黑名单；若群友以后重复发送，机器人仍可能重新学到。`,
      confirmLabel: '确认仅删除此记录',
      danger: false,
      onConfirm: async () => {
        await api.deleteItem('answer', item.id);
        props.onToast('success', '已删除该条语录记录');
        await load();
        props.onDataChanged();
      },
    });
  };

  return (
    <div class="animate-rise space-y-5">
      <div class="border-b border-rule pb-5">
        <p class="font-mono text-[11px] tracking-widest uppercase text-vermilion">
          CORPUS · 已学语录库
        </p>
        <h1 class="mt-1 font-serif text-2xl font-semibold text-ink sm:text-3xl">
          触发上文与学会的回复
        </h1>
        <p class="mt-1 text-xs text-ink-muted">
          按学习次数降序排列；包含本地缓存表情包的语录支持直接点击缩略图放大预览。
        </p>
      </div>

      {/* Filter & group pills */}
      <div class="space-y-3 border border-rule bg-ivory p-4">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            setPage(1);
            setAppliedQuery(query().trim());
          }}
          class="flex flex-wrap gap-2"
        >
          <div class="relative min-w-56 flex-1">
            <Search class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-ink-faint" />
            <input
              type="text"
              value={query()}
              onInput={(e) => setQuery(e.currentTarget.value)}
              placeholder="搜索触发上文、回复关键词或具体句式…"
              class="w-full border border-rule-strong bg-paper/45 py-2 pr-3 pl-9 text-sm text-ink placeholder:text-ink-faint focus:border-vermilion focus:bg-ivory focus:outline-none"
            />
          </div>
          <button
            type="submit"
            class="bg-ink px-4 py-2 text-xs font-medium text-ivory transition-colors hover:bg-ink/85"
          >
            搜索语录
          </button>
          <Show when={appliedQuery() || groupID()}>
            <button
              type="button"
              onClick={() => {
                setQuery('');
                setAppliedQuery('');
                setGroupID('');
                setPage(1);
              }}
              class="border border-rule-strong bg-ivory px-3 py-2 text-xs text-ink-muted transition-colors hover:bg-sand hover:text-ink"
            >
              清空筛选
            </button>
          </Show>
        </form>

        <div class="flex flex-wrap items-center gap-1.5">
          <span class="mr-1 text-xs text-ink-faint">按群筛选：</span>
          <button
            type="button"
            onClick={() => {
              setGroupID('');
              setPage(1);
            }}
            class={`px-2.5 py-1 text-xs font-medium transition-colors ${
              groupID() === ''
                ? 'bg-vermilion text-ivory'
                : 'border border-rule bg-paper text-ink-muted hover:text-ink'
            }`}
          >
            全部群聊
          </button>
          <For each={props.groups}>
            {(g) => (
              <button
                type="button"
                onClick={() => {
                  setGroupID(g.id);
                  setPage(1);
                }}
                class={`px-2.5 py-1 text-xs font-medium transition-colors ${
                  groupID() === g.id
                    ? 'bg-vermilion text-ivory'
                    : 'border border-rule bg-paper text-ink-muted hover:text-ink'
                }`}
              >
                {g.name ? `${g.name} (${g.id})` : g.id}
              </button>
            )}
          </For>
        </div>
      </div>

      {/* Corpus Pair Ledger */}
      <div class="border border-rule bg-ivory">
        <Show
          when={!loading() || items().length > 0}
          fallback={<div class="p-10 text-center text-sm text-ink-muted">正在加载已学语录…</div>}
        >
          <Show
            when={items().length > 0}
            fallback={
              <div class="p-12 text-center text-sm text-ink-muted">
                没有找到符合条件的已学语录。
              </div>
            }
          >
            <div class="divide-y divide-rule">
              <For each={items()}>
                {(item) => {
                  const pct = () =>
                    Math.min(100, Math.round((item.count / Math.max(props.learnMaxCount, 1)) * 100));
                  return (
                    <div class="grid gap-4 p-5 transition-colors hover:bg-paper/45 lg:grid-cols-12 lg:items-center">
                      {/* Trigger context */}
                      <div class="lg:col-span-3">
                        <div class="mb-1 flex items-center gap-2">
                          <span class="font-mono text-[10px] uppercase tracking-wider text-ink-faint">
                            触发上文
                          </span>
                          <span class="border border-rule bg-paper px-1.5 py-0.5 font-mono text-[11px] text-ink-muted">
                            群 {item.group_id}
                          </span>
                        </div>
                        <div class="text-sm font-semibold text-ink">
                          <RichText text={item.context_keywords || '—'} onPreviewMeme={props.onPreviewMeme} compact />
                        </div>
                      </div>

                      {/* Arrow + Learned variants */}
                      <div class="flex items-start gap-3 lg:col-span-5">
                        <ArrowRight class="mt-1 hidden h-4 w-4 shrink-0 text-vermilion lg:block" />
                        <div class="min-w-0 flex-1 space-y-1.5">
                          <div class="font-mono text-[10px] uppercase tracking-wider text-ink-faint">
                            学会的回复变体（共 {item.messages?.length ?? 0} 条）
                          </div>
                          <For each={item.messages}>
                            {(variant) => (
                              <div class="border-l-2 border-vermilion/45 bg-paper/70 px-3 py-1.5 text-sm text-ink">
                                <RichText text={variant} onPreviewMeme={props.onPreviewMeme} />
                              </div>
                            )}
                          </For>
                        </div>
                      </div>

                      {/* Weight bar + metadata */}
                      <div class="lg:col-span-2">
                        <div class="flex items-baseline justify-between text-xs">
                          <span class="text-ink-muted">学习次数</span>
                          <span class="font-mono font-semibold text-ink tabular-nums">
                            {item.count} / {props.learnMaxCount}
                          </span>
                        </div>
                        <div class="mt-1.5 h-1.5 w-full overflow-hidden bg-sand">
                          <div class="h-full bg-vermilion transition-all" style={{ width: `${pct()}%` }} />
                        </div>
                        <div class="mt-2 font-mono text-[11px] text-ink-faint">
                          {formatTime(item.updated_at)}
                        </div>
                      </div>

                      {/* Explicit actions */}
                      <div class="flex flex-wrap gap-2 lg:col-span-2 lg:flex-col lg:items-stretch">
                        <button
                          type="button"
                          onClick={() => requestBan(item)}
                          class="inline-flex items-center justify-center gap-1.5 border border-vermilion/40 bg-vermilion-soft px-3 py-1.5 text-xs font-medium text-vermilion transition-colors hover:bg-vermilion hover:text-ivory"
                        >
                          <ShieldBan class="h-3.5 w-3.5" />
                          禁用该回复
                        </button>
                        <button
                          type="button"
                          onClick={() => requestDelete(item)}
                          class="inline-flex items-center justify-center gap-1.5 border border-rule-strong bg-ivory px-3 py-1.5 text-xs font-medium text-ink-muted transition-colors hover:bg-sand hover:text-ink"
                        >
                          <Trash2 class="h-3.5 w-3.5" />
                          仅删除此条
                        </button>
                      </div>
                    </div>
                  );
                }}
              </For>
            </div>
          </Show>
        </Show>

        {/* Pagination */}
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
