import { Show, createEffect, createMemo, createSignal } from 'solid-js';
import { RotateCcw, Save } from 'lucide-solid';
import { api } from '../api';
import { Switch } from '../components/Switch';
import { TagInput } from '../components/TagInput';
import type { GlobalConfig } from '../types';

export function GlobalConfigPage(props: {
  initial: GlobalConfig | null;
  onSaved: (next: GlobalConfig) => void;
  onToast: (kind: 'success' | 'error', msg: string) => void;
}) {
  const [cfg, setCfg] = createSignal<GlobalConfig | null>(props.initial);
  const [snapshot, setSnapshot] = createSignal(props.initial ? JSON.stringify(props.initial) : '');
  const [saving, setSaving] = createSignal(false);

  createEffect(() => {
    if (props.initial && !cfg()) {
      setCfg(props.initial);
      setSnapshot(JSON.stringify(props.initial));
    }
  });

  const reload = async () => {
    try {
      const fresh = await api.getGlobalConfig();
      setCfg(fresh);
      setSnapshot(JSON.stringify(fresh));
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '读取全局配置失败');
    }
  };

  const patch = (partial: Partial<GlobalConfig>) => {
    setCfg((prev) => (prev ? { ...prev, ...partial } : prev));
  };

  const isDirty = createMemo(() => {
    const c = cfg();
    return c !== null && JSON.stringify(c) !== snapshot();
  });

  const handleSave = async (e: Event) => {
    e.preventDefault();
    const current = cfg();
    if (!current) return;
    setSaving(true);
    try {
      const res = await api.saveGlobalConfig(current);
      setCfg(res.config);
      setSnapshot(JSON.stringify(res.config));
      props.onSaved(res.config);
      props.onToast('success', '全局规则与自定义词典已写入数据库并热生效');
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '保存全局配置失败');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div class="animate-rise space-y-5">
      <div class="border-b border-rule pb-5">
        <p class="font-mono text-[11px] tracking-widest uppercase text-vermilion">
          GLOBAL · 全局规则与分词词典
        </p>
        <h1 class="mt-1 font-serif text-2xl font-semibold text-ink sm:text-3xl">
          全局学习参数与 gse 词典
        </h1>
      </div>

      <Show
        when={cfg()}
        fallback={<div class="border border-rule bg-ivory p-10 text-center text-sm text-ink-muted">正在加载全局规则…</div>}
      >
        {(current) => (
          <form onSubmit={handleSave} class="max-w-4xl space-y-6">
            <Switch
              checked={current().total_enable}
              onChange={(total_enable) => patch({ total_enable })}
              label="启用群聊学习总开关"
              description="关闭后所有群都将停止记录学习语料、自动回复和冷场暖场发言（不影响原有 //actions、问答和指令功能）。"
            />

            <section class="grid gap-5 border border-rule bg-ivory p-5 sm:grid-cols-3">
              <div class="space-y-2">
                <div class="flex items-center justify-between text-sm">
                  <label class="font-medium text-ink">单句关键词数</label>
                  <span class="font-mono font-semibold text-vermilion tabular-nums">
                    {current().keywords_size} 个
                  </span>
                </div>
                <input
                  type="range"
                  min="1"
                  max="10"
                  value={current().keywords_size}
                  onInput={(e) => patch({ keywords_size: Number(e.currentTarget.value) })}
                  class="editorial-range w-full"
                />
                <p class="text-xs text-ink-muted">gse TF-IDF 抽词上限，抽词少于 2 个时按整句匹配（默认 3）。</p>
              </div>

              <div class="space-y-2">
                <div class="flex items-center justify-between text-sm">
                  <label class="font-medium text-ink">跨群共享阈值</label>
                  <span class="font-mono font-semibold text-vermilion tabular-nums">
                    {current().cross_group_threshold} 群
                  </span>
                </div>
                <input
                  type="range"
                  min="1"
                  max="10"
                  value={current().cross_group_threshold}
                  onInput={(e) => patch({ cross_group_threshold: Number(e.currentTarget.value) })}
                  class="editorial-range w-full"
                />
                <p class="text-xs text-ink-muted">至少在 N 个不同群都学到过的回复才允许跨群共享（默认 3）。</p>
              </div>

              <div class="space-y-2">
                <div class="flex items-center justify-between text-sm">
                  <label class="font-medium text-ink">最高学习次数</label>
                  <span class="font-mono font-semibold text-vermilion tabular-nums">
                    {current().learn_max_count} 次
                  </span>
                </div>
                <input
                  type="range"
                  min="1"
                  max="20"
                  value={current().learn_max_count}
                  onInput={(e) => patch({ learn_max_count: Number(e.currentTarget.value) })}
                  class="editorial-range w-full"
                />
                <p class="text-xs text-ink-muted">防止单一热梗权重无限膨胀；调低时会立即裁剪历史计数（默认 6）。</p>
              </div>
            </section>

            <section class="space-y-5 border border-rule bg-ivory p-5">
              <TagInput
                label="gse 自定义中文分词词典"
                hint="填入群聊专有黑话、游戏缩写或人名，保存后立即热重载分词器。"
                placeholder="例如：三角洲行动、玛卡巴卡（支持回车或多行粘贴）"
                values={current().dictionary || []}
                onChange={(dictionary) => patch({ dictionary })}
              />
              <TagInput
                label="全局屏蔽词"
                hint="任何群包含这些词的消息都会被学习模块跳过，且不会作为回复发出。"
                placeholder="输入全局屏蔽词后按回车"
                values={current().ban_words || []}
                onChange={(ban_words) => patch({ ban_words })}
              />
              <TagInput
                label="全局屏蔽用户 QQ"
                hint="这些用户在所有群中的消息都不参与学习和复读。"
                placeholder="输入 QQ 号后按回车"
                mono
                values={current().ban_users || []}
                onChange={(ban_users) => patch({ ban_users })}
              />
            </section>

            <div class="sticky bottom-4 flex flex-wrap items-center justify-between gap-3 border border-ink/20 bg-ivory/95 px-5 py-3.5 shadow-lg backdrop-blur-xs">
              <span class="text-xs text-ink-muted">
                {isDirty() ? '当前有未写入数据库的全局修改' : '全局规则已与数据库同步'}
              </span>
              <div class="flex items-center gap-2">
                <Show when={isDirty()}>
                  <button
                    type="button"
                    onClick={reload}
                    class="inline-flex items-center gap-1.5 border border-rule-strong bg-ivory px-3 py-2 text-xs font-medium text-ink hover:bg-sand"
                  >
                    <RotateCcw class="h-3.5 w-3.5" />
                    放弃未保存修改
                  </button>
                </Show>
                <button
                  type="submit"
                  disabled={saving()}
                  class="inline-flex items-center gap-1.5 bg-vermilion px-4 py-2 text-xs font-semibold text-ivory transition-colors hover:bg-vermilion-dark disabled:opacity-50"
                >
                  <Save class="h-3.5 w-3.5" />
                  {saving() ? '正在写入数据库…' : '保存全局规则并立即生效'}
                </button>
              </div>
            </div>
          </form>
        )}
      </Show>
    </div>
  );
}
