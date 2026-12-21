import type {
  BlacklistEntry,
  ChatAnswer,
  ChatContext,
  ChatMessage,
  GlobalConfig,
  GroupConfig,
  OverviewResponse,
  PageResult,
} from './types';

let onUnauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorizedHandler = fn;
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  });

  if (res.status === 401) {
    if (onUnauthorizedHandler && !url.endsWith('/api/login')) {
      onUnauthorizedHandler();
    }
    const payload = await res.json().catch(() => ({}));
    throw new Error(payload.error || '登录状态已失效，请重新登录');
  }

  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `请求失败（HTTP ${res.status}）`);
  }
  return data as T;
}

export const api = {
  me: () => request<{ username: string }>('/learning/api/me'),

  login: (username: string, password: string) =>
    request<{ ok: boolean; username: string }>('/learning/api/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),

  logout: () =>
    fetch('/learning/api/logout', { method: 'POST', credentials: 'same-origin' }),

  overview: () => request<OverviewResponse>('/learning/api/overview'),

  getGlobalConfig: () => request<GlobalConfig>('/learning/api/config/global'),

  saveGlobalConfig: (cfg: GlobalConfig) =>
    request<{ ok: boolean; config: GlobalConfig }>('/learning/api/config/global', {
      method: 'POST',
      body: JSON.stringify(cfg),
    }),

  getGroupConfig: (groupID: string) =>
    request<GroupConfig>(`/learning/api/config/group?group_id=${encodeURIComponent(groupID)}`),

  saveGroupConfig: (cfg: GroupConfig) =>
    request<{ ok: boolean; config: GroupConfig }>('/learning/api/config/group', {
      method: 'POST',
      body: JSON.stringify(cfg),
    }),

  queryContexts: (q: string, page: number, perPage = 20) =>
    request<PageResult<ChatContext>>(
      `/learning/api/contexts?page=${page}&per_page=${perPage}&q=${encodeURIComponent(q)}`,
    ),

  queryAnswers: (params: { contextID?: number; groupID?: string; q?: string; page: number; perPage?: number }) => {
    const qs = new URLSearchParams({
      page: String(params.page),
      per_page: String(params.perPage ?? 15),
    });
    if (params.contextID) qs.set('context_id', String(params.contextID));
    if (params.groupID) qs.set('group_id', params.groupID);
    if (params.q) qs.set('q', params.q);
    return request<PageResult<ChatAnswer>>(`/learning/api/answers?${qs.toString()}`);
  },

  queryMessages: (params: { groupID?: string; userID?: string; q?: string; page: number; perPage?: number }) => {
    const qs = new URLSearchParams({
      page: String(params.page),
      per_page: String(params.perPage ?? 20),
    });
    if (params.groupID) qs.set('group_id', params.groupID);
    if (params.userID) qs.set('user_id', params.userID);
    if (params.q) qs.set('q', params.q);
    return request<PageResult<ChatMessage>>(`/learning/api/messages?${qs.toString()}`);
  },

  queryBlacklist: (q: string, page: number, perPage = 20) =>
    request<PageResult<BlacklistEntry>>(
      `/learning/api/blacklist?page=${page}&per_page=${perPage}&q=${encodeURIComponent(q)}`,
    ),

  ban: (payload: { type: 'message' | 'context' | 'answer' | 'keyword'; id?: number; keywords?: string; group_id?: string; force_global?: boolean }) =>
    request<{ ok: boolean; keywords: string; global_ban: boolean }>('/learning/api/ban', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  deleteItem: (type: 'message' | 'context' | 'answer' | 'blacklist', id: number) =>
    request<{ ok: boolean }>(`/learning/api/item?type=${type}&id=${id}`, {
      method: 'DELETE',
    }),
};

export function formatTime(unixSec: number): string {
  if (!unixSec) return '—';
  const d = new Date(unixSec * 1000);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}
