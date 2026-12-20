export class ApiError extends Error {
  constructor(public path: string, public status: number, message: string) {
    super(path + ' · ' + (status ? 'HTTP ' + status + ' · ' : '') + message)
    this.name = 'ApiError'
  }
}
function bridge() {
  if (!window.mpPluginBridge) throw new ApiError('宿主连接', 0, '官方 bridge.js 未加载，请从 MoviePilot 插件页打开')
  return window.mpPluginBridge
}
export function decodePayload<T>(path: string, status: number, text: string): T {
  let value: unknown
  try { value = text ? JSON.parse(text) : undefined } catch {
    throw new ApiError(path, status, status === 404 ? '后端尚未提供此接口' : status >= 400 ? text.slice(0, 240) || '请求失败' : '后端返回了非 JSON 内容')
  }
  const record = value && typeof value === 'object' ? value as Record<string, unknown> : null
  if (status >= 400 || record?.success === false) {
    const message = record?.message || record?.detail || record?.error
    throw new ApiError(path, status, typeof message === 'string' ? message : status === 404 ? '后端尚未提供此接口' : '请求失败')
  }
  if (record && 'success' in record && 'data' in record) return record.data as T
  return value as T
}
export async function request<T>(path: string, body?: unknown): Promise<T> {
  const response = await bridge().fetch(path, { method: body === undefined ? 'GET' : 'POST', body: body === undefined ? undefined : JSON.stringify(body), headers: body === undefined ? {} : { 'Content-Type': 'application/json' } })
  return decodePayload<T>(path, response.status, await response.text())
}
export async function upload<T>(files: File[], media: unknown, options: unknown): Promise<T> {
  const form = new FormData()
  for (const file of files) form.append('files', file, file.name)
  form.append('media', JSON.stringify(media))
  form.append('options', JSON.stringify(options))
  // Request 只使用浏览器的 multipart 编码，不发起网络请求。
  const encoded = new Request('https://multipart.invalid/', { method: 'POST', body: form })
  const response = await bridge().fetch('/upload', { method: 'POST', headers: { 'Content-Type': encoded.headers.get('content-type')! }, body: await encoded.arrayBuffer(), timeoutMs: 120000 })
  return decodePayload<T>('/upload', response.status, await response.text())
}
export function listOf<T>(value: T[] | { items: T[] }): T[] {
  if (Array.isArray(value)) return value
  if (value && Array.isArray(value.items)) return value.items
  throw new Error('接口数据格式错误：应返回数组或 {items: []}')
}
export function errorText(error: unknown) { return error instanceof Error ? error.message : String(error) }
