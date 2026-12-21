import { act, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { useJobWatch } from '../src/useJobWatch'
import { App } from '../src/App'
import { combinedConfig, connect, job, media, waitingChallenge, waitingJob } from './fixtures'
describe('异步完成链', () => {
  it('接受写入不刷新库存，只有completed后刷新', async () => {
    let current = job
    connect(() => [current])
    const finished = vi.fn()
    const { result } = renderHook(() => useJobWatch(finished))
    act(() => result.current.add(job.id, 'local'))
    await waitFor(() => expect(result.current.count).toBe(1))
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    expect(finished).not.toHaveBeenCalled()
    current = { ...job, state: 'completed' }
    await act(async () => { await result.current.refresh() })
    await waitFor(() => expect(finished).toHaveBeenCalledOnce())
    expect(result.current.count).toBe(0)
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledOnce()
  })
  it('AI完成后仍等海拉鲁ai_completed回写', async () => {
    let written = false
    connect(path => path === '/ai/jobs' ? [{ ...job, id: 'ai-1', state: 'completed' }] : written ? [{ ...job, key: 'ai:r1:success', kind: 'ai_completed', state: 'completed' }] : [])
    const finished = vi.fn()
    const { result } = renderHook(() => useJobWatch(finished))
    act(() => result.current.add('ai-1', 'ai', 'r1'))
    await act(async () => { await result.current.refresh() })
    expect(finished).not.toHaveBeenCalled()
    expect(result.current.count).toBe(1)
    written = true
    await act(async () => { await result.current.refresh() })
    await waitFor(() => expect(finished).toHaveBeenCalledOnce())
  })
  it('失败显示真实原因，清除跟踪但不显示成功', async () => {
    connect(() => [{ ...job, state: 'failed', error: '磁盘空间不足' }])
    const finished = vi.fn()
    const { result } = renderHook(() => useJobWatch(finished))
    act(() => result.current.add(job.id, 'local'))
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('磁盘空间不足'))
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    expect(result.current.count).toBe(0)
  })
})

it('人工验证任务执行结束仍未写入，不触发完成刷新', async () => {
  connect(path => path === '/jobs' ? [waitingJob()] : waitingChallenge())
  const finished = vi.fn()
  const { result } = renderHook(() => useJobWatch(finished))
  act(() => result.current.add(job.id, 'local'))
  await waitFor(() => expect(result.current.verificationId).toBe('c1'))
  expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  expect(result.current.count).toBe(1)
  expect(finished).not.toHaveBeenCalled()
  await act(async () => { await result.current.refresh() })
  expect(window.mpPluginBridge!.toast.info).not.toHaveBeenCalled()
})
it('跟踪本页任务时忽略队列中历史下载和后台验证', async () => {
  connect(path => path === '/jobs' ? [{ ...waitingJob(), id: 'history' }, { ...waitingJob(), kind: 'auto' }] : waitingChallenge())
  const { result } = renderHook(() => useJobWatch(vi.fn()))
  act(() => result.current.add(job.id, 'local'))
  await act(async () => { await result.current.refresh() })
  expect(result.current.verificationId).toBeUndefined()
  expect(window.mpPluginBridge!.toast.info).not.toHaveBeenCalled()
})
it('无待完成任务不读取队列', async () => {
  const fetch = connect(() => [])
  renderHook(() => useJobWatch(vi.fn()))
  await act(async () => {})
  expect(fetch).not.toHaveBeenCalled()
})

it('关闭队列回首页后继续等AI内部写回，完成只通知一次并刷新首页数据', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  try {
    let written = false
    let requestId = ''
    const item = { id: 'movie:watch', title: '测试电影', year: '2026', media_type: 'movie', target_count: 1, season_count: 0 }
    const fetch = connect((path, body) => {
      if (path === '/status') return { enabled: true, counts: {}, writes: written ? 1 : 0 }
      if (path === '/config') return combinedConfig
      if (path.startsWith('/catalog?')) return { items: [{ ...item, subtitle_count: written ? 1 : 0 }], total: 1, page: 1, page_size: 30, has_more: false, refreshing: false }
      if (path.startsWith('/catalog/targets?')) return { media: item, seasons: [], targets: [media] }
      if (path.startsWith('/subtitles?')) return { media, subtitles: [] }
      if (path === '/ai') { requestId = body!.request_id as string; return { job_id: 'ai-1', request_id: requestId, state: 'queued' } }
      if (path === '/ai/jobs') return [{ ...job, id: 'ai-1', kind: 'generate_subtitle', state: 'completed' }]
      if (path === '/jobs') return written ? [{ ...job, key: 'ai:' + requestId + ':success', kind: 'ai_completed', state: 'completed' }] : []
      throw new Error('意外请求 ' + path)
    })
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: '打开资源 测试电影' }))
    const generate = await screen.findByRole('button', { name: 'AI 生成' })
    await waitFor(() => expect(generate).toBeEnabled())
    fireEvent.click(generate)
    const submit = await screen.findByRole('button', { name: '生成字幕' })
    fireEvent.click(submit)
    const dialog = await screen.findByRole('dialog', { name: '队列与历史' })
    fireEvent.click(within(dialog).getByRole('button', { name: '关闭' }))
    fireEvent.click(screen.getByRole('button', { name: '返回媒体列表' }))
    await screen.findByRole('button', { name: '打开资源 测试电影' })
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    const reads = fetch.mock.calls.filter(call => call[0].startsWith('/catalog?')).length
    written = true
    await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('字幕任务已完成。'))
    await waitFor(() => expect(fetch.mock.calls.filter(call => call[0].startsWith('/catalog?')).length).toBeGreaterThan(reads))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.queryByText(/正在跟踪/)).not.toBeInTheDocument()
    const requests = fetch.mock.calls.length
    await act(async () => { await vi.advanceTimersByTimeAsync(8000) })
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledOnce()
    expect(fetch.mock.calls).toHaveLength(requests)
  } finally { vi.useRealTimers() }
})
