import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { App } from '../src/App'
import { bodyOf, combinedConfig, connect } from './fixtures'

describe('海拉鲁统一设置', () => {
  it('只有一个侧栏开关，一次保存基础业务及嵌套AI方案，密钥留空保留', async () => {
    let config = combinedConfig
    const fetch = connect((path, body) => {
      if (path === '/config') {
        if (body) config = { ...config, ...body }
        return config
      }
      if (path === '/status') return { enabled: true, counts: {}, writes: 0 }
      if (path.startsWith('/catalog?')) return { items: [], total: 0, page: 1, page_size: 30, has_more: false, refreshing: false }
      throw new Error('意外请求 ' + path)
    })
    render(<App />)
    await screen.findByText('暂无媒体资源')
    expect(fetch.mock.calls.some(call => call[0] === '/config' || call[0].startsWith('/ai/'))).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    const sidebar = await screen.findByRole('switch', { name: '在侧边栏显示' })
    expect(screen.getAllByRole('switch', { name: '在侧边栏显示' })).toHaveLength(1)
    expect(screen.getByLabelText('CPU 线程上限')).toHaveAttribute('readonly')
    expect(screen.getByLabelText('工作进程数')).toHaveAttribute('readonly')
    expect(screen.getByLabelText('队列容量')).toHaveAttribute('readonly')
    fireEvent.click(sidebar)
    fireEvent.change(screen.getByLabelText('方案名称'), { target: { value: '统一识别方案' } })
    fireEvent.click(screen.getByRole('switch', { name: '启用 AI 字幕' }))
    expect(screen.getByRole('switch', { name: '启用字幕业务' })).toBeChecked()
    expect(screen.getAllByRole('button', { name: '保存配置' })).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。'))
    const posts = fetch.mock.calls.filter(call => call[0] === '/config' && call[1]?.body)
    expect(posts).toHaveLength(1)
    expect(bodyOf(posts[0])).toMatchObject({ enabled: true, show_sidebar: false, providers: { opensubtitles: { api_key: '' } }, ai: { enabled: false, profiles: [expect.objectContaining({ name: '统一识别方案', transcription: expect.objectContaining({ api_key: '' }) })] } })
    expect(bodyOf(posts[0]).ai).not.toHaveProperty('show_sidebar')
    expect(bodyOf(posts[0]).ai.profiles[0].transcription).not.toHaveProperty('api_key_configured')
    expect(fetch.mock.calls.filter(call => call[0] === '/config' && !call[1]?.body)).toHaveLength(2)
    expect(screen.getByRole('switch', { name: '启用字幕业务' })).toBeChecked()
    expect(screen.getByRole('switch', { name: '在侧边栏显示' })).not.toBeChecked()
  })

  it('旧配置没有ai分区时显示精炼错误，可重试而不崩溃', async () => {
    connect(path => path === '/config' ? { ...combinedConfig, ai: undefined } : path === '/status' ? { enabled: true, counts: {}, writes: 0 } : { items: [], total: 0, page: 1, page_size: 30, has_more: false })
    render(<App />)
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('配置格式错误')
    expect(screen.getByRole('button', { name: '重试' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument()
  })
})
