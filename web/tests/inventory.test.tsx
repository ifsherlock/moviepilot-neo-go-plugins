import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { Inventory } from '../src/components/Inventory'
import { JobsPanel } from '../src/components/JobsPanel'
import { bodyOf, connect, toastMock, media } from './fixtures'
const entry = { name: 'Film.chs.srt', path: '/movies/Film.chs.srt', storage: 'local', size: 25, mod_time: 1797638400, is_dir: false }
describe('真实库存写操作', () => {
  it('只在明确确认后删除指定字幕，再重读库存', async () => {
    let deleted = false
    const fetch = connect(path => {
      if (path.startsWith('/subtitles?')) return { media, subtitles: deleted ? [] : [entry] }
      if (path === '/subtitles/delete') { deleted = true; return { deleted: [entry.path] } }
      throw new Error('意外接口 ' + path)
    })
    const changed = vi.fn()
    render(<Inventory media={[media]} revision={0} onChanged={changed} />)
    fireEvent.click(await screen.findByRole('button', { name: '删除字幕 Film.chs.srt' }))
    expect(screen.getByText('媒体视频和其他字幕均保留。')).toBeInTheDocument()
    expect(fetch.mock.calls.some(call => call[0] === '/subtitles/delete')).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: '确认删除字幕' }))
    await waitFor(() => expect(changed).toHaveBeenCalledOnce())
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/subtitles/delete')!)).toEqual({ media, path: entry.path, default: false })
    expect(await screen.findByText('这个媒体暂无字幕')).toBeInTheDocument()
  })
  it('默认标记通过POST提交，接口成功后刷新名称', async () => {
    let marked = false
    const fetch = connect(path => {
      if (path.startsWith('/subtitles?')) return { media, subtitles: [marked ? { ...entry, name: 'Film.chs.default.srt', path: '/movies/Film.chs.default.srt' } : entry] }
      marked = true; return { updated: true }
    })
    render(<Inventory media={[media]} revision={0} />)
    fireEvent.click(await screen.findByRole('button', { name: '设为默认 Film.chs.srt' }))
    fireEvent.click(screen.getByRole('button', { name: '设为默认字幕' }))
    await screen.findByRole('button', { name: '取消默认 Film.chs.default.srt' })
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/subtitles/default')!)).toEqual({ media, path: entry.path, default: true })
    fireEvent.click(screen.getByRole('button', { name: '取消默认 Film.chs.default.srt' }))
    fireEvent.click(screen.getByRole('button', { name: '取消默认标记' }))
    await waitFor(() => expect(fetch.mock.calls.filter(call => call[0] === '/subtitles/default')).toHaveLength(2))
    expect(bodyOf(fetch.mock.calls.filter(call => call[0] === '/subtitles/default')[1]).default).toBe(false)
  })
  it('删除失败在确认框显示后端原因，不伪报成功', async () => {
    window.mpPluginBridge = { toast: toastMock(), fetch: vi.fn(async (path: string) => path.startsWith('/subtitles?') ? { status: 200, text: async () => JSON.stringify({ media, subtitles: [entry] }) } : { status: 502, text: async () => JSON.stringify({ success: false, message: '存储不允许删除' }) }) } as never
    render(<Inventory media={[media]} revision={0} />)
    fireEvent.click(await screen.findByRole('button', { name: '删除字幕 Film.chs.srt' }))
    fireEvent.click(screen.getByRole('button', { name: '确认删除字幕' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('存储不允许删除')
    expect(screen.queryByText('所选字幕已删除，库存已刷新。')).not.toBeInTheDocument()
  })
  it('VobSub删除说明成对处理，避免单文件默认改名破坏配对', async () => {
    connect(() => ({ media, subtitles: [{ ...entry, name: 'Film.chs.idx', path: '/movies/Film.chs.idx' }] }))
    render(<Inventory media={[media]} revision={0} />)
    fireEvent.click(await screen.findByRole('button', { name: '删除字幕 Film.chs.idx' }))
    expect(screen.getByText(/若后端识别为 VobSub/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '设为默认 Film.chs.idx' })).not.toBeInTheDocument()
  })
})
it('历史恢复使用写入记录id，确认成功后重读历史', async () => {
  const record = { id: 'write-1', media, path: entry.path, source: 'upload', state: 'written', hash: 'hash', created_at: '2026-12-19T00:00:00Z' }
  const fetch = connect(path => path === '/history' ? [record] : path === '/restore' ? { ...record, state: 'restored' } : [])
  const changed = vi.fn()
  render(<JobsPanel revision={0} active onChanged={changed} />)
  fireEvent.click(screen.getByRole('radio', { name: '写入历史' }))
  fireEvent.click(await screen.findByRole('button', { name: '恢复备份 ' + entry.path }))
  expect(fetch.mock.calls.some(call => call[0] === '/restore')).toBe(false)
  fireEvent.click(screen.getByRole('button', { name: '确认恢复备份' }))
  await waitFor(() => expect(changed).toHaveBeenCalledOnce())
  expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/restore')!)).toEqual({ id: 'write-1' })
  expect(fetch.mock.calls.filter(call => call[0] === '/history').length).toBeGreaterThanOrEqual(2)
})
