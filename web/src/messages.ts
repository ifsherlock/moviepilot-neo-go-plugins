export type MessageLevel = 'success' | 'info' | 'error'
function textOf(value: unknown, depth = 0): string {
  if (depth > 5) return '服务返回异常，请查看宿主日志。'
  if (value instanceof Error) return textOf(value.message, depth + 1)
  if (value && typeof value === 'object') {
    const record = value as Record<string, unknown>
    const message = record.message || record.detail || record.error
    return message ? textOf(message, depth + 1) : '请求失败，请查看宿主日志。'
  }
  const text = String(value ?? '').trim()
  const start = text.indexOf('{')
  if (start >= 0) {
    try { return textOf(JSON.parse(text.slice(start, text.lastIndexOf('}') + 1)), depth + 1) }
    catch { return '服务返回异常，请查看宿主日志。' }
  }
  if (/^\s*\[/.test(text)) {
    try { return textOf(JSON.parse(text), depth + 1) }
    catch { return '服务返回异常，请查看宿主日志。' }
  }
  if (/<\/?[a-z][^>]*>/i.test(text)) return '服务暂时不可用，请稍后重试。'
  return text.replace(/\s+/g, ' ')
}
function messageParts(value: unknown) {
  const raw = value instanceof Error ? value.message : typeof value === 'string' ? value : ''
  const parts = raw.split(' · ')
  const context: string[] = []
  while (parts.length > 1 && (/^\//.test(parts[0]) || /^HTTP \d+/.test(parts[0]))) context.push(parts.shift()!)
  return { context, message: textOf(raw ? parts.join(' · ') : value) }
}
function limit(text: string, length: number) { return text.length > length ? text.slice(0, length - 1) + '…' : text }
export function shortMessage(value: unknown) {
  const { message } = messageParts(value)
  if (/no such file or directory/i.test(message)) return '所需目录或文件不存在，请检查目录映射后重试。'
  return limit(message || '请求失败，请重试。', 96)
}
export function messageDetails(value: unknown) {
  const { context, message } = messageParts(value)
  return [...context, limit(message, 480)].filter(Boolean).join(' · ')
}
export async function notify(level: MessageLevel, message: unknown) {
  const toast = window.mpPluginBridge?.toast
  if (!toast) { console.error('宿主消息桥接未加载。'); return }
  try {
    const result = await toast[level](shortMessage(message))
    if (!result.shown) console.error('宿主消息提示未能显示。')
  } catch { console.error('宿主消息提示未能送达。') }
}
