export interface Media {
  path: string
  storage: string
  title?: string
  year?: string
  type?: string
  tmdb_id?: number
  season?: number
  episode?: number
  pick_code?: string
  transfer_id?: number
}
export interface StorageEntry {
  name: string
  path: string
  is_dir: boolean
  size?: number
  mod_time?: number
  storage?: string
  file_id?: string
  pick_code?: string
}
export interface DirectoryMapping {
  name: string
  storage: string
  library_storage?: string
  download_path?: string
  library_path?: string
  strm_path?: string
  media_type?: string
  media_category?: string
  monitor_type?: string
  transfer_type?: string
}
export interface DirectoryRoot { name: string; storage: string; path: string }
export interface SubtitleInventory { media: Media; subtitles: StorageEntry[] }
export interface Asset {
  asset_id: string
  media?: Media
  name: string
  format: string
  language: string
  preview?: string
  companion_id?: string
  language_label?: string
  bitmap?: boolean
  size?: number
  season?: number
  episode?: number
  episodes?: number[]
}
export interface UploadSession { session_id: string; media: Media[]; assets: Asset[]; created_at?: string }
export interface Assignment { asset_id: string; media: Media; language: string; default: boolean; forced: boolean }
export interface Candidate {
  id: string
  title: string
  provider: string
  language: string
  format: string
  download_url: string
  page_url?: string
  season?: number
  episode?: number
  translation_source?: string
}
export interface SearchResult { candidates: Candidate[]; errors: Record<string, string> }
export type WritePolicy = 'skip' | 'backup_replace' | 'new_variant'
export interface Endpoint {
  base_url: string; api_key: string; model: string; api_key_configured?: boolean
  engine?: 'openai' | 'whisper_cpp'; model_path?: string; binary?: string; threads?: number; word_timestamps?: boolean
}
export interface LocalModel {
  id: string
  state: 'downloaded' | 'missing' | 'invalid'
  bytes: number
  error?: string
  download?: Job
}
export interface LocalModelInventory { models: LocalModel[]; custom?: Omit<LocalModel, 'id' | 'download'> }
export interface Profile { id: string; name: string; transcription: Endpoint; translation: Endpoint }
export interface ProviderConfig {
  enabled?: boolean
  base_url?: string
  user_agent?: string
  user_agent_configured?: boolean
  auto_renew_notification?: boolean
  api_url?: string
  api_key?: string
  api_key_configured?: boolean
  username?: string
  password?: string
  password_configured?: boolean
  token?: string
  token_configured?: boolean
  cookie?: string
  cookie_configured?: boolean
  download_base_url?: string
  include_translations?: boolean
}
export interface HyruleConfig {
  enabled: boolean
  show_sidebar: boolean
  auto_refresh: boolean
  auto_search_on_transfer: boolean
  auto_strategy: 'online_then_ai_source' | 'online_source_only' | 'ai_source_only'
  language: string
  simplify: boolean
  overwrite_policy: WritePolicy
  default_subtitle: boolean
  providers: Record<string, ProviderConfig>
}
export interface AIConfig {
  auto_on_transfer: boolean
  target_language: string
  source_policy: SourcePolicy
  language_preference: LanguagePreference
  max_cpu_threads: number
  model_timeout_seconds: number
  model_max_bytes: number
  enabled: boolean
  write_policy: WritePolicy
  profiles: Profile[]
  default_profile: string
  segment_seconds: number
  max_retries: number
  retry_delay_ms: number
  request_timeout_seconds: number
  command_timeout_seconds: number
  workers: number
  queue_capacity: number
  ffmpeg: string
  ffprobe: string
  batch_size: number
  bilingual: boolean
  translate: boolean
}
export interface CombinedConfig extends HyruleConfig { ai: AIConfig }
export type Config = CombinedConfig
export interface Progress { percent: number; stage: string; message?: string }
export interface OnlineChallenge {
  id: string
  provider: string
  state: string
  kind: string
  page_url: string
  message: string
  code?: string
  content?: string
  content_type?: string
  error?: string
  expires_at: string
}
export interface OnlineChallengeResult {
  grant_expires_at?: string
  status: string
  challenge_id: string
  job_id: string
  continuation_job_id?: string
  target: Pick<Media, 'path' | 'storage' | 'season' | 'episode'>
  challenge: OnlineChallenge
}
export interface WriteRecord {
  id: string
  media: Media
  path: string
  source: string
  state: string
  hash: string
  error?: string
  created_at: string
}
export interface Job {
  id: string
  key?: string
  kind: string
  state: string
  progress: Progress
  payload?: { media?: Media; assignments?: Assignment[]; completion?: { media: Media }; path?: string; storage?: string }
  media?: Media
  request_id?: string
  profile_id?: string
  result?: Partial<OnlineChallengeResult> & { writes?: WriteRecord[]; warnings?: string[]; subtitles?: { name: string; path?: string; language: string; format: string }[]; media?: Media }
  error?: string
  attempt: number
  created_at: string
  updated_at: string
}
export interface Status {
  enabled: boolean
  counts: Partial<Record<'queued' | 'running' | 'completed' | 'failed' | 'cancelled', number>>
  callbacks?: Partial<Record<'queued' | 'running' | 'completed' | 'failed' | 'cancelled', number>>
  writes: number
  default_profile?: string
  profiles?: number
  translate?: boolean
  bilingual?: boolean
  auto_search_on_transfer?: boolean
  auto_strategy?: string
}
export interface GenerateRequest {
  version: 1
  request_id: string
  media: Media
  profile_id?: string
  source_language?: string
  target_language?: string
  translate: boolean
  bilingual: boolean
  callback: boolean
  source_subtitle?: { name: string; path: string; language: string; format: string }
  source_policy?: SourcePolicy
  language_preference?: LanguagePreference
  reuse_job_id?: string
  align_timeline?: boolean
}
export interface Receipt { job_id: string; request_id?: string; state: string }
export const mediaKey = (media: Pick<Media, 'path' | 'storage'>) => media.storage + ':' + media.path
export const mediaName = (media: Pick<Media, 'path' | 'title'>) => media.title || media.path.split('/').pop() || media.path
export const LANGUAGES = [{ value: 'zh', label: '中文' }, { value: 'chi', label: '中文（通用后缀）' }, { value: 'chs', label: '简体中文' }, { value: 'cht', label: '繁体中文' }, { value: 'eng', label: '英语' }, { value: 'jpn', label: '日语' }, { value: 'kor', label: '韩语' }, { value: 'chi&eng', label: '中英双语' }, { value: 'chi&jp', label: '中日双语' }, { value: 'chi&kr', label: '中韩双语' }, { value: 'und', label: '未指定' }]
export const SPEECH_LANGUAGES = [{ value: 'zh', label: '中文' }, { value: 'en', label: '英语' }, { value: 'ja', label: '日语' }, { value: 'ko', label: '韩语' }, { value: 'fr', label: '法语' }, { value: 'de', label: '德语' }, { value: 'es', label: '西班牙语' }]
export const OVERWRITE: { value: WritePolicy; label: string }[] = [{ value: 'skip', label: '跳过同名字幕' }, { value: 'backup_replace', label: '备份原字幕后替换' }, { value: 'new_variant', label: '另存为新版本' }]
export const TERMINAL = new Set(['completed', 'failed', 'cancelled', 'expired'])
export const PROVIDERS = [{ value: 'subhd', label: 'SubHD' }, { value: 'assrt', label: '射手网 ASSRT' }, { value: 'opensubtitles', label: 'OpenSubtitles' }, { value: 'subtitlecat', label: 'Subtitle Cat' }, { value: 'subdl', label: 'SubDL' }]

export type SourcePolicy = 'auto' | 'matched_external' | 'local_external' | 'embedded' | 'asr' | 'reuse'
export type LanguagePreference = 'english_only' | 'english_first' | 'origin_first'
export const SOURCE_POLICIES: { value: SourcePolicy; label: string }[] = [{ value: 'auto', label: '自动选择字幕来源' }, { value: 'matched_external', label: '仅使用已匹配外挂字幕' }, { value: 'local_external', label: '仅使用同目录外挂字幕' }, { value: 'embedded', label: '仅提取内嵌字幕' }, { value: 'asr', label: '仅语音识别' }, { value: 'reuse', label: '复用历史任务原文' }]
export const LANGUAGE_PREFERENCES: { value: LanguagePreference; label: string }[] = [{ value: 'english_first', label: '优先英文' }, { value: 'english_only', label: '仅英文' }, { value: 'origin_first', label: '优先原语言' }]
