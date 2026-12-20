import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { catalogQueryClient, useCatalog, useCatalogTargets } from '../src/catalogQueries'
import type { CatalogItem, CatalogQuery } from '../src/catalog'
import { connect, media } from './fixtures'

const item: CatalogItem = { id: 'movie:cache', title: '缓存电影', year: '2026', media_type: 'movie', target_count: 1, season_count: 0 }
const query: CatalogQuery = { query: '', type: 'all', page: 1, page_size: 30 }
const page = { items: [item], total: 60, page: 1, page_size: 30, has_more: true, refreshing: false }
const detail = { media: item, seasons: [], targets: [{ ...media, name: '缓存电影.mkv' }] }
function base(path: string) {
  if (path === '/status') return { enabled: true, counts: {} }
  if (path.startsWith('/catalog/targets?')) return detail
  if (path.startsWith('/subtitles?')) return { media, subtitles: [] }
  if (path.startsWith('/catalog?')) {
    const n = Number(new URL(path, 'http://local').searchParams.get('page'))
    return { ...page, page: n, items: [{ ...item, title: n === 1 ? item.title : '第二页电影' }] }
  }
  throw new Error('意外请求 ' + path)
}

describe('iframe 内媒体缓存', () => {
  it('翻页返回直接显示缓存卡片且不重复请求，也不访问浏览器存储', async () => {
    vi.spyOn(window, 'sessionStorage', 'get').mockImplementation(() => { throw new DOMException('opaque origin', 'SecurityError') })
    vi.spyOn(window, 'localStorage', 'get').mockImplementation(() => { throw new DOMException('opaque origin', 'SecurityError') })
    const fetch = connect(base)
    render(<App />)
    await screen.findByRole('button', { name: '打开资源 缓存电影' })
    fireEvent.click(screen.getByRole('button', { name: '下一页' }))
    await screen.findByRole('button', { name: '打开资源 第二页电影' })
    fireEvent.click(screen.getByRole('button', { name: '上一页' }))
    expect(screen.getByRole('button', { name: '打开资源 缓存电影' })).toBeInTheDocument()
    expect(screen.queryByLabelText('正在读取媒体资源')).not.toBeInTheDocument()
    expect(fetch.mock.calls.filter(call => call[0].startsWith('/catalog?'))).toHaveLength(2)
  })

  it('离开详情再进入命中新鲜数据，过期后台更新期间仍显示媒体行', async () => {
    const fetch = connect(base)
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: '打开资源 缓存电影' }))
    await screen.findByRole('checkbox', { name: '选择 缓存电影.mkv' })
    fireEvent.click(screen.getByRole('button', { name: '返回媒体列表' }))
    fireEvent.click(screen.getByRole('button', { name: '打开资源 缓存电影' }))
    expect(screen.getByRole('checkbox', { name: '选择 缓存电影.mkv' })).toBeInTheDocument()
    expect(fetch.mock.calls.filter(call => call[0].startsWith('/catalog/targets?'))).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: '返回媒体列表' }))
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 15_001)
    let finish!: (value: unknown) => void
    const staleFetch = connect(path => path.startsWith('/catalog/targets?') ? new Promise(resolve => { finish = resolve }) : base(path))
    fireEvent.click(screen.getByRole('button', { name: '打开资源 缓存电影' }))
    expect(screen.getByRole('checkbox', { name: '选择 缓存电影.mkv' })).toBeInTheDocument()
    await act(async () => { finish(detail) })
    fireEvent.click(screen.getByRole('button', { name: '返回媒体列表' }))
    expect(screen.getByRole('button', { name: '打开资源 缓存电影' })).toBeInTheDocument()
    expect(screen.queryByLabelText('正在读取媒体资源')).not.toBeInTheDocument()
    await waitFor(() => expect(staleFetch.mock.calls.filter(call => call[0].startsWith('/catalog?'))).toHaveLength(1))
  })

  it('15秒后保留旧卡片并后台更新，失败可见且下次进入立即重试', async () => {
    connect(() => page)
    const first = renderHook(() => useCatalog(query))
    await waitFor(() => expect(first.result.current.data).toEqual(page))
    first.unmount()
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 15_001)
    let fail!: (error: Error) => void
    const failedFetch = connect(() => new Promise((_resolve, reject) => { fail = reject }))
    const second = renderHook(() => useCatalog(query))
    expect(second.result.current.data).toEqual(page)
    expect(second.result.current.loading).toBe(true)
    await act(async () => { fail(new Error('索引暂时不可用')) })
    await waitFor(() => expect(second.result.current.error).toContain('索引暂时不可用'))
    expect(second.result.current.data).toEqual(page)
    expect(failedFetch).toHaveBeenCalledTimes(1)
    second.unmount()
    const recovered = { ...page, items: [{ ...item, title: '后台已更新' }] }
    const fetch = connect(() => recovered)
    const third = renderHook(() => useCatalog(query))
    await waitFor(() => expect(third.result.current.data).toEqual(recovered))
    expect(third.result.current.error).toBe('')
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('索引错误不被保存为成功数据，重新进入会再次读取', async () => {
    connect(() => ({ ...page, error: '目录不可用' }))
    const failed = renderHook(() => useCatalog(query))
    await waitFor(() => expect(failed.result.current.error).toContain('目录不可用'))
    expect(failed.result.current.data).toBeUndefined()
    failed.unmount()
    const fetch = connect(() => page)
    const recovered = renderHook(() => useCatalog(query))
    await waitFor(() => expect(recovered.result.current.data).toEqual(page))
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('手动刷新使其他已缓存页和详情失效，返回时立即重取', async () => {
    let version = 0
    const fetch = connect(path => {
      if (path === '/catalog/refresh') { version++; return { state: 'ready', refreshing: false } }
      const value = base(path)
      return path.startsWith('/catalog?') && version ? { ...value, items: [{ ...item, title: '刷新后的电影' }] } : value
    })
    const cached = renderHook(() => ({ list: useCatalog({ ...query, page: 2 }), detail: useCatalogTargets(item) }))
    await waitFor(() => expect(cached.result.current.detail.data).toEqual(detail))
    await waitFor(() => expect(cached.result.current.list.data?.page).toBe(2))
    cached.unmount()
    render(<App />)
    await screen.findByRole('button', { name: '打开资源 缓存电影' })
    fireEvent.click(screen.getByRole('button', { name: '刷新媒体库清单' }))
    await screen.findByRole('button', { name: '打开资源 刷新后的电影' })
    fireEvent.click(screen.getByRole('button', { name: '下一页' }))
    await waitFor(() => expect(fetch.mock.calls.filter(call => call[0].includes('page=2'))).toHaveLength(2))
    const targets = renderHook(() => useCatalogTargets(item))
    await waitFor(() => expect(targets.result.current.loading).toBe(false))
    expect(fetch.mock.calls.filter(call => call[0].startsWith('/catalog/targets?'))).toHaveLength(2)
  })

  it('闲置5分钟后清理查询', async () => {
    vi.useFakeTimers()
    try {
      connect(() => page)
      const view = renderHook(() => useCatalog(query))
      await act(async () => { await vi.advanceTimersByTimeAsync(1) })
      expect(view.result.current.data).toEqual(page)
      view.unmount()
      await vi.advanceTimersByTimeAsync(5 * 60_000)
      expect(catalogQueryClient.getQueryCache().getAll()).toHaveLength(0)
    } finally { vi.useRealTimers() }
  })
})
