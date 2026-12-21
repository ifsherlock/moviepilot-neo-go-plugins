import type { CombinedConfig, Endpoint } from './types'
const SECRETS = new Set(['api_key', 'password', 'token', 'secret', 'cookie', 'authorization'])
function visit(value: unknown, saving: boolean): unknown {
  if (Array.isArray(value)) return value.map(item => visit(item, saving))
  if (!value || typeof value !== 'object') return value
  const output: Record<string, unknown> = {}
  for (const [key, item] of Object.entries(value)) {
    if (saving && key.endsWith('_configured')) continue
    // 显式空字符串保留服务端原密钥，适用于供应商和嵌套 AI 方案。
    output[key] = SECRETS.has(key) ? saving && typeof item === 'string' ? item : '' : visit(item, saving)
  }
  return output
}
export const editConfig = <T extends object>(config: T): T => visit(config, false) as T
export const saveConfig = <T extends object>(config: T): T => visit(config, true) as T
function endpointError(endpoint: Endpoint): string {
  if (endpoint.engine === 'whisper_cpp' || !endpoint.base_url) return ''
  try {
    const url = new URL(endpoint.base_url)
    if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) return '服务地址须为不含账号密码、查询参数及片段的 HTTP(S) 地址'
  } catch { return '服务地址格式错误，请填写完整的 HTTP(S) 地址' }
  return ''
}
export function validateConfig(config: CombinedConfig): string {
  const ai = config.ai
  if (![config.overwrite_policy, ai.write_policy].every(policy => ['skip', 'backup_replace', 'new_variant'].includes(policy))) return '请选择有效的字幕写入策略'
  const profiles = ai.profiles
  if (new Set(profiles.map(profile => profile.id)).size !== profiles.length) return '处理方案 ID 重复，请为每个方案设置独立 ID'
  for (const profile of profiles) {
    if (!profile.id.trim() || !profile.name.trim()) return '处理方案需要 ID 和名称'
    for (const endpoint of [profile.transcription, profile.translation]) { const error = endpointError(endpoint); if (error) return error }
  }
  if (ai.default_profile && !profiles.some(profile => profile.id === ai.default_profile)) return '默认处理方案已不存在，请重新选择'
  if (!ai.ffmpeg.trim() || !ai.ffprobe.trim()) return '音视频处理程序路径不能为空'
  return ''
}
