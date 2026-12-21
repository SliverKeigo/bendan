import { For, Show, createEffect, createMemo, createSignal } from 'solid-js';
import { RotateCcw, Save, Users } from 'lucide-solid';
import { api } from '../api';
import { Switch } from '../components/Switch';
import { TagInput } from '../components/TagInput';
import type { GroupConfig, GroupInfo } from '../types';

export function GroupConfigPage(props: {
  groups: GroupInfo[];
  initialGroupID: string;
  onToast: (kind: 'success' | 'error', msg: string) => void;
}) {
  const [selectedID, setSelectedID] = createSignal(
    props.initialGroupID || props.groups[0]?.id || '',
  );
  const [manualID, setManualID] = createSignal('');
  const [cfg, setCfg] = createSignal<GroupConfig | null>(null);
  const [savedSnapshot, setSavedSnapshot] = createSignal('');
  const [weightsText, setWeightsText] = createSignal('10,30,60');
  const [loading, setLoading] = createSignal(false);
  const [saving, setSaving] = createSignal(false);

  createEffect(() => {
    if (props.initialGroupID) {
      setSelectedID(props.initialGroupID);
    } else if (!selectedID() && props.groups.length > 0) {
      setSelectedID(props.groups[0].id);
    }
  });

  const loadGroup = async (gid: string) => {
    if (!gid) return;
    setLoading(true);
    try {
      const data = await api.getGroupConfig(gid);
      setCfg(data);
      setWeightsText((data.answer_threshold_weights || [10, 30, 60]).join(','));
      setSavedSnapshot(JSON.stringify(data));
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '读取分群配置失败');
    } finally {
      setLoading(false);
    }
  };

  createEffect(() => {
    const gid = selectedID();
    if (gid) loadGroup(gid);
  });

  const patch = (partial: Partial<GroupConfig>) => {
    setCfg((prev) => (prev ? { ...prev, ...partial } : prev));
  };

  const isDirty = createMemo(() => {
    const c = cfg();
    if (!c) return false;
    return JSON.stringify(c) !== savedSnapshot();
  });

  const handleSave = async (e: Event) => {
    e.preventDefault();
    const current = cfg();
    if (!current) return;

    const weights = weightsText()
      .split(/[,，\s]+/)
      .map((s) => Number(s.trim()))
      .filter((n) => Number.isInteger(n) && n > 0);
    if (weights.length === 0) {
      props.onToast('error', '阈值抽样权重至少需要一个正整数（如 10,30,60）');
      return;
    }

    const payload: GroupConfig = { ...current, answer_threshold_weights: weights };
    setSaving(true);
    try {
      const res = await api.saveGroupConfig(payload);
      setCfg(res.config);
      setWeightsText((res.config.answer_threshold_weights || []).join(','));
      setSavedSnapshot(JSON.stringify(res.config));
      props.onToast('success', `群 ${res.config.group_id} 策略已写入数据库并立即生效`);
    } catch (err) {
      props.onToast('error', err instanceof Error ? err.message : '保存分群配置失败');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div class="animate-rise space-y-5">
      <div class="border-b border-rule pb-5">
        <p class="font-mono text-[11px] tracking-widest uppercase text-vermilion">
          POLICY · 分群策略配置
        </p>
        <h1 class="mt-1 font-serif text-2xl font-semibold text-ink sm:text-3xl">
          按群定制学习、复读与暖场节奏
        </h1>
      </div>

      <div class="grid gap-6 lg:grid-cols-12">
        {/* Left group rail */}
        <aside class="space-y-3 lg:col-span-4">
          <div class="border border-rule bg-ivory">
            <div class="flex items-center gap-2 border-b border-rule px-4 py-3 text-xs font-semibold text-ink">
              <Users class="h-3.5 w-3.5 text-vermilion" />
              选择目标群聊
            </div>
            <div class="divide-y divide-rule">
              <For each={props.groups}>
                {(g) => (
                  <button
                    type="button"
                    onClick={() => setSelectedID(g.id)}
                    class={`flex w-full items-center justify-between px-4 py-3 text-left transition-colors ${
                      selectedID() === g.id
                        ? 'border-l-3 border-l-vermilion bg-paper font-semibold text-ink'
                        : 'text-ink-muted hover:bg-paper/60 hover:text-ink'
                    }`}
                  >
                    <div class="min-w-0">
                      <div class="truncate text-sm">{g.name || `群聊 ${g.id}`}</div>
                      <div class="font-mono text-[11px] text-ink-faint">{g.id}</div>
                    </div>
                  </button>
                )}
              </For>
            </div>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                const id = manualID().trim();
                if (!id) return;
                setSelectedID(id);
                setManualID('');
              }}
              class="flex gap-2 border-t border-rule bg-paper/60 p-3"
            >
              <input
                type="text"
                value={manualID()}
                onInput={(e) => setManualID(e.currentTarget.value)}
                placeholder="手动输入群号预设…"
                class="min-w-0 flex-1 border border-rule-strong bg-ivory px-2.5 py-1.5 font-mono text-xs text-ink placeholder:font-sans placeholder:text-ink-faint focus:border-vermilion focus:outline-none"
              />
              <button
                type="submit"
                class="border border-ink bg-ink px-3 py-1.5 text-xs font-medium text-ivory hover:bg-ink/85"
              >
                读取
              </button>
            </form>
          </div>
        </aside>

        {/* Right policy sheet */}
        <div class="lg:col-span-8">
          <Show
            when={!loading() ? cfg() : null}
            fallback={
              <div class="border border-rule bg-ivory p-12 text-center text-sm text-ink-muted">
                {loading() ? '正在读取该群策略…' : '请在左侧选择或输入一个群号以编辑配置。'}
              </div>
            }
          >
            {(current) => (
              <form onSubmit={handleSave} class="space-y-6">
                {/* Section 01 */}
                <section class="space-y-3">
                  <div class="flex items-center justify-between">
                    <h2 class="font-mono text-xs font-semibold tracking-wider uppercase text-ink-muted">
                      01 · 本群总开关（群 {current().group_id}）
                    </h2>
                  </div>
                  <Switch
                    checked={current().enable}
                    onChange={(enable) => patch({ enable })}
                    label="在本群开启聊天学习与自动回复"
                    description="关闭后将完全忽略本群消息；若群内被 @bot 闭嘴静默，仅暂停发言，后台仍继续学习。"
                  />
                </section>

                {/* Section 02 */}
                <section class="space-y-4 border border-rule bg-ivory p-5">
                  <h2 class="border-b border-rule pb-2.5 font-mono text-xs font-semibold tracking-wider uppercase text-ink-muted">
                    02 · 问答触发与群友复读
                  </h2>

                  <div class="grid gap-5 sm:grid-cols-2">
                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">回复触发次数阈值</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {current().answer_threshold} 次
                        </span>
                      </div>
                      <input
                        type="range"
                        min="1"
                        max="15"
                        value={current().answer_threshold}
                        onInput={(e) => patch({ answer_threshold: Number(e.currentTarget.value) })}
                        class="editorial-range w-full"
                      />
                      <p class="text-xs text-ink-muted">某条回复至少被学到几次才进入候选池（默认 4）。</p>
                    </div>

                    <div class="space-y-2">
                      <label class="block text-sm font-medium text-ink">阈值抽样权重（逗号分隔）</label>
                      <input
                        type="text"
                        value={weightsText()}
                        onInput={(e) => {
                          setWeightsText(e.currentTarget.value);
                          const parsed = e.currentTarget.value
                            .split(/[,，\s]+/)
                            .map((s) => Number(s.trim()))
                            .filter((n) => Number.isInteger(n) && n > 0);
                          if (parsed.length > 0) patch({ answer_threshold_weights: parsed });
                        }}
                        class="w-full border border-rule-strong bg-paper/45 px-3 py-1.5 font-mono text-sm text-ink focus:border-vermilion focus:bg-ivory focus:outline-none"
                      />
                      <p class="text-xs text-ink-muted">
                        如 <code class="font-mono">10,30,60</code> 表示按权重抽样阈值 {Math.max(1, current().answer_threshold - 2)}~{current().answer_threshold}。
                      </p>
                    </div>

                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">群友复读触发次数</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {current().repeat_threshold} 条
                        </span>
                      </div>
                      <input
                        type="range"
                        min="2"
                        max="10"
                        value={current().repeat_threshold}
                        onInput={(e) => patch({ repeat_threshold: Number(e.currentTarget.value) })}
                        class="editorial-range w-full"
                      />
                      <p class="text-xs text-ink-muted">1 小时内连续几条不同人发相同内容时自动跟风复读。</p>
                    </div>

                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">打断复读概率</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {Math.round(current().break_probability * 100)}%
                        </span>
                      </div>
                      <input
                        type="range"
                        min="0"
                        max="100"
                        step="5"
                        value={Math.round(current().break_probability * 100)}
                        onInput={(e) =>
                          patch({ break_probability: Number(e.currentTarget.value) / 100 })
                        }
                        class="editorial-range w-full"
                      />
                      <p class="text-xs text-ink-muted">触发复读时，改为发送「打断复读 / 打断！」的概率。</p>
                    </div>
                  </div>
                </section>

                {/* Section 03 */}
                <section class="space-y-4 border border-rule bg-ivory p-5">
                  <h2 class="border-b border-rule pb-2.5 font-mono text-xs font-semibold tracking-wider uppercase text-ink-muted">
                    03 · 冷场主动暖场发言
                  </h2>

                  <Switch
                    checked={current().speak_enable}
                    onChange={(speak_enable) => patch({ speak_enable })}
                    label="允许本群冷场时主动发言"
                    description="今日消息达到 30 条后，若群内持续沉默超过设定阈值且未静默，则挑 1~N 条已学语录暖场。"
                  />

                  <div class="grid gap-5 sm:grid-cols-2">
                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">冷场倍数阈值</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          ×{current().speak_threshold}
                        </span>
                      </div>
                      <input
                        type="range"
                        min="1"
                        max="20"
                        value={current().speak_threshold}
                        onInput={(e) => patch({ speak_threshold: Number(e.currentTarget.value) })}
                        class="editorial-range w-full"
                      />
                    </div>

                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">主动发言最小冷却</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {current().speak_min_interval} 秒
                        </span>
                      </div>
                      <input
                        type="range"
                        min="60"
                        max="3600"
                        step="60"
                        value={current().speak_min_interval}
                        onInput={(e) => patch({ speak_min_interval: Number(e.currentTarget.value) })}
                        class="editorial-range w-full"
                      />
                    </div>

                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">连续多句发言概率</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {Math.round(current().speak_continuously_probability * 100)}%
                        </span>
                      </div>
                      <input
                        type="range"
                        min="0"
                        max="100"
                        step="5"
                        value={Math.round(current().speak_continuously_probability * 100)}
                        onInput={(e) =>
                          patch({
                            speak_continuously_probability: Number(e.currentTarget.value) / 100,
                          })
                        }
                        class="editorial-range w-full"
                      />
                    </div>

                    <div class="space-y-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">单次最多连续句数</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {current().speak_continuously_max_len} 句
                        </span>
                      </div>
                      <input
                        type="range"
                        min="1"
                        max="5"
                        value={current().speak_continuously_max_len}
                        onInput={(e) =>
                          patch({ speak_continuously_max_len: Number(e.currentTarget.value) })
                        }
                        class="editorial-range w-full"
                      />
                    </div>

                    <div class="space-y-2 sm:col-span-2">
                      <div class="flex items-center justify-between text-sm">
                        <label class="font-medium text-ink">发言后附带戳一戳概率</label>
                        <span class="font-mono font-semibold text-vermilion tabular-nums">
                          {Math.round(current().speak_poke_probability * 100)}%
                        </span>
                      </div>
                      <input
                        type="range"
                        min="0"
                        max="100"
                        step="5"
                        value={Math.round(current().speak_poke_probability * 100)}
                        onInput={(e) =>
                          patch({ speak_poke_probability: Number(e.currentTarget.value) / 100 })
                        }
                        class="editorial-range w-full"
                      />
                    </div>
                  </div>

                  {/* Plain-language live formula preview */}
                  <div class="border-l-2 border-ink bg-paper px-3.5 py-2.5 text-xs text-ink-muted">
                    <strong class="text-ink">实时效果预览：</strong>
                    若本群今日平均每 60 秒 1 条消息，连续冷场{' '}
                    <span class="font-mono font-semibold text-ink">
                      {60 * current().speak_threshold}
                    </span>{' '}
                    秒且距机器人上次发言超过{' '}
                    <span class="font-mono font-semibold text-ink">
                      {current().speak_min_interval}
                    </span>{' '}
                    秒，将发送 1~{current().speak_continuously_max_len} 句语录，并以{' '}
                    {Math.round(current().speak_poke_probability * 100)}% 概率戳一位近期发言群友。
                  </div>
                </section>

                {/* Section 04 */}
                <section class="space-y-5 border border-rule bg-ivory p-5">
                  <h2 class="border-b border-rule pb-2.5 font-mono text-xs font-semibold tracking-wider uppercase text-ink-muted">
                    04 · 本群屏蔽名单
                  </h2>
                  <TagInput
                    label="本群屏蔽词"
                    hint="包含这些词语的消息在本群不会被学习，也不会被自动回复。"
                    placeholder="输入屏蔽词后按回车"
                    values={current().ban_words || []}
                    onChange={(ban_words) => patch({ ban_words })}
                  />
                  <TagInput
                    label="本群屏蔽用户 QQ"
                    hint="这些用户在本群的发言会被学习模块忽略。"
                    placeholder="输入 QQ 号后按回车"
                    mono
                    values={current().ban_users || []}
                    onChange={(ban_users) => patch({ ban_users })}
                  />
                </section>

                {/* Sticky action bar */}
                <div class="sticky bottom-4 flex flex-wrap items-center justify-between gap-3 border border-ink/20 bg-ivory/95 px-5 py-3.5 shadow-lg backdrop-blur-xs">
                  <span class="text-xs text-ink-muted">
                    {isDirty()
                      ? '当前有未写入数据库的策略修改'
                      : `群 ${current().group_id} 策略与数据库一致`}
                  </span>
                  <div class="flex items-center gap-2">
                    <Show when={isDirty()}>
                      <button
                        type="button"
                        onClick={() => loadGroup(current().group_id)}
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
                      {saving() ? '正在写入数据库…' : '保存本群策略并立即生效'}
                    </button>
                  </div>
                </div>
              </form>
            )}
          </Show>
        </div>
      </div>
    </div>
  );
}
