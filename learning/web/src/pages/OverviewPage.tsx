import { For, Show } from 'solid-js';
import {
  ArrowUpRight,
  BookOpen,
  Image as ImageIcon,
  MessageSquare,
  RefreshCw,
  ShieldBan,
  SlidersHorizontal,
  Terminal,
} from 'lucide-solid';
import type { NavTab, OverviewResponse } from '../types';

export function OverviewPage(props: {
  overview: OverviewResponse | null;
  loading: boolean;
  onRefresh: () => void;
  onNavigate: (tab: NavTab, groupID?: string) => void;
}) {
  const stats = () => props.overview?.stats;
  const gcfg = () => props.overview?.global_config;

  return (
    <div class="animate-rise space-y-6">
      {/* Editorial page header */}
      <div class="flex flex-wrap items-end justify-between gap-4 border-b border-rule pb-5">
        <div>
          <p class="font-mono text-[11px] tracking-widest uppercase text-vermilion">
            OVERVIEW · 运行概览
          </p>
          <h1 class="mt-1 font-serif text-2xl font-semibold text-ink sm:text-3xl">
            群聊学习运行状态
          </h1>
        </div>
        <div class="flex items-center gap-2">
          <button
            type="button"
            onClick={props.onRefresh}
            disabled={props.loading}
            class="inline-flex items-center gap-1.5 border border-rule-strong bg-ivory px-3.5 py-2 text-xs font-medium text-ink transition-colors hover:bg-sand disabled:opacity-50"
          >
            <RefreshCw class={`h-3.5 w-3.5 ${props.loading ? 'animate-spin' : ''}`} />
            刷新实时数据
          </button>
          <button
            type="button"
            onClick={() => props.onNavigate('answers')}
            class="inline-flex items-center gap-1.5 bg-ink px-3.5 py-2 text-xs font-medium text-ivory transition-colors hover:bg-ink/85"
          >
            <BookOpen class="h-3.5 w-3.5" />
            浏览已学语录
          </button>
        </div>
      </div>

      {/* Asymmetric KPI Ledger */}
      <div class="grid gap-px border border-rule bg-rule lg:grid-cols-12">
        {/* Hero featured metric */}
        <div class="flex flex-col justify-between bg-ivory p-6 lg:col-span-5">
          <div class="flex items-center justify-between">
            <span class="font-mono text-xs uppercase tracking-wider text-ink-muted">
              已学回复条目
            </span>
            <span
              class={`px-2 py-0.5 font-mono text-[11px] font-medium ${
                gcfg()?.total_enable
                  ? 'bg-moss-soft text-moss'
                  : 'bg-vermilion-soft text-vermilion'
              }`}
            >
              {gcfg()?.total_enable ? '全局学习运行中' : '全局学习已暂停'}
            </span>
          </div>
          <div class="my-5 flex items-baseline gap-3">
            <span class="font-serif text-5xl font-semibold tracking-tight text-ink tabular-nums">
              {stats()?.answers ?? '—'}
            </span>
            <span class="text-xs text-ink-muted">
              关联 {stats()?.contexts ?? 0} 个触发上文
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-rule pt-3 text-xs text-ink-muted">
            <span>最高累计次数：<strong class="font-mono text-ink">{gcfg()?.learn_max_count ?? '-'}</strong></span>
            <span>跨群共享阈值：<strong class="font-mono text-ink">{gcfg()?.cross_group_threshold ?? '-'}</strong> 群</span>
            <span>抽词数：<strong class="font-mono text-ink">{gcfg()?.keywords_size ?? '-'}</strong></span>
          </div>
        </div>

        {/* 2x2 secondary metrics */}
        <div class="grid grid-cols-2 gap-px bg-rule lg:col-span-7">
          <button
            type="button"
            onClick={() => props.onNavigate('messages')}
            class="group flex flex-col justify-between bg-ivory p-5 text-left transition-colors hover:bg-paper"
          >
            <div class="flex items-center justify-between text-ink-muted">
              <span class="text-xs font-medium">近 7 天群聊记录</span>
              <MessageSquare class="h-4 w-4 text-ink-faint group-hover:text-vermilion" />
            </div>
            <div class="mt-4 font-serif text-3xl font-semibold text-ink tabular-nums">
              {stats()?.messages ?? '—'}
            </div>
            <div class="mt-2 text-[11px] text-ink-faint">每小时自动清理 7 天前旧记录</div>
          </button>

          <button
            type="button"
            onClick={() => props.onNavigate('answers')}
            class="group flex flex-col justify-between bg-ivory p-5 text-left transition-colors hover:bg-paper"
          >
            <div class="flex items-center justify-between text-ink-muted">
              <span class="text-xs font-medium">本地缓存表情包</span>
              <ImageIcon class="h-4 w-4 text-ink-faint group-hover:text-vermilion" />
            </div>
            <div class="mt-4 font-serif text-3xl font-semibold text-ink tabular-nums">
              {stats()?.cached_media ?? '—'}
            </div>
            <div class="mt-2 text-[11px] text-ink-faint">SHA-256 去重，base64 回发防过期</div>
          </button>

          <button
            type="button"
            onClick={() => props.onNavigate('blacklist')}
            class="group flex flex-col justify-between bg-ivory p-5 text-left transition-colors hover:bg-paper"
          >
            <div class="flex items-center justify-between text-ink-muted">
              <span class="text-xs font-medium">黑名单禁用词</span>
              <ShieldBan class="h-4 w-4 text-ink-faint group-hover:text-vermilion" />
            </div>
            <div class="mt-4 font-serif text-3xl font-semibold text-ink tabular-nums">
              {stats()?.blacklist ?? '—'}
            </div>
            <div class="mt-2 text-[11px] text-ink-faint">≥2 个群禁用会自动升级全局禁用</div>
          </button>

          <button
            type="button"
            onClick={() => props.onNavigate('global')}
            class="group flex flex-col justify-between bg-ivory p-5 text-left transition-colors hover:bg-paper"
          >
            <div class="flex items-center justify-between text-ink-muted">
              <span class="text-xs font-medium">自定义分词词条</span>
              <SlidersHorizontal class="h-4 w-4 text-ink-faint group-hover:text-vermilion" />
            </div>
            <div class="mt-4 font-serif text-3xl font-semibold text-ink tabular-nums">
              {gcfg()?.dictionary?.length ?? 0}
            </div>
            <div class="mt-2 text-[11px] text-ink-faint">gse 纯 Go 分词，支持热更新</div>
          </button>
        </div>
      </div>

      {/* Bottom asymmetric workbench: Group directory + Command cheat sheet */}
      <div class="grid gap-6 lg:grid-cols-12">
        <div class="border border-rule bg-ivory lg:col-span-7">
          <div class="flex items-center justify-between border-b border-rule px-5 py-3.5">
            <h2 class="text-sm font-semibold text-ink">已识别群聊（点击直达分群配置或语录）</h2>
            <span class="font-mono text-xs text-ink-faint tabular-nums">
              {props.overview?.groups?.length ?? 0} 个群
            </span>
          </div>

          <Show
            when={(props.overview?.groups?.length ?? 0) > 0}
            fallback={
              <div class="p-8 text-center text-xs text-ink-muted">
                暂无已记录的群聊。接入 NapCat 并收到群消息后会自动出现在这里，也可以直接进入「分群策略」手动输入群号预设配置。
              </div>
            }
          >
            <div class="divide-y divide-rule">
              <For each={props.overview?.groups}>
                {(grp) => (
                  <div class="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 transition-colors hover:bg-paper/60">
                    <div class="min-w-0">
                      <div class="truncate text-sm font-medium text-ink">
                        {grp.name || `群聊 ${grp.id}`}
                      </div>
                      <div class="font-mono text-xs text-ink-faint">群号 {grp.id}</div>
                    </div>
                    <div class="flex flex-wrap items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => props.onNavigate('group', grp.id)}
                        class="inline-flex items-center gap-1 border border-rule-strong bg-ivory px-2.5 py-1 text-xs text-ink transition-colors hover:border-ink hover:bg-sand"
                      >
                        分群策略
                        <ArrowUpRight class="h-3 w-3" />
                      </button>
                      <button
                        type="button"
                        onClick={() => props.onNavigate('answers', grp.id)}
                        class="border border-rule bg-paper px-2.5 py-1 text-xs text-ink-muted transition-colors hover:border-rule-strong hover:text-ink"
                      >
                        看语录
                      </button>
                      <button
                        type="button"
                        onClick={() => props.onNavigate('messages', grp.id)}
                        class="border border-rule bg-paper px-2.5 py-1 text-xs text-ink-muted transition-colors hover:border-rule-strong hover:text-ink"
                      >
                        看记录
                      </button>
                    </div>
                  </div>
                )}
              </For>
            </div>
          </Show>
        </div>

        <div class="border border-rule bg-ivory lg:col-span-5">
          <div class="flex items-center gap-2 border-b border-rule px-5 py-3.5">
            <Terminal class="h-4 w-4 text-vermilion" />
            <h2 class="text-sm font-semibold text-ink">群内管理指令速查</h2>
          </div>
          <div class="divide-y divide-rule text-xs">
            <div class="px-5 py-3">
              <code class="font-mono font-semibold text-vermilion">//learn status</code>
              <p class="mt-1 text-ink-muted">查看全局与本群开关、阈值及语录统计（群管/超管）。</p>
            </div>
            <div class="px-5 py-3">
              <code class="font-mono font-semibold text-vermilion">//learn on | off</code>
              <span class="ml-2 text-ink-faint">或 @bot 开启学习 / 关闭学习</span>
              <p class="mt-1 text-ink-muted">永久开启或关闭本群学习能力与自动回复。</p>
            </div>
            <div class="px-5 py-3">
              <code class="font-mono font-semibold text-vermilion">//learn ban [关键词]</code>
              <span class="ml-2 text-ink-faint">或回复机器人 @bot 不可以 / 达咩</span>
              <p class="mt-1 text-ink-muted">尝试撤回该条机器人发言并加入黑名单，清理对应已学记录。</p>
            </div>
            <div class="px-5 py-3">
              <code class="font-mono font-semibold text-ink">@bot 闭嘴</code>
              <span class="ml-2 text-ink-faint">/ @bot 说话</span>
              <p class="mt-1 text-ink-muted">
                让机器人静默 30 分钟不发任何消息，但<strong>后台仍会继续记录群聊与学习语料</strong>。
              </p>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
