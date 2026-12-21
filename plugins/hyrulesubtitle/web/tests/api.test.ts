import { describe, expect, it, vi } from 'vitest'
import { decodePayload, listOf, request, upload } from '../src/api'
import { editConfig, saveConfig, validateConfig } from '../src/config'
import { directoryRoots, jobMedia } from '../src/media'
import { aiConfig, combinedConfig, hyruleConfig, job, media, profile } from './fixtures'
describe('实际接口边界', () => {
  it('解析宿主包装及业务失败，错误保留路径与HTTP状态', () => {
    expect(decodePayload('/status', 200, JSON.stringify({ success: true, data: { enabled: true } }))).toEqual({ enabled: true })
    expect(() => decodePayload('/apply', 200, JSON.stringify({ success: false, message: '会话过期' }))).toThrow('会话过期')
    expect(() => decodePayload('/jobs', 404, '<html>')).toThrow('/jobs · HTTP 404 · 后端尚未提供此接口')
    expect(() => decodePayload('/config', 200, '<html>')).toThrow('非 JSON')
  })
  it('所有JSON请求通过官方bridge', async () => {
    const fetch = vi.fn(async () => ({ status: 200, text: async () => JSON.stringify({ success: true, data: job }) }))
    window.mpPluginBridge = { fetch } as never
    expect(await request('/apply', { session_id: 's1' })).toEqual(job)
    expect(fetch).toHaveBeenCalledWith('/apply', expect.objectContaining({ method: 'POST', body: JSON.stringify({ session_id: 's1' }) }))
  })
  it('没有宿主连接时明确报错，拒绝异常列表结构', async () => {
    await expect(request('/status')).rejects.toThrow('官方 bridge.js 未加载')
    expect(listOf({ items: [1] })).toEqual([1])
    expect(() => listOf({} as never)).toThrow('接口数据格式错误')
  })
  it('多文件使用二进制multipart消息，自动编码为空串', async () => {
    const fetch = vi.fn(async () => ({ status: 200, text: async () => JSON.stringify({ session_id: 's1', media: [media], assets: [] }) }))
    window.mpPluginBridge = { fetch } as never
    const nativeRequest = globalThis.Request
    const encoded = new Uint8Array([1, 3, 8]).buffer
    const encoder = vi.fn(function (_url: string, init: RequestInit) {
      const form = init.body as FormData
      expect(form.getAll('files')).toHaveLength(2)
      expect(JSON.parse(String(form.get('media')))).toEqual([media])
      expect(JSON.parse(String(form.get('options')))).toEqual({ Encoding: '', Language: 'chs' })
      return { headers: new Headers({ 'content-type': 'multipart/form-data; boundary=test' }), arrayBuffer: async () => encoded }
    })
    vi.stubGlobal('Request', encoder)
    try { await upload([new File(['1'], 'a.srt'), new File(['2'], 'b.ass')], [media], { Encoding: '', Language: 'chs' }) }
    finally { vi.stubGlobal('Request', nativeRequest) }
    expect(fetch).toHaveBeenCalledWith('/upload', expect.objectContaining({ body: encoded, headers: { 'Content-Type': 'multipart/form-data; boundary=test' } }))
  })
  it('SDK目录映射到正确存储，根目录去重', () => {
    expect(directoryRoots([{ name: '电影', storage: 'u115', library_storage: 'local', library_path: '/movies', strm_path: '/strm', download_path: '/downloads' }, { name: '重复', storage: 'local', library_path: '/movies' }])).toEqual([
      { name: '电影 · 媒体库', storage: 'local', path: '/movies' }, { name: '电影 · STRM', storage: 'local', path: '/strm' }, { name: '电影 · 下载', storage: 'u115', path: '/downloads' },
    ])
  })
  it('从真实队列payload和AI视图取得媒体', () => {
    expect(jobMedia(job)).toEqual(media)
    expect(jobMedia({ ...job, payload: { assignments: [{ asset_id: 'a', media, language: 'chs', default: false, forced: false }] } })).toEqual(media)
    expect(jobMedia({ ...job, payload: undefined, media })).toEqual(media)
  })
})
describe('配置密钥保留和嵌套方案', () => {
  it('空密钥显式发送，展示标记不写回，其他实际字段保留', () => {
    const ai = editConfig({ ...aiConfig, profiles: [{ ...profile, transcription: { ...profile.transcription, api_key: 'masked' } }] })
    expect(ai.profiles[0].transcription.api_key).toBe('')
    expect(ai.profiles[0].transcription.api_key_configured).toBe(true)
    expect(saveConfig(ai).profiles[0].transcription).toMatchObject({ api_key: '', model: 'whisper-1' })
    expect(saveConfig(ai).profiles[0].transcription).not.toHaveProperty('api_key_configured')
    expect(saveConfig(ai).source_policy).toBe('auto')
    const hyrule = editConfig({ ...hyruleConfig, providers: { opensubtitles: { api_key: 'masked', api_key_configured: true, password: 'masked', password_configured: true } } })
    expect(saveConfig(hyrule).providers.opensubtitles).toEqual({ api_key: '', password: '' })
    ai.profiles[0].transcription.api_key = 'new-key'
    expect(saveConfig(ai).profiles[0].transcription.api_key).toBe('new-key')
    expect(JSON.stringify(saveConfig(hyrule))).not.toContain('masked')
  })
  it('拒绝无效策略、重复方案、已删除默认方案和错误地址', () => {
    expect(validateConfig({ ...combinedConfig, overwrite_policy: 'overwrite' as never })).toContain('策略')
    expect(validateConfig({ ...combinedConfig, ai: { ...aiConfig, profiles: [profile, profile] } })).toContain('重复')
    expect(validateConfig({ ...combinedConfig, ai: { ...aiConfig, default_profile: 'missing' } })).toContain('已不存在')
    expect(validateConfig({ ...combinedConfig, ai: { ...aiConfig, profiles: [{ ...profile, transcription: { ...profile.transcription, base_url: 'file:///etc/passwd' } }] } })).toContain('HTTP(S)')
    expect(validateConfig(combinedConfig)).toBe('')
  })
})
