import { vi } from 'vitest'
import type { AIConfig, CombinedConfig, HyruleConfig, Job, Media, OnlineChallengeResult, Profile } from '../src/types'
export const media: Media = { storage: 'local', path: '/movies/Film.mkv', title: '测试电影' }
export const profile: Profile = { id: 'default', name: '默认识别', transcription: { base_url: 'https://example.invalid/v1', api_key: '', api_key_configured: true, model: 'whisper-1' }, translation: { base_url: 'https://example.invalid/v1', api_key: '', model: 'translator' } }
export const aiConfig: AIConfig = { enabled: true, auto_on_transfer: false, target_language: 'zh', write_policy: 'skip', profiles: [profile], default_profile: 'default', segment_seconds: 300, max_retries: 3, retry_delay_ms: 500, request_timeout_seconds: 120, command_timeout_seconds: 600, workers: 1, queue_capacity: 128, ffmpeg: 'ffmpeg', ffprobe: 'ffprobe', batch_size: 20, bilingual: false, translate: false, source_policy: 'auto', language_preference: 'english_first', max_cpu_threads: 4, model_timeout_seconds: 3600, model_max_bytes: 8589934592 }
export const hyruleConfig: HyruleConfig = { enabled: true, show_sidebar: true, auto_refresh: true, auto_search_on_transfer: false, auto_strategy: 'online_then_ai_source', language: 'chs', simplify: false, overwrite_policy: 'skip', default_subtitle: false, providers: { opensubtitles: { enabled: true, api_key: '', api_key_configured: true } } }
export const combinedConfig: CombinedConfig = { ...hyruleConfig, ai: aiConfig }
export const job: Job = { id: 'job-1', kind: 'apply', state: 'queued', payload: { media }, progress: { percent: 0, stage: 'queued', message: '等待处理' }, attempt: 1, created_at: '2026-12-19T00:00:00Z', updated_at: '2026-12-19T00:00:01Z' }
export function waitingChallenge(): OnlineChallengeResult {
  return { status: 'waiting_verification', challenge_id: 'c1', job_id: job.id, target: media, challenge: { id: 'c1', provider: 'subhd', state: 'waiting', kind: 'wechat', code: '001234', page_url: 'https://example.invalid/down/1', message: '请完成公众号验证后恢复下载', expires_at: new Date(Date.now() + 65_000).toISOString() } }
}
export function waitingJob(view = waitingChallenge()): Job { return { ...job, kind: 'online', state: 'completed', result: view } }
export function toastMock() {
  const shown = () => Promise.resolve({ shown: true })
  return { success: vi.fn(shown), info: vi.fn(shown), error: vi.fn(shown), warning: vi.fn(shown) }
}
export function connect(routes: (path: string, body?: Record<string, unknown>) => unknown | Promise<unknown>) {
  const fetch = vi.fn(async (path: string, init?: { body?: string | ArrayBuffer }) => {
    const result = await routes(path, typeof init?.body === 'string' ? JSON.parse(init.body) : undefined)
    return { status: 200, text: async () => JSON.stringify({ success: true, data: result }) }
  })
  window.mpPluginBridge = { fetch, toast: toastMock() } as never
  return fetch
}
export const bodyOf = (call: [string, { body?: string | ArrayBuffer }?]) => JSON.parse(call[1]!.body as string)
