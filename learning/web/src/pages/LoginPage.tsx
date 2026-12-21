import { Show, createSignal } from 'solid-js';
import { ArrowRight, Eye, EyeOff, Lock, User } from 'lucide-solid';
import { api } from '../api';

export function LoginPage(props: { onLoggedIn: (username: string) => void }) {
  const [username, setUsername] = createSignal('admin');
  const [password, setPassword] = createSignal('');
  const [showPass, setShowPass] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [error, setError] = createSignal('');

  const handleSubmit = async (e: Event) => {
    e.preventDefault();
    setError('');
    setLoading(true);
    try {
      const res = await api.login(username().trim(), password());
      props.onLoggedIn(res.username);
    } catch (err) {
      setError(err instanceof Error ? err.message : '登录失败，请重试');
    } finally {
      setLoading(false);
    }
  };

  return (
    <div class="paper-grid flex min-h-screen items-center justify-center p-4 sm:p-8">
      <div class="animate-rise grid w-full max-w-4xl overflow-hidden border border-ink/20 bg-ivory shadow-[0_24px_64px_-24px_rgba(23,22,20,0.28)] md:grid-cols-12">
        {/* Left editorial specimen panel */}
        <div class="relative flex flex-col justify-between bg-ink p-8 text-ivory md:col-span-5 md:p-10">
          <div>
            <div class="inline-flex items-center gap-2 border border-ivory/20 px-2.5 py-1 font-mono text-[11px] tracking-widest uppercase text-ivory/75">
              <span class="h-1.5 w-1.5 rounded-full bg-vermilion" />
              BENDAN CONSOLE
            </div>
            <h1 class="mt-6 font-serif text-3xl font-semibold tracking-tight text-ivory">
              语料学习控制台
            </h1>
            <p class="mt-3 text-sm leading-relaxed text-ivory/70">
              集中管理 Bendan 的群聊语料库、分群学习阈值、本地表情包缓存与禁用黑名单。
            </p>
          </div>

          <div class="mt-10 space-y-3 border-t border-ivory/15 pt-6 text-xs text-ivory/65">
            <div class="flex items-start gap-2.5">
              <span class="mt-1 h-1 w-3 shrink-0 bg-vermilion" />
              <span>纯 Go gse 中文分词 + PostgreSQL 持久化，与主链路隔离。</span>
            </div>
            <div class="flex items-start gap-2.5">
              <span class="mt-1 h-1 w-3 shrink-0 bg-vermilion" />
              <span>自定义表情包本地 SHA-256 去重缓存，回发不受图床过期影响。</span>
            </div>
            <div class="flex items-start gap-2.5">
              <span class="mt-1 h-1 w-3 shrink-0 bg-vermilion" />
              <span>群内被 @bot 闭嘴静默时，后台仍持续观察并沉淀语料。</span>
            </div>
          </div>
        </div>

        {/* Right login form */}
        <div class="flex flex-col justify-center p-8 md:col-span-7 md:p-12">
          <div class="mb-7">
            <p class="font-mono text-xs tracking-wider uppercase text-vermilion">
              ADMIN AUTHENTICATION
            </p>
            <h2 class="mt-1.5 text-xl font-semibold text-ink">管理员身份验证</h2>
            <p class="mt-1 text-xs text-ink-muted">
              凭据由环境变量 LEARNING_WEB_USERNAME / LEARNING_WEB_PASSWORD 配置。
            </p>
          </div>

          <form onSubmit={handleSubmit} class="space-y-4">
            <div class="space-y-1.5">
              <label for="login-user" class="block text-xs font-medium text-ink">
                管理员用户名
              </label>
              <div class="relative">
                <User class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-ink-faint" />
                <input
                  id="login-user"
                  type="text"
                  required
                  autocomplete="username"
                  value={username()}
                  onInput={(e) => setUsername(e.currentTarget.value)}
                  class="w-full border border-rule-strong bg-paper/45 py-2.5 pr-3 pl-9 text-sm text-ink focus:border-vermilion focus:bg-ivory focus:outline-none"
                />
              </div>
            </div>

            <div class="space-y-1.5">
              <label for="login-pass" class="block text-xs font-medium text-ink">
                管理员密码
              </label>
              <div class="relative">
                <Lock class="pointer-events-none absolute top-1/2 left-3 h-4 w-4 -translate-y-1/2 text-ink-faint" />
                <input
                  id="login-pass"
                  type={showPass() ? 'text' : 'password'}
                  required
                  autocomplete="current-password"
                  value={password()}
                  onInput={(e) => setPassword(e.currentTarget.value)}
                  placeholder="请输入后台登录密码"
                  class="w-full border border-rule-strong bg-paper/45 py-2.5 pr-10 pl-9 text-sm text-ink placeholder:text-ink-faint focus:border-vermilion focus:bg-ivory focus:outline-none"
                />
                <button
                  type="button"
                  aria-label={showPass() ? '隐藏密码' : '显示密码'}
                  onClick={() => setShowPass(!showPass())}
                  class="absolute top-1/2 right-2.5 -translate-y-1/2 p-1 text-ink-faint transition-colors hover:text-ink"
                >
                  {showPass() ? <EyeOff class="h-4 w-4" /> : <Eye class="h-4 w-4" />}
                </button>
              </div>
            </div>

            <Show when={error()}>
              <div class="border border-vermilion/40 bg-vermilion-soft px-3.5 py-2.5 text-xs font-medium text-vermilion">
                {error()}
              </div>
            </Show>

            <button
              type="submit"
              disabled={loading()}
              class="mt-2 inline-flex w-full items-center justify-center gap-2 bg-vermilion px-4 py-2.5 text-sm font-semibold text-ivory transition-colors hover:bg-vermilion-dark disabled:opacity-60"
            >
              <span>{loading() ? '正在验证并进入后台…' : '登录管理后台'}</span>
              <ArrowRight class="h-4 w-4" />
            </button>
          </form>
        </div>
      </div>
    </div>
  );
}
