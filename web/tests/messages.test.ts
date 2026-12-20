import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '../src/api'
import { messageDetails, notify, shortMessage } from '../src/messages'
import { connect } from './fixtures'
describe('统一消息边界', () => {
  it('错误解包为短说明，详情保留请求信息且不显示JSON', () => {
    const error = new ApiError('/ai', 503, JSON.stringify({ error: { message: '识别服务暂时不可用' } }))
    expect(shortMessage(error)).toBe('识别服务暂时不可用')
    expect(messageDetails(error)).toBe('/ai · HTTP 503 · 识别服务暂时不可用')
    expect(shortMessage('<html><body>Bad Gateway</body></html>')).toBe('服务暂时不可用，请稍后重试。')
    expect(shortMessage('错误'.repeat(100))).toHaveLength(96)
  })
  it('消息只调用官方宿主桥接，不渲染iframe提示', async () => {
    connect(() => ({}))
    await notify('info', '已加入队列。')
    await notify('success', '配置已保存。')
    await notify('error', new Error('服务不可用'))
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledWith('已加入队列。')
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。')
    expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('服务不可用')
  })
  it('消息桥接异常清晰记录，不改变已完成操作的结果', async () => {
    connect(() => ({}))
    vi.mocked(window.mpPluginBridge!.toast.success).mockRejectedValueOnce(new Error('bridge disconnected'))
    const log = vi.spyOn(console, 'error').mockImplementation(() => {})
    try {
      await expect(notify('success', '已保存。')).resolves.toBeUndefined()
      expect(log).toHaveBeenCalledWith('宿主消息提示未能送达。')
    } finally { log.mockRestore() }
  })
})
