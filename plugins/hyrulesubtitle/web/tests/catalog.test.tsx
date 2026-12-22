import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { loadCatalog, loadTargets } from '../src/catalog'
import { MediaBrowser } from '../src/components/MediaBrowser'
import type { CatalogItem, CatalogPage } from '../src/catalog'
import { bodyOf, connect, combinedConfig, job, media } from './fixtures'
const item: CatalogItem = { id: 'tv:123', title: '测试剧集', year: '2026', media_type: 'tv', target_count: 2, season_count: 2 }
const ready = { state: 'ready', refreshing: false, media_count: 1, target_count: 2 }
const page: CatalogPage = { items: [item], total: 1, page: 1, page_size: 30, has_more: false, refreshing: false, indexed_at: '2026-12-19T00:00:00Z' }
const targets = [1, 2].map(season => ({ ...media, path: '/tv/Show.S0' + season + 'E01.mkv', name: '第' + season + '季第1集.mkv', season, episode: 1, size: 1000 }))
function base(path: string): unknown {
  if (path === '/status') return { enabled: true, counts: { queued: 0, running: 0 }, writes: 0 }
  if (path === '/config') return combinedConfig
  if (path.startsWith('/catalog/targets?')) return { media: item, seasons: [1, 2], targets }
  if (path.startsWith('/catalog?')) return page
  if (path.startsWith('/subtitles?')) return { media: targets[1], subtitles: [] }
  if (path === '/jobs') return [job]
  throw new Error('意外请求 ' + path)
}
describe('原版媒体列表入口', () => {
  it('按集显示外挂字幕，刷新后更新标记，点击才读取该集库存', async () => {
    let counts = [2, 0]
    const fetch = connect(path => path.startsWith('/catalog/targets?')
      ? { media: { ...item, subtitle_count: 2 }, seasons: [1, 2], targets: targets.map((t, i) => ({ ...t, subtitle_count: counts[i] })) }
      : base(path))
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: '打开资源 测试剧集' }))
    const first = await screen.findByRole('button', { name: '查看字幕 第1季第1集.mkv' })
    const second = screen.getByRole('button', { name: '查看字幕 第2季第1集.mkv' })
    expect(first).toHaveAttribute('title', '已有 2 份外挂字幕')
    expect(second).toHaveAttribute('title', '暂无外挂字幕')
    expect(first.querySelector('svg')?.innerHTML).not.toBe(second.querySelector('svg')?.innerHTML)
    counts = [0, 2]
    fireEvent.click(screen.getByRole('button', { name: '刷新列表' }))
    await waitFor(() => expect(screen.getByTitle('已有 2 份外挂字幕')).toHaveAccessibleName('查看字幕 第2季第1集.mkv'))
    expect(fetch.mock.calls.some(([path]) => path.startsWith('/subtitles?'))).toBe(false)
    fireEvent.click(screen.getByTitle('暂无外挂字幕'))
    expect(await screen.findByText('这个媒体暂无字幕')).toBeInTheDocument()
    const inventory = fetch.mock.calls.find(([path]) => path.startsWith('/subtitles?'))
    expect(new URL(inventory![0], 'http://local').searchParams.get('path')).toBe(targets[0].path)
  })
  it('首页只读取真实资源，点击后选季并打开操作弹窗', async () => {
    const fetch = connect(base)
    render(<App />)
    const card = await screen.findByRole('button', { name: '打开资源 测试剧集' })
    expect(fetch.mock.calls.map(call => call[0]).sort()).toEqual(['/catalog?query=&type=all&page=1&page_size=30', '/status'].sort())
    expect(screen.queryByRole('button', { name: '上传并生成预览' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '生成字幕' })).not.toBeInTheDocument()
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    fireEvent.click(card)
    fireEvent.click(await screen.findByRole('radio', { name: '第 2 季' }))
    expect(screen.getByRole('checkbox', { name: '选择 第2季第1集.mkv' })).toBeInTheDocument()
    expect(screen.queryByRole('checkbox', { name: '选择 第1季第1集.mkv' })).not.toBeInTheDocument()
    expect(fetch.mock.calls.some(call => call[0] === '/catalog/targets?id=tv%3A123')).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: '上传字幕' }))
    const dialog = await screen.findByRole('dialog', { name: '上传字幕' })
    expect(await within(dialog).findByRole('button', { name: '上传并生成预览' })).toBeDisabled()
    expect(within(dialog).getByText('ZIP / RAR / 7z', { exact: false })).toBeInTheDocument()
    fireEvent.click(within(dialog).getByRole('button', { name: '关闭' }))
    fireEvent.click(screen.getByRole('button', { name: '返回媒体列表' }))
    expect(screen.getByRole('button', { name: '打开资源 测试剧集' })).toBeInTheDocument()
  })
  it('无资源时显示真实空态', async () => {
    connect(path => path.startsWith('/catalog?') ? { ...page, items: [], total: 0, refreshing: false } : base(path))
    render(<App />)
    expect(await screen.findByText('暂无媒体资源')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /打开资源/ })).not.toBeInTheDocument()
  })
  it('索引失败显示后端原因，不伪装为空资源', async () => {
    connect(path => path.startsWith('/catalog?') ? { ...page, items: [], total: 0, refreshing: false, error: '媒体根目录无读取权限' } : base(path))
    render(<App />)
    expect(await screen.findByRole('alert')).toHaveTextContent('媒体根目录无读取权限')
    expect(screen.queryByText('暂无媒体资源')).not.toBeInTheDocument()
  })
  it('目录缺失使用精炼空态和折叠详情，重试后恢复', async () => {
    let broken = true
    connect(path => path === '/catalog/refresh' ? ready : path.startsWith('/catalog?') && broken ? { ...page, items: [], total: 0, error: 'SDK error: ' + JSON.stringify({ message: 'open /config/strm: no such file or directory' }) } : base(path))
    render(<App />)
    const state = await screen.findByRole('alert')
    expect(state).toHaveTextContent('所需目录或文件不存在，请检查目录映射后重试。')
    expect(state).not.toHaveTextContent('权限')
    expect(state).not.toHaveTextContent('{')
    expect(state.querySelector('details')).not.toHaveAttribute('open')
    fireEvent.click(within(state).getByText('查看详情'))
    expect(state.querySelector('details')).toHaveAttribute('open')
    expect(state).toHaveTextContent('/config/strm')
    broken = false
    fireEvent.click(within(state).getByRole('button', { name: '重试' }))
    expect(await screen.findByRole('button', { name: '打开资源 测试剧集' })).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
  it('索引失败重试会显式重建索引，完成后自动恢复资源', async () => {
    vi.useFakeTimers()
    try {
      let scanning = false
      let scanReads = 0
      const fetch = connect(path => {
        if (path === '/catalog/refresh') { scanning = true; return { ...ready, state: 'queued', refreshing: true } }
        if (path.startsWith('/catalog?')) {
          if (!scanning) return { ...page, items: [], total: 0, error: '索引扫描失败' }
          return ++scanReads === 1 ? { ...page, items: [], total: 0, refreshing: true } : page
        }
        return base(path)
      })
      render(<App />)
      await act(async () => { await vi.advanceTimersByTimeAsync(1) })
      expect(screen.getByRole('alert')).toHaveTextContent('索引扫描失败')
      await act(async () => { fireEvent.click(screen.getByRole('button', { name: '重试' })); await vi.advanceTimersByTimeAsync(1) })
      expect(fetch.mock.calls.filter(call => call[0] === '/catalog/refresh')).toHaveLength(1)
      expect(screen.getByRole('status')).toHaveTextContent('正在更新媒体库清单')
      await act(async () => { await vi.advanceTimersByTimeAsync(4001) })
      expect(screen.getByRole('button', { name: '打开资源 测试剧集' })).toBeInTheDocument()
      expect(screen.queryByRole('alert')).not.toBeInTheDocument()
      await act(async () => { await vi.advanceTimersByTimeAsync(8000) })
      expect(scanReads).toBe(2)
    } finally { vi.useRealTimers() }
  })
  it('纯读取失败只重发GET，不触发媒体库重建', async () => {
    let broken = true
    const fetch = connect(path => {
      if (path.startsWith('/catalog?') && broken) throw new Error('连接超时')
      return base(path)
    })
    render(<App />)
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('连接超时')
    broken = false
    fireEvent.click(within(alert).getByRole('button', { name: '重试' }))
    await screen.findByRole('button', { name: '打开资源 测试剧集' })
    expect(fetch.mock.calls.filter(call => call[0].startsWith('/catalog?'))).toHaveLength(2)
    expect(fetch.mock.calls.some(call => call[0] === '/catalog/refresh')).toBe(false)
  })
  it('首次后台扫描结束后自动显示资源', async () => {
    vi.useFakeTimers()
    try {
      let reads = 0
      connect(path => path.startsWith('/catalog?') ? ++reads === 1 ? { ...page, items: [], total: 0, refreshing: true } : page : base(path))
      render(<App />)
      await act(async () => { await vi.advanceTimersByTimeAsync(1) })
      expect(screen.getByRole('status')).toHaveTextContent('正在更新媒体库清单')
      expect(screen.queryByText('暂无媒体资源')).not.toBeInTheDocument()
      await act(async () => { await vi.advanceTimersByTimeAsync(4001) })
      expect(screen.getByRole('button', { name: '打开资源 测试剧集' })).toBeInTheDocument()
      await act(async () => { await vi.advanceTimersByTimeAsync(8000) })
      expect(reads).toBe(2)
      expect(window.mpPluginBridge!.toast.info).not.toHaveBeenCalled()
      expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    } finally { vi.useRealTimers() }
  })
  it('POST刷新后的旧数据会继续轮询，直到新索引完成', async () => {
    vi.useFakeTimers()
    try {
      let scanning = false
      let reads = 0
      const fetch = connect(path => {
        if (path === '/catalog/refresh') { scanning = true; return { ...ready, state: 'queued', refreshing: true } }
        if (path.startsWith('/catalog?') && scanning) return ++reads === 1 ? { ...page, refreshing: true } : { ...page, items: [{ ...item, title: '新增资源' }] }
        return base(path)
      })
      render(<App />)
      await act(async () => { await vi.advanceTimersByTimeAsync(1) })
      await act(async () => { fireEvent.click(screen.getByRole('button', { name: '刷新媒体库清单' })); await vi.advanceTimersByTimeAsync(1) })
      expect(screen.getByRole('button', { name: '打开资源 测试剧集' })).toBeInTheDocument()
      await act(async () => { await vi.advanceTimersByTimeAsync(4001) })
      expect(screen.getByRole('button', { name: '打开资源 新增资源' })).toBeInTheDocument()
      expect(fetch.mock.calls.filter(call => call[0] === '/catalog/refresh')).toHaveLength(1)
      await act(async () => { await vi.advanceTimersByTimeAsync(8000) })
      expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledExactlyOnceWith('已请求刷新媒体库清单。')
      expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    } finally { vi.useRealTimers() }
  })
  it('HTTP成功但索引提交失败时显示错误', async () => {
    connect(path => path === '/catalog/refresh' ? { ...ready, state: 'error', error: '任务队列已满' } : base(path))
    render(<App />)
    await screen.findByRole('button', { name: '打开资源 测试剧集' })
    fireEvent.click(screen.getByRole('button', { name: '刷新媒体库清单' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('任务队列已满'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByText('已请求刷新媒体库清单。')).not.toBeInTheDocument()
  })
  it('片名、类型和页码使用后端原字段', async () => {
    const fetch = connect(path => path.startsWith('/catalog?') ? { ...page, page: Number(new URL(path, 'http://local').searchParams.get('page')), has_more: true } : base(path))
    render(<App />)
    await screen.findByRole('button', { name: '打开资源 测试剧集' })
    fireEvent.change(screen.getByLabelText('片名、剧名或文件关键词'), { target: { value: ' 测试 ' } })
    fireEvent.keyDown(screen.getByRole('combobox', { name: '类型' }), { key: 'ArrowDown' })
    fireEvent.click(await screen.findByRole('option', { name: '剧集' }))
    fireEvent.click(screen.getByRole('button', { name: '搜索' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/catalog?query=%E6%B5%8B%E8%AF%95&type=tv&page=1&page_size=30')).toBe(true))
    fireEvent.click(await screen.findByRole('button', { name: '下一页' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/catalog?query=%E6%B5%8B%E8%AF%95&type=tv&page=2&page_size=30')).toBe(true))
  })
  it('设置独立打开、统一保存，空密钥保留且重读配置', async () => {
    let config = { ...combinedConfig, enabled: false }
    const fetch = connect((path, body) => {
      if (path === '/status') return { enabled: false, counts: { running: 0 } }
      if (path === '/config') { if (body) config = { ...config, ...body }; return config }
      return base(path)
    })
    render(<App />)
    expect(await screen.findByText('字幕业务当前已停用，请点右上角「插件设置」开启。')).toBeInTheDocument()
    expect(fetch.mock.calls.some(call => call[0] === '/config')).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    const enabled = await screen.findByRole('switch', { name: '启用字幕业务' })
    fireEvent.click(enabled)
    fireEvent.change(screen.getByLabelText('方案名称'), { target: { value: 'profile-b' } })
    expect(screen.getAllByRole('button', { name: '保存配置' })).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。'))
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument())
    const posts = fetch.mock.calls.filter(call => call[0] === '/config' && call[1]?.body)
    expect(posts).toHaveLength(1)
    expect(bodyOf(posts[0])).toMatchObject({ enabled: true, ai: { profiles: [expect.objectContaining({ name: 'profile-b' })] }, providers: { opensubtitles: { api_key: '' } } })
    expect(bodyOf(posts[0]).providers.opensubtitles).not.toHaveProperty('api_key_configured')
    expect(fetch.mock.calls.filter(call => call[0] === '/config' && !call[1]?.body)).toHaveLength(2)
    fireEvent.click(within(screen.getByRole('dialog', { name: '插件设置' })).getByRole('button', { name: '关闭' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText('字幕业务当前已停用，请点右上角「插件设置」开启。')).not.toBeInTheDocument()
  })
  it('关闭设置须确认丢弃未保存草稿', async () => {
    connect(base)
    render(<App />)
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    fireEvent.change(await screen.findByLabelText('方案名称'), { target: { value: 'unsaved' } })
    fireEvent.click(within(screen.getByRole('dialog', { name: '插件设置' })).getByRole('button', { name: '关闭' }))
    expect(await screen.findByText('放弃未保存的更改？')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '继续编辑' }))
    expect(screen.getByLabelText('方案名称')).toHaveValue('unsaved')
    fireEvent.click(within(screen.getByRole('dialog', { name: '插件设置' })).getByRole('button', { name: '关闭' }))
    fireEvent.click(await screen.findByRole('button', { name: '放弃更改' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '插件设置' }))
    expect(await screen.findByLabelText('方案名称')).toHaveValue('默认识别')
  })
  it('统一媒体列表使用catalog协议及类型筛选', async () => {
    const fetch = connect(base)
    const result = await loadCatalog({ query: '', type: 'tv', page: 1, page_size: 30 })
    expect(result).toEqual(page)
    expect(fetch.mock.calls[0][0]).toBe('/catalog?query=&type=tv&page=1&page_size=30')
    expect(await loadTargets(item)).toMatchObject({ media: item, seasons: [1, 2], targets })
    render(<App />)
    await screen.findByRole('button', { name: '打开资源 测试剧集' })
    expect(screen.getByRole('combobox', { name: '类型' })).toBeEnabled()
    expect(fetch.mock.calls.some(call => call[0].startsWith('/media?'))).toBe(false)
  })
  it('高级浏览先读取映射，从真实媒体库根加载文件', async () => {
    const fetch = connect(path => path === '/directories' ? [{ name: '剧集库', storage: 'local', library_path: '/library/tv', library_storage: 'local' }] : [])
    render(<MediaBrowser selected={[]} onSelect={() => {}} revision={0} />)
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/media?storage=local&path=%2Flibrary%2Ftv')).toBe(true))
    expect(fetch.mock.calls[0][0]).toBe('/directories')
    expect(fetch.mock.calls.some(call => /path=(?:%2F|\/)$/i.test(call[0]))).toBe(false)
    expect(screen.getByRole('button', { name: '上一级目录' })).toBeDisabled()
  })
})
