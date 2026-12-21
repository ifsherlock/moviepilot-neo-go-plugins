import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { CatalogHome } from '../src/components/CatalogHome'
import type { CatalogItem } from '../src/catalog'
import { connect } from './fixtures'
const item: CatalogItem = { id: 'movie:ui', title: '紧凑电影', year: '2026', media_type: 'movie', target_count: 1, season_count: 0 }
const query = { query: '', type: 'all' as const, page: 1, page_size: 30 }
const page = { items: [item], total: 1, page: 1, page_size: 30, has_more: false, refreshing: false }

describe('紧凑媒体首页', () => {
  it('字幕使用大图标三角折角，数量仅供悬停与无障碍读取且不拦截卡片点击', () => {
    const items = [{ ...item, subtitle_count: 2 }, { ...item, id: 'empty', title: '暂无字幕', subtitle_count: 0 }, { ...item, id: 'unknown', title: '尚未索引字幕' }]
    const props = { page: { ...page, items }, query, loading: false, refreshing: false, error: '', onSearch: vi.fn(), onRefresh: vi.fn(), onRetry: vi.fn(), onOpen: vi.fn() }
    const view = render(<CatalogHome {...props} />)
    const card = screen.getByRole('button', { name: '打开资源 紧凑电影' })
    const corner = within(card).getByRole('img', { name: '已有 2 份字幕' })
    expect(corner).toHaveAttribute('title', '已有 2 份字幕')
    expect(corner.textContent).toBe('')
    expect(corner.querySelector('svg')).toHaveAttribute('width', '18')
    expect(corner.querySelector('svg')).toHaveAttribute('height', '18')
    expect(corner.querySelector('svg')).toHaveAttribute('aria-hidden', 'true')
    expect(within(card).getByText(item.title)).toBeInTheDocument()
    expect(within(card).getByText(item.year)).toBeInTheDocument()
    expect(screen.queryByText('有字幕')).not.toBeInTheDocument()
    expect(within(screen.getByRole('button', { name: '打开资源 暂无字幕' })).queryByRole('img', { name: /已有.*份字幕/ })).not.toBeInTheDocument()
    expect(within(screen.getByRole('button', { name: '打开资源 尚未索引字幕' })).queryByRole('img', { name: /已有.*份字幕/ })).not.toBeInTheDocument()
    fireEvent.click(corner)
    expect(props.onOpen).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: item.id, subtitle_count: 2 }))
    view.rerender(<CatalogHome {...props} page={{ ...page, items: [{ ...item, subtitle_count: 12 }] }} />)
    expect(screen.getByRole('img', { name: '已有 12 份字幕' })).toHaveAttribute('title', '已有 12 份字幕')
    expect(screen.getByRole('img', { name: '已有 12 份字幕' }).textContent).toBe('')
    expect(screen.queryByRole('img', { name: '已有 2 份字幕' })).not.toBeInTheDocument()
    view.rerender(<CatalogHome {...props} page={{ ...page, items: [{ ...item, subtitle_count: 0 }] }} />)
    expect(screen.queryByRole('img', { name: /已有.*份字幕/ })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '打开资源 紧凑电影' }))
    expect(props.onOpen).toHaveBeenLastCalledWith(expect.objectContaining({ id: item.id, subtitle_count: 0 }))
  })
  it('搜索、筛选和全局操作共用工具条，不再重复标题和灰字说明', async () => {
    connect(path => path === '/status' ? { enabled: true, counts: {} } : page)
    render(<App />)
    await screen.findByRole('button', { name: '打开资源 紧凑电影' })
    const toolbar = screen.getByRole('search', { name: '媒体搜索与操作' })
    const results = screen.getByRole('region', { name: '媒体资源结果' })
    expect(toolbar.parentElement).toBe(results.parentElement)
    expect(results).not.toContainElement(toolbar)
    expect(results).toContainElement(screen.getByRole('button', { name: '打开资源 紧凑电影' }))
    expect(within(toolbar).getByLabelText('片名、剧名或文件关键词')).toBeInTheDocument()
    expect(within(toolbar).getByRole('combobox', { name: '类型' })).toBeInTheDocument()
    expect(within(toolbar).getByRole('button', { name: '搜索' })).toBeInTheDocument()
    for (const name of ['刷新媒体库清单', '高级目录浏览', '队列与历史', '插件设置']) {
      expect(within(toolbar).getByRole('button', { name })).toHaveAttribute('title', name)
      expect(screen.getAllByRole('button', { name })).toHaveLength(1)
    }
    expect(screen.queryByRole('heading', { name: '资源选择' })).not.toBeInTheDocument()
    expect(screen.queryByText('媒体资源')).not.toBeInTheDocument()
    expect(screen.queryByText('浏览已整理的媒体资源，点击资源选择季集并管理字幕。')).not.toBeInTheDocument()
  })
  it('后台更新只使用刷新按钮和隐藏状态，不展示整行提示', () => {
    const props = { page: { ...page, refreshing: true }, query, loading: false, refreshing: false, error: '', onSearch: vi.fn(), onRefresh: vi.fn(), onRetry: vi.fn(), onOpen: vi.fn() }
    const view = render(<CatalogHome {...props} />)
    const refresh = screen.getByRole('button', { name: '正在更新媒体库清单' })
    expect(refresh).toHaveAttribute('title', '正在更新媒体库清单')
    expect(refresh).toHaveAttribute('aria-busy', 'true')
    expect(refresh).toBeDisabled()
    const status = screen.getByRole('status')
    expect(status).toHaveClass('sr-only')
    expect(status).toHaveTextContent('正在更新媒体库清单，完成后自动显示资源。')
    expect(within(screen.getByRole('region', { name: '媒体资源结果' })).queryByRole('status')).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '打开资源 紧凑电影' })).toBeInTheDocument()
    view.rerender(<CatalogHome {...props} page={page} />)
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '刷新媒体库清单' })).toHaveAttribute('title', '刷新媒体库清单')
    expect(screen.getByRole('button', { name: '刷新媒体库清单' })).toHaveAttribute('aria-busy', 'false')
    expect(screen.getByRole('button', { name: '刷新媒体库清单' })).toBeEnabled()
  })
  it('仍可用快捷键聚焦搜索并提交关键词', () => {
    const onSearch = vi.fn()
    render(<CatalogHome page={page} query={query} loading={false} refreshing={false} error="" onSearch={onSearch} onRefresh={vi.fn()} onRetry={vi.fn()} onOpen={vi.fn()} />)
    fireEvent.keyDown(document.body, { key: '/' })
    const input = screen.getByLabelText('片名、剧名或文件关键词')
    expect(input).toHaveFocus()
    fireEvent.change(input, { target: { value: ' 紧凑 ' } })
    fireEvent.click(screen.getByRole('button', { name: '搜索' }))
    expect(onSearch).toHaveBeenCalledWith({ ...query, query: '紧凑' })
  })
})
