import { For, Show, createEffect, createSignal } from 'solid-js';
import { ChevronLeft, ChevronRight, Search, ShieldBan, Trash2 } from 'lucide-solid';
import { api, formatTime } from '../api';
import { RichText } from '../components/RichText';
import type { ConfirmOptions } from '../components/ConfirmDialog';
import type { ChatMessage, GroupInfo } from '../types';

export function MessagesPage(props: {
  groups: GroupInfo[];
  initialGroupID: string;
  onPreviewMeme: (mediaID: string) => void;
  onConfirm: (opts: ConfirmOptions) => void;
  onToast: (kind: 'success' | 'error', msg: string) => void;
  onDataChanged: () => void;
}) {
  const [groupID, setGroupID] = createSignal(props.initialGroupID);
  const [userID, setUserID] = createSignal('');
  const [query, setQuery] = createSignal('');
  const [filters, setFilters] = createSignal({ groupID: props.initialGroupID, userID: '', q: '' });
  const [page, setPage] = createSignal(1);
  const [items, setItems] = createSignal<ChatMessage[]>([]);
  const [total, setTotal] = createSignal(0);
  const [loading, setLoading] = createSignal(false);
  const perPage = 20;

  createEffect(() => {
    if (props.initialGroupID) {
      setGroupID(props.initialGroupID);
      setFilters((f) => ({ ...f, groupID: props.initialGroupID }));
      setPage(1);
    }
  });

  const load = async () => {
    setLoading(true);
    try {
      const f = filters();
      const res = await api.queryMessages({
        groupID: f.groupID,
        userID: f.userID,
        q: f.q,
        page: page(),
        perPage,
      });
      setItems(res.items || []);
      setTotal(res.total || 0);
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '加载聊天记录失败');
    } finally {
      setLoading(false);
    }
  };

  createEffect(() => {
    filters();
    page();
    load();
  });

  const maxPage = () => Math.max(1, Math.ceil(total() / perPage));

  const requestBan = (msg: ChatMessage) => {
    props.onConfirm({
      title: '禁用该句对应的学习语录？',
      description: `将关键词「${msg.keywords}」加入群 ${msg.group_id} 禁用黑名单，并删除学习库中与之关联的上下文和回复。`,
      confirmLabel: '确认加入黑名单并清理',
      danger: true,
      onConfirm: async () => {
        await api.ban({ type: 'message', id: msg.id });
        props.onToast('success', `已禁用「${msg.keywords}」`);
        await load();
        props.onDataChanged();
      },
    });
  };

  const requestDelete = (msg: ChatMessage) => {
    props.onConfirm({
      title: '删除这条群聊记录？',
      description: '仅从近期消息日志中移除此条记录，不影响已经学会的问答条目。',
      confirmLabel: '确认删除记录',
      danger: false,
      onConfirm: async () => {
        await api.deleteItem('message', msg.id);
        props.onToast('success', '已删除该条聊天记录');
        await load();
        props.onDataChanged();
      },
    });
  };

  return (
    <div class="animate-rise space-y-5">
      <div class="border-b border-rule pb-5">
        <p class="font-mono text-[11px] tracking-widest uppercase text-vermilion">
          STREAM · 近期群聊记录
        </p>
        <h1 class="mt-1 font-serif text-2xl font-semibold text-ink sm:text-3xl">
          学习语料采集流（保留 7 天）
        </h1>
        <p class="mt-1 text-xs text-ink-muted">
          包含正常发言与 @bot 闭嘴静默期间后台采集的群聊内容；管理员指令不会进入此列表。
        </p>
      </div>

      {/* Filter form */}
      <form
        onSubmit={(e) => {
          e.preventDefault();
          setPage(1);
          setFilters({ groupID: groupID().trim(), userID: userID().trim(), q: query().trim() });
        }}
        class="grid gap-2.5 border border-rule bg-ivory p-4 sm:grid-cols-12"
      >
        <select
          value={groupID()}
          onChange={(e) => setGroupID(e.currentTarget.value)}
          class="border border-rule-strong bg-paper/45 px-3 py-2 text-sm text-ink focus:border-vermilion focus:bg-ivory focus:outline-none sm:col-span-3"
        >
          <option value="">全部群聊</option>
          <For each={props.groups}>
            {(g) => <option value={g.id}>{g.name ? `${g.name} (${g.id})` : g.id}</option>}
          </For>
        </select>
        <input
          type="text"
          value={userID()}
          onInput={(e) => setUserID(e.currentTarget.value)}
          placeholder="发送者 QQ 号"
          class="border border-rule-strong bg-paper/45 px-3 py-2 font-mono text-sm text-ink placeholder:font-sans placeholder:text-ink-faint focus:border-vermilion focus:bg-ivory focus:outline-none sm:col-span-3"
        />
        <div class="relative sm:col-span-4">
          <Search class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-ink-faint" />
          <input
            type="text"
            value={query()}
            onInput={(e) => setQuery(e.currentTarget.value)}
            placeholder="搜索消息正文或表情包 ID…"
            class="w-full border border-rule-strong bg-paper/45 py-2 pr-3 pl-9 text-sm text-ink placeholder:text-ink-faint focus:border-vermilion focus:bg-ivory focus:outline-none"
          />
        </div>
        <button
          type="submit"
          class="bg-ink px-4 py-2 text-xs font-medium text-ivory transition-colors hover:bg-ink/85 sm:col-span-2"
        >
          筛选记录
        </button>
      </form>

      {/* Log table */}
      <div class="overflow-x-auto border border-rule bg-ivory">
        <Show
          when={!loading() || items().length > 0}
          fallback={<div class="p-10 text-center text-sm text-ink-muted">正在加载聊天记录…</div>}
        >
          <Show
            when={items().length > 0}
            fallback={<div class="p-12 text-center text-sm text-ink-muted">没有匹配的群聊记录。</div>}
          >
            <table class="w-full min-w-[760px] border-collapse text-left text-sm">
              <thead>
                <tr class="border-b border-rule bg-paper/70 font-mono text-[11px] uppercase tracking-wider text-ink-muted">
                  <th class="px-4 py-3 font-medium">记录时间</th>
                  <th class="px-4 py-3 font-medium">群号 / 发送者</th>
                  <th class="px-4 py-3 font-medium">消息内容</th>
                  <th class="px-4 py-3 font-medium">gse 提取关键词</th>
                  <th class="px-4 py-3 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-rule">
                <For each={items()}>
                  {(m) => (
                    <tr class="align-top transition-colors hover:bg-paper/45">
                      <td class="whitespace-nowrap px-4 py-3.5 font-mono text-xs text-ink-muted tabular-nums">
                        {formatTime(m.timestamp)}
                      </td>
                      <td class="whitespace-nowrap px-4 py-3.5 font-mono text-xs">
                        <div class="font-medium text-ink">群 {m.group_id}</div>
                        <div class="mt-0.5 text-ink-faint">QQ {m.user_id}</div>
                      </td>
                      <td class="max-w-md px-4 py-3.5 text-sm text-ink">
                        <RichText text={m.canonical} onPreviewMeme={props.onPreviewMeme} />
                      </td>
                      <td class="px-4 py-3.5 text-xs text-ink-muted">
                        <RichText text={m.keywords} onPreviewMeme={props.onPreviewMeme} compact />
                      </td>
                      <td class="whitespace-nowrap px-4 py-3.5 text-right">
                        <div class="inline-flex items-center gap-1.5">
                          <button
                            type="button"
                            onClick={() => requestBan(m)}
                            class="inline-flex items-center gap-1 border border-vermilion/35 bg-vermilion-soft px-2.5 py-1 text-xs font-medium text-vermilion transition-colors hover:bg-vermilion hover:text-ivory"
                          >
                            <ShieldBan class="h-3.5 w-3.5" />
                            禁用语录
                          </button>
                          <button
                            type="button"
                            onClick={() => requestDelete(m)}
                            class="inline-flex items-center gap-1 border border-rule-strong bg-ivory px-2.5 py-1 text-xs text-ink-muted transition-colors hover:bg-sand hover:text-ink"
                          >
                            <Trash2 class="h-3.5 w-3.5" />
                            删除
                          </button>
                        </div>
                      </td>
                    </tr>
                  )}
                </For>
              </tbody>
            </table>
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
