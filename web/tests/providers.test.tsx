import { useState } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { ProviderEditor } from '../src/components/ProviderEditor'
import type { ProviderConfig } from '../src/types'
import { bodyOf, combinedConfig, connect } from './fixtures'

function Draft({ initial }: { initial: Record<string, ProviderConfig> }) {
  const [providers, setProviders] = useState(initial)
  return <ProviderEditor providers={providers} onChange={setProviders} />
}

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
