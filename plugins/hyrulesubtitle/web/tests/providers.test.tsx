import { useState } from 'react'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { ProviderEditor } from '../src/components/ProviderEditor'
import type { ProviderConfig } from '../src/types'
import { bodyOf, combinedConfig, connect, waitingChallenge } from './fixtures'

function Draft({ initial }: { initial: Record<string, ProviderConfig> }) {
  const [providers, setProviders] = useState(initial)
  return <ProviderEditor providers={providers} onChange={setProviders} />
}

describe('设置中的 SubHD 公众号验证', () => {
  const provider = { enabled: true, user_agent: 'Saved Browser/120.0' }
  const start = '/online/subhd/verify'
  const button = () => screen.getByRole('button', { name: '开始验证' })

  it('已有授权仅检查当前会话，不发送草稿或创建任务', async () => {
    const fetch = connect(() => ({ status: 'verified' }))
    render(<Draft initial={{ subhd: provider }} />)
    expect(fetch).not.toHaveBeenCalled()
    fireEvent.click(button())
    expect((await screen.findByText('已验证')).parentElement).toHaveTextContent('公众号验证')
    expect(fetch).toHaveBeenCalledOnce()
    expect(fetch.mock.calls[0][0]).toBe(start)
    expect(bodyOf(fetch.mock.calls[0])).toEqual({})
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('SubHD 已验证，当前会话有效。')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('未搜索也能从设置获取数字，等待站点确认后仅完成授权', async ({ onTestFinished }) => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    onTestFinished(() => { vi.useRealTimers() })
    const waiting = { ...waitingChallenge(), job_id: '' }
    let checks = 0
    const fetch = connect(path => {
      if (path === start || path === '/online/challenges/c1') return waiting
      if (path === '/online/challenges/c1/resume') return ++checks === 1 ? waiting : { ...waiting, status: 'verified' }
      throw new Error('意外请求 ' + path)
    })
    render(<Draft initial={{ subhd: provider }} />)
    fireEvent.click(button())
    expect(await screen.findByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    expect(screen.getByRole('dialog', { name: 'SubHD 公众号验证' })).toBeInTheDocument()
    expect(screen.queryByText(/继续这次字幕下载与写入/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '稍后处理' })).not.toBeInTheDocument()
    await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
    expect(screen.getByText(/等待微信确认/)).toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    await act(async () => { await vi.advanceTimersByTimeAsync(5000) })
    await screen.findByText('已验证')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledOnce()
    expect(window.mpPluginBridge!.toast.info).not.toHaveBeenCalled()
    expect(fetch.mock.calls.map(([path]) => path)).toEqual([start, '/online/challenges/c1', '/online/challenges/c1/resume', '/online/challenges/c1/resume'])
  })

  it('显示授权截止时间，提前续期取消后保留现有状态', async () => {
    const waiting = { ...waitingChallenge(), job_id: '' }
    const fetch = connect(path => {
      if (path === start) return { status: 'verified', grant_expires_at: '2099-03-15T00:00:00Z' }
      if (path === '/online/subhd/renew' || path === '/online/challenges/c1') return waiting
      if (path.endsWith('/cancel')) return { ...waiting, status: 'cancelled' }
      throw new Error('意外请求 ' + path)
    })
    render(<Draft initial={{ subhd: provider }} />)
    fireEvent.click(button())
    await screen.findByText(/有效至 2099/)
    fireEvent.click(screen.getByRole('button', { name: '立即续期' }))
    await screen.findByLabelText('公众号验证数字')
    expect(fetch.mock.calls[1][0]).toBe('/online/subhd/renew')
    expect(bodyOf(fetch.mock.calls[1])).toEqual({})
    fireEvent.click(screen.getByRole('button', { name: '取消验证' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByText(/有效至 2099/)).toBeInTheDocument()
    expect(screen.getByText('已验证')).toBeInTheDocument()
  })

  it('续期提醒默认关闭，打开只写入 SubHD 草稿', () => {
    const change = vi.fn()
    render(<ProviderEditor providers={{ subhd: provider }} onChange={change} />)
    const toggle = screen.getByRole('switch', { name: '自动发送 SubHD 续期提醒' })
    expect(toggle).not.toBeChecked()
    fireEvent.click(toggle)
    expect(change).toHaveBeenCalledWith({ subhd: { ...provider, auto_renew_notification: true } })
  })

  it('拒绝将普通搜索结果当成授权，错误后仍可重试', async () => {
    connect(() => ({ candidates: [], errors: {} }))
    render(<Draft initial={{ subhd: provider }} />)
    fireEvent.click(button())
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('SubHD 未返回有效的公众号验证状态，请重试。'))
    expect(screen.queryByText(/SubHD 未返回有效的公众号验证状态/)).not.toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    expect(button()).toBeEnabled()
  })
})

describe('SubHD 浏览器 User-Agent', () => {
  it('首次填入真实值，重渲染保留手填或清空，只有按钮重新读取', async () => {
    const ua = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Actual Browser/123.0')
    render(<Draft initial={{ subhd: { enabled: true } }} />)
    const input = screen.getByRole('textbox', { name: '浏览器 User-Agent' })
    await waitFor(() => expect(input).toHaveValue('Actual Browser/123.0'))
    expect(screen.getByText('首次自动读取，保存后固定；可重新获取。')).toBeInTheDocument()
    fireEvent.change(input, { target: { value: '手动浏览器标识' } })
    ua.mockReturnValue('Another Actual Browser/124.0')
    fireEvent.click(screen.getByRole('switch', { name: '启用 subhd' }))
    expect(input).toHaveValue('手动浏览器标识')
    fireEvent.change(input, { target: { value: '' } })
    fireEvent.click(screen.getByRole('switch', { name: '启用 subhd' }))
    expect(input).toHaveValue('')
    fireEvent.click(screen.getByRole('button', { name: '使用当前浏览器' }))
    expect(input).toHaveValue('Another Actual Browser/124.0')
  })

  it.each([{ user_agent: 'Saved Browser/120.0' }, { user_agent_configured: true }])('已有配置不自动覆盖 %j', async initial => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Current Browser/123.0')
    const onChange = vi.fn()
    const view = render(<ProviderEditor providers={{ subhd: { enabled: true, ...initial } }} onChange={onChange} />)
    view.rerender(<ProviderEditor providers={{ subhd: { enabled: false, ...initial } }} onChange={onChange} />)
    expect(screen.getByRole('textbox', { name: '浏览器 User-Agent' })).toHaveValue('user_agent' in initial ? initial.user_agent : '')
    expect(onChange).not.toHaveBeenCalled()
  })

  it('新增SubHD来源后自动填入当前值，不影响其他服务商', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Actual Browser/123.0')
    render(<Draft initial={{ opensubtitles: { enabled: true } }} />)
    expect(screen.queryByRole('textbox', { name: '浏览器 User-Agent' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('combobox', { name: '添加字幕来源' }))
    fireEvent.click(await screen.findByRole('option', { name: 'SubHD' }))
    fireEvent.click(screen.getByRole('button', { name: '添加' }))
    await waitFor(() => expect(screen.getByRole('textbox', { name: '浏览器 User-Agent' })).toHaveValue('Actual Browser/123.0'))
    expect(screen.getByRole('switch', { name: '启用 opensubtitles' })).toBeChecked()
  })

  it('自动读取只更新草稿，显式保存一次后重开仍固定，不自动提交或旋转', async () => {
    const ua = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Actual Browser/123.0')
    let config = { ...combinedConfig, providers: { subhd: { enabled: true } as ProviderConfig } }
    const fetch = connect((path, body) => {
      if (path === '/config') { if (body) config = { ...config, ...body }; return config }
      if (path === '/status') return { enabled: true, counts: {}, writes: 0 }
      if (path.startsWith('/catalog?')) return { items: [], total: 0, page: 1, page_size: 30, has_more: false, refreshing: false }
      throw new Error('意外请求 ' + path)
    })
    render(<App />)
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    const input = await screen.findByRole('textbox', { name: '浏览器 User-Agent' })
    await waitFor(() => expect(input).toHaveValue('Actual Browser/123.0'))
    expect(fetch.mock.calls.some(call => call[0] === '/config' && call[1]?.body)).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。'))
    const posts = fetch.mock.calls.filter(call => call[0] === '/config' && call[1]?.body)
    expect(posts).toHaveLength(1)
    expect(bodyOf(posts[0]).providers.subhd).toEqual({ enabled: true, user_agent: 'Actual Browser/123.0' })
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))
    ua.mockReturnValue('New Browser/130.0')
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    expect(await screen.findByRole('textbox', { name: '浏览器 User-Agent' })).toHaveValue('Actual Browser/123.0')
    expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.filter(call => call[0] === '/config' && call[1]?.body)).toHaveLength(1)
  })
})
