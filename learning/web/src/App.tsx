import { For, Match, Show, Switch, createSignal, onMount } from 'solid-js';
import {
  BookOpen,
  LayoutDashboard,
  LogOut,
  Menu,
  MessageSquareText,
  ShieldBan,
  SlidersHorizontal,
  Users,
  X,
} from 'lucide-solid';
import { api, setUnauthorizedHandler } from './api';
import { ConfirmDialog, type ConfirmOptions } from './components/ConfirmDialog';
import { Lightbox } from './components/Lightbox';
import { ToastStack, type ToastItem } from './components/Toast';
import { AnswersPage } from './pages/AnswersPage';
import { BlacklistPage } from './pages/BlacklistPage';
import { GlobalConfigPage } from './pages/GlobalConfigPage';
import { GroupConfigPage } from './pages/GroupConfigPage';
import { LoginPage } from './pages/LoginPage';
import { MessagesPage } from './pages/MessagesPage';
import { OverviewPage } from './pages/OverviewPage';
import type { GlobalConfig, NavTab, OverviewResponse } from './types';

const NAV_ITEMS: { id: NavTab; label: string; group: string; icon: typeof LayoutDashboard }[] = [
  { id: 'overview', label: '运行概览', group: '语料工作台', icon: LayoutDashboard },
  { id: 'answers', label: '已学语录', group: '语料工作台', icon: BookOpen },
  { id: 'messages', label: '群聊记录', group: '语料工作台', icon: MessageSquareText },
  { id: 'group', label: '分群策略', group: '规则与治理', icon: Users },
  { id: 'global', label: '全局与词典', group: '规则与治理', icon: SlidersHorizontal },
  { id: 'blacklist', label: '禁用黑名单', group: '规则与治理', icon: ShieldBan },
];

