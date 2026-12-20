import { act, fireEvent, render, renderHook, screen, waitFor, within } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { ApiError } from '../src/api'
import { App } from '../src/App'
import { useJobWatch } from '../src/useJobWatch'
import { combinedConfig, connect, job, media, waitingChallenge, waitingJob } from './fixtures'

it('外部已恢复验证时自动跟踪续任务，不把原attempt当作完成', async () => {
  const initial = waitingChallenge()
  let current = initial
  let completed = false
  connect(path => path === '/jobs' ? [waitingJob(initial), { ...job, id: 'next-1', state: completed ? 'completed' : 'queued' }] : current)
  const finished = vi.fn()
  const { result } = renderHook(() => useJobWatch(finished))
  act(() => result.current.add(job.id, 'local'))
  await waitFor(() => expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledOnce())
  current = { ...initial, status: 'queued', continuation_job_id: 'next-1' }
  await act(async () => { await result.current.refresh() })
  expect(finished).not.toHaveBeenCalled()
  expect(result.current.count).toBe(1)
  completed = true
  await act(async () => { await result.current.refresh() })
  await waitFor(() => expect(finished).toHaveBeenCalledOnce())
  expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledOnce()
  expect(result.current.count).toBe(0)
})

it.each(['cancelled', 'expired', 'missing'])('原等待验证%s后结束跟踪，无写入成功提示', async status => {
  const initial = waitingChallenge()
  connect(path => {
    if (path === '/jobs') return [waitingJob(initial)]
    if (status === 'missing') throw new ApiError(path, 404, '不存在')
    return { ...initial, status }
  })
  const finished = vi.fn()
  const { result } = renderHook(() => useJobWatch(finished))
  act(() => result.current.add(job.id, 'local'))
  await waitFor(() => expect(finished).toHaveBeenCalledOnce())
  expect(result.current.count).toBe(0)
  expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  if (status !== 'cancelled') expect(window.mpPluginBridge!.toast.error).toHaveBeenCalled()
})

it('状态接口暂时失败保留跟踪并报告错误，重试后继续', async () => {
  let unavailable = true
  const initial = waitingChallenge()
  connect(path => {
    if (path === '/jobs') return [waitingJob(initial)]
    if (unavailable) throw new ApiError(path, 503, '验证状态服务不可用')
    return initial
  })
  const finished = vi.fn()
  const { result } = renderHook(() => useJobWatch(finished))
  act(() => result.current.add(job.id, 'local'))
  await waitFor(() => expect(result.current.error).toContain('验证状态服务不可用'))
  expect(result.current.count).toBe(1)
  expect(finished).not.toHaveBeenCalled()
  unavailable = false
  await act(async () => { await result.current.refresh() })
  expect(result.current.error).toBe('')
  expect(result.current.count).toBe(1)
})

it('下载入口完成公众号验证后切续任务，关闭队列仍跟踪，完成只刷新和通知一次', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  try {
    let resumed = false, written = false
    const initial = waitingChallenge()
    const item = { id: 'movie:verify', title: '测试电影', year: '2026', media_type: 'movie', target_count: 1, season_count: 0 }
    const candidate = { id: 's1', title: '匹配字幕', provider: 'subhd', language: 'chs', format: 'srt', download_url: 'https://example.invalid/a/1' }
    const fetch = connect(path => {
      if (path === '/status') return { enabled: true, counts: {}, writes: written ? 1 : 0 }
      if (path === '/config') return combinedConfig
      if (path.startsWith('/catalog?')) return { items: [{ ...item, subtitle_count: written ? 1 : 0 }], total: 1, page: 1, page_size: 30, has_more: false, refreshing: false }
      if (path.startsWith('/catalog/targets?')) return { media: item, seasons: [], targets: [media] }
      if (path.startsWith('/subtitles?')) return { media, subtitles: written ? [{ path: '/movies/Film.chs.srt', name: 'Film.chs.srt', type: 'file', size: 88750 }] : [] }
      if (path === '/online/search') return { candidates: [candidate], errors: {} }
      if (path === '/online/apply') return waitingJob(initial)
      if (path === '/jobs') return resumed ? [{ ...job, id: 'next-1', kind: 'online', state: written ? 'completed' : 'queued' }] : [waitingJob(initial)]
      if (path === '/online/challenges/c1/resume') { resumed = true; return { ...initial, status: 'queued', continuation_job_id: 'next-1' } }
      if (path === '/online/challenges/c1') return initial
      throw new Error('意外请求 ' + path)
    })
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: '打开资源 测试电影' }))
    const online = await screen.findByRole('button', { name: '在线字幕' })
    await waitFor(() => expect(online).toBeEnabled())
    fireEvent.click(online)
    fireEvent.click(await screen.findByRole('button', { name: '搜索字幕' }))
    fireEvent.click(await screen.findByRole('button', { name: '下载并写入' }))
    const confirm = await screen.findByRole('dialog', { name: '下载并写入这条字幕？' })
    fireEvent.click(within(confirm).getByRole('button', { name: '下载并写入' }))
    const queue = await screen.findByRole('dialog', { name: '队列与历史' })
    fireEvent.click(await within(queue).findByRole('button', { name: '完成验证' }))
    const dialog = await screen.findByRole('dialog', { name: '完成字幕下载验证' })
    await within(dialog).findByLabelText('公众号验证数字')
    window.mpPluginBridge!.toast.success = vi.fn(async () => ({ shown: true }))
    fireEvent.click(within(dialog).getByRole('button', { name: '我已完成，检查并继续' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '完成字幕下载验证' })).not.toBeInTheDocument())
    await within(queue).findByText('next-1')
    fireEvent.click(within(queue).getByRole('button', { name: '关闭' }))
    expect(screen.getByText('正在跟踪 1 个字幕任务。')).toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    const inventories = fetch.mock.calls.filter(call => call[0].startsWith('/subtitles?')).length
    written = true
    await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('字幕任务已完成。'))
    await waitFor(() => expect(fetch.mock.calls.filter(call => call[0].startsWith('/subtitles?')).length).toBeGreaterThan(inventories))
    expect(await screen.findByText('Film.chs.srt')).toBeInTheDocument()
    expect(screen.queryByText(/正在跟踪/)).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '返回媒体列表' }))
    expect(await screen.findByRole('button', { name: '打开资源 测试电影' })).toBeInTheDocument()
    const requests = fetch.mock.calls.length
    await act(async () => { await vi.advanceTimersByTimeAsync(8000) })
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledOnce()
    expect(fetch.mock.calls).toHaveLength(requests)
    expect(fetch.mock.calls.filter(call => call[0].endsWith('/resume'))).toHaveLength(1)
  } finally { vi.useRealTimers() }
})
