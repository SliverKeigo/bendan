export interface GlobalConfig {
  total_enable: boolean;
  ban_words: string[];
  ban_users: string[];
  keywords_size: number;
  cross_group_threshold: number;
  learn_max_count: number;
  dictionary: string[];
}

export interface GroupConfig {
  group_id: string;
  enable: boolean;
  ban_words: string[];
  ban_users: string[];
  answer_threshold: number;
  answer_threshold_weights: number[];
  repeat_threshold: number;
  break_probability: number;
  speak_enable: boolean;
  speak_threshold: number;
  speak_min_interval: number;
  speak_continuously_probability: number;
  speak_continuously_max_len: number;
  speak_poke_probability: number;
}

export interface GroupInfo {
  id: string;
  name: string;
}

export interface Stats {
  messages: number;
  contexts: number;
  answers: number;
  blacklist: number;
  cached_media: number;
}

export interface OverviewResponse {
  connected: boolean;
  stats: Stats;
  global_config: GlobalConfig;
  groups: GroupInfo[];
}

export interface ChatMessage {
  id: number;
  group_id: string;
  user_id: string;
  message_id: string;
  canonical: string;
  plain_text: string;
  keywords: string;
  keyword_set: string[] | null;
  is_pure_text: boolean;
  timestamp: number;
}

export interface ChatContext {
  id: number;
  keywords: string;
  count: number;
  updated_at: number;
}

export interface ChatAnswer {
  id: number;
  context_id: number;
  context_keywords?: string;
  group_id: string;
  keywords: string;
  count: number;
  updated_at: number;
  messages: string[];
}

export interface BlacklistEntry {
  id: number;
  keywords: string;
  global_ban: boolean;
  ban_group_ids: string[];
  updated_at: number;
}

export interface PageResult<T> {
  items: T[];
  total: number;
}

export type NavTab = 'overview' | 'answers' | 'messages' | 'group' | 'global' | 'blacklist';