export function App() {
  const [authState, setAuthState] = createSignal<'checking' | 'guest' | 'authed'>('checking');
  const [username, setUsername] = createSignal('');
  const [tab, setTab] = createSignal<NavTab>('overview');
  const [focusGroupID, setFocusGroupID] = createSignal('');
  const [mobileMenuOpen, setMobileMenuOpen] = createSignal(false);

  const [overview, setOverview] = createSignal<OverviewResponse | null>(null);
  const [overviewLoading, setOverviewLoading] = createSignal(false);

  const [previewMeme, setPreviewMeme] = createSignal<string | null>(null);
  const [confirmOpts, setConfirmOpts] = createSignal<ConfirmOptions | null>(null);
  const [confirmBusy, setConfirmBusy] = createSignal(false);
  const [toasts, setToasts] = createSignal<ToastItem[]>([]);
  let toastSeq = 0;

  const pushToast = (kind: 'success' | 'error', message: string) => {
    const id = ++toastSeq;
    setToasts((prev) => [...prev, { id, kind, message }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((t) => t.id !== id));
    }, 3200);
  };

  const loadOverview = async () => {
    setOverviewLoading(true);
    try {
      const data = await api.overview();
      setOverview(data);
    } catch (err) {
      if (authState() === 'authed') {
        pushToast('error', err instanceof Error ? err.message : '加载概览失败');
      }
    } finally {
      setOverviewLoading(false);
    }
  };

  onMount(async () => {
    setUnauthorizedHandler(() => {
      setAuthState('guest');
      setOverview(null);
    });
    try {
      const me = await api.me();
      setUsername(me.username);
      setAuthState('authed');
      await loadOverview();
    } catch {
      setAuthState('guest');
    }
  });

  const navigate = (next: NavTab, groupID?: string) => {
    setFocusGroupID(groupID ?? '');
    setTab(next);
    setMobileMenuOpen(false);
  };

  const executeConfirm = async () => {
    const opts = confirmOpts();
    if (!opts) return;
    setConfirmBusy(true);
    try {
      await opts.onConfirm();
      setConfirmOpts(null);
    } catch (err) {
      pushToast('error', err instanceof Error ? err.message : '操作失败');
    } finally {
      setConfirmBusy(false);
    }
  };

  const handleLogout = async () => {
    await api.logout();
    setAuthState('guest');
    setOverview(null);
    pushToast('success', '已退出登录');
  };

  const renderNav = () => (
    <div class="flex h-full flex-col justify-between">
      <div>
        {/* Brand Masthead */}
        <div class="border-b border-rule px-5 py-5">
          <div class="flex items-center justify-between">
            <div>
              <div class="font-serif text-xl font-bold tracking-tight text-ink">BENDAN</div>
              <div class="font-mono text-[10px] tracking-widest uppercase text-ink-faint">
                语料学习控制台
              </div>
            </div>
            <button
              type="button"
              aria-label="关闭导航"
              onClick={() => setMobileMenuOpen(false)}
              class="p-1 text-ink-muted hover:text-ink lg:hidden"
            >
              <X class="h-5 w-5" />
            </button>
          </div>
          <div class="mt-3.5 flex items-center gap-2 border border-rule bg-paper px-2.5 py-1.5 text-xs">
            <span
              class={`h-2 w-2 rounded-full ${
                overview()?.connected ? 'bg-moss' : 'bg-vermilion'
              }`}
            />
            <span class="font-medium text-ink">
              {overview()?.connected ? 'OneBot 已连接' : 'OneBot 未连接'}
            </span>
          </div>
        </div>

        {/* Grouped Navigation */}
        <nav class="space-y-5 px-3 py-5">
          <For each={['语料工作台', '规则与治理']}>
            {(section) => (
              <div>
                <div class="mb-1.5 px-2.5 font-mono text-[10px] font-semibold tracking-widest uppercase text-ink-faint">
                  {section}
                </div>
                <div class="space-y-0.5">
                  <For each={NAV_ITEMS.filter((i) => i.group === section)}>
                    {(item) => {
                      const Icon = item.icon;
                      const active = () => tab() === item.id;
                      return (
                        <button
                          type="button"
                          onClick={() => navigate(item.id)}
                          class={`flex w-full items-center gap-2.5 px-2.5 py-2 text-sm transition-colors ${
                            active()
                              ? 'border-l-2 border-vermilion bg-sand/70 font-semibold text-ink'
                              : 'border-l-2 border-transparent text-ink-muted hover:bg-paper hover:text-ink'
                          }`}
                        >
                          <Icon
                            class={`h-4 w-4 shrink-0 ${
                              active() ? 'text-vermilion' : 'text-ink-faint'
                            }`}
                          />
                          <span>{item.label}</span>
                        </button>
                      );
                    }}
                  </For>
                </div>
              </div>
            )}
          </For>
        </nav>
      </div>

      {/* Rail footer */}
      <div class="border-t border-rule bg-paper/55 px-4 py-3.5">
        <div class="flex items-center justify-between gap-2">
          <div class="min-w-0">
            <div class="truncate text-xs font-semibold text-ink">{username() || 'admin'}</div>
            <div class="font-mono text-[10px] text-ink-faint">已认证会话</div>
          </div>
          <button
            type="button"
            onClick={handleLogout}
            class="inline-flex items-center gap-1 border border-rule-strong bg-ivory px-2.5 py-1.5 text-xs text-ink-muted transition-colors hover:border-ink hover:text-ink"
          >
            <LogOut class="h-3.5 w-3.5" />
            退出
          </button>
        </div>
      </div>
    </div>
  );

  return (
    <>
      <Switch>
        <Match when={authState() === 'checking'}>
          <div class="paper-grid flex min-h-screen items-center justify-center font-mono text-xs text-ink-muted">
            正在检查会话状态…
          </div>
        </Match>

        <Match when={authState() === 'guest'}>
          <LoginPage
            onLoggedIn={async (u) => {
              setUsername(u);
              setAuthState('authed');
              await loadOverview();
              pushToast('success', '登录成功，欢迎回来');
            }}
          />
        </Match>

        <Match when={authState() === 'authed'}>
          <div class="min-h-screen bg-paper text-ink lg:flex">
            {/* Desktop fixed left rail */}
            <aside class="hidden w-60 shrink-0 border-r border-rule bg-ivory lg:sticky lg:top-0 lg:block lg:h-screen">
              {renderNav()}
            </aside>

            {/* Mobile top header */}
            <header class="sticky top-0 z-30 flex items-center justify-between border-b border-rule bg-ivory px-4 py-3 lg:hidden">
              <div class="flex items-center gap-2.5">
                <button
                  type="button"
                  aria-label="打开导航菜单"
                  onClick={() => setMobileMenuOpen(true)}
                  class="border border-rule bg-paper p-1.5 text-ink"
                >
                  <Menu class="h-4 w-4" />
                </button>
                <span class="font-serif text-base font-bold text-ink">BENDAN 语料台</span>
              </div>
              <span
                class={`px-2 py-0.5 font-mono text-[11px] ${
                  overview()?.connected
                    ? 'bg-moss-soft text-moss'
                    : 'bg-vermilion-soft text-vermilion'
                }`}
              >
                {overview()?.connected ? '已连接' : '未连接'}
              </span>
            </header>

            {/* Mobile drawer */}
            <Show when={mobileMenuOpen()}>
              <div
                class="fixed inset-0 z-40 bg-ink/45 lg:hidden"
                onClick={() => setMobileMenuOpen(false)}
              >
                <aside
                  class="h-full w-64 border-r border-rule bg-ivory shadow-xl"
                  onClick={(e) => e.stopPropagation()}
                >
                  {renderNav()}
                </aside>
              </div>
            </Show>

            {/* Main content canvas */}
            <main class="min-w-0 flex-1 px-4 py-6 sm:px-8 sm:py-8 lg:px-10">
              <div class="mx-auto max-w-6xl">
                <Switch>
                  <Match when={tab() === 'overview'}>
                    <OverviewPage
                      overview={overview()}
                      loading={overviewLoading()}
                      onRefresh={loadOverview}
                      onNavigate={navigate}
                    />
                  </Match>
                  <Match when={tab() === 'answers'}>
                    <AnswersPage
                      groups={overview()?.groups ?? []}
                      learnMaxCount={overview()?.global_config?.learn_max_count ?? 6}
                      initialGroupID={focusGroupID()}
                      onPreviewMeme={setPreviewMeme}
                      onConfirm={setConfirmOpts}
                      onToast={pushToast}
                      onDataChanged={loadOverview}
                    />
                  </Match>
                  <Match when={tab() === 'messages'}>
                    <MessagesPage
                      groups={overview()?.groups ?? []}
                      initialGroupID={focusGroupID()}
                      onPreviewMeme={setPreviewMeme}
                      onConfirm={setConfirmOpts}
                      onToast={pushToast}
                      onDataChanged={loadOverview}
                    />
                  </Match>
                  <Match when={tab() === 'group'}>
                    <GroupConfigPage
                      groups={overview()?.groups ?? []}
                      initialGroupID={focusGroupID()}
                      onToast={pushToast}
                    />
                  </Match>
                  <Match when={tab() === 'global'}>
                    <GlobalConfigPage
                      initial={overview()?.global_config ?? null}
                      onSaved={(next: GlobalConfig) =>
                        setOverview((prev) => (prev ? { ...prev, global_config: next } : prev))
                      }
                      onToast={pushToast}
                    />
                  </Match>
                  <Match when={tab() === 'blacklist'}>
                    <BlacklistPage
                      onPreviewMeme={setPreviewMeme}
                      onConfirm={setConfirmOpts}
                      onToast={pushToast}
                      onDataChanged={loadOverview}
                    />
                  </Match>
                </Switch>
              </div>
            </main>
          </div>
        </Match>
      </Switch>

      <ConfirmDialog
        options={confirmOpts()}
        busy={confirmBusy()}
        onClose={() => setConfirmOpts(null)}
        onExecute={executeConfirm}
      />
      <Lightbox mediaID={previewMeme()} onClose={() => setPreviewMeme(null)} />
      <ToastStack
        items={toasts()}
        onDismiss={(id) => setToasts((prev) => prev.filter((t) => t.id !== id))}
      />
    </>
  );
}
