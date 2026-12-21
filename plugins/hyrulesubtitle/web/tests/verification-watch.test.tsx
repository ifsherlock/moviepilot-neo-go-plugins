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
  await waitFor(() => expect(result.current.verificationId).toBe(initial.challenge_id))
  current = { ...initial, status: 'queued', continuation_job_id: 'next-1' }
  await act(async () => { await result.current.refresh() })
  expect(finished).not.toHaveBeenCalled()
  expect(result.current.verificationId).toBeUndefined()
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

it.each(['队列打开', '队列已关闭'])('%s时手动下载自动弹出公众号验证，续任务写入只通知一次', async mode => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  try {
    let resumed = false, written = false, waiting = mode === '队列打开'
    let finishCheck: (() => void) | undefined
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
      if (path === '/online/apply') return { ...job, kind: 'online' }
      if (path === '/jobs') {
        if (resumed) return [{ ...job, id: 'next-1', kind: 'online', state: written ? 'completed' : 'queued' }]
        return [waiting ? waitingJob(initial) : { ...job, kind: 'online' }]
      }
      if (path === '/online/challenges/c1/resume') return new Promise(resolve => {
        finishCheck = () => { resumed = true; resolve({ ...initial, status: 'queued', continuation_job_id: 'next-1' }) }
      })
      if (path === '/online/challenges/c1') return finishCheck ? { ...initial, status: 'resuming' } : initial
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
    if (!waiting) {
      const queue = await screen.findByRole('dialog', { name: '队列与历史' })
      await within(queue).findByText(job.id)
      fireEvent.click(within(queue).getByRole('button', { name: '关闭' }))
      waiting = true
      await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
      expect(screen.queryByRole('dialog', { name: '队列与历史', hidden: true })).not.toBeInTheDocument()
    }
    const verification = () => screen.findByRole('dialog', { name: 'SubHD 公众号验证' })
    let dialog = await verification()
    expect(await within(dialog).findByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    if (mode === '队列已关闭') {
      fireEvent.click(within(dialog).getByRole('button', { name: '稍后处理' }))
      await act(async () => { await vi.advanceTimersByTimeAsync(12000) })
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
      fireEvent.click(screen.getByRole('button', { name: '查看任务进度' }))
      fireEvent.click(await screen.findByRole('button', { name: '完成验证' }))
      dialog = await verification()
      expect(await within(dialog).findByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    }
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledOnce()
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledWith('字幕下载与写入已加入队列。')
    window.mpPluginBridge!.toast.success = vi.fn(async () => ({ shown: true }))
    const inventoryReads = () => fetch.mock.calls.filter(call => call[0].startsWith('/subtitles?')).length
    const inventories = inventoryReads()
    await act(async () => { await vi.advanceTimersByTimeAsync(12000) })
    expect(screen.getByRole('dialog', { name: 'SubHD 公众号验证' })).toBe(dialog)
    expect(within(dialog).getByText('001234')).toBeInTheDocument()
    expect(fetch.mock.calls.filter(call => call[0].endsWith('/resume'))).toHaveLength(1)
    await act(async () => { finishCheck!() })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'SubHD 公众号验证' })).not.toBeInTheDocument())
    const queue = await screen.findByRole('dialog', { name: '队列与历史' })
    await within(queue).findByText('next-1')
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledTimes(2)
    fireEvent.click(within(queue).getByRole('button', { name: '关闭' }))
    expect(screen.getByText('正在跟踪 1 个字幕任务。')).toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    expect(inventoryReads()).toBe(inventories)
    written = true
    await act(async () => { await vi.advanceTimersByTimeAsync(4000) })
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('字幕任务已完成。'))
    await waitFor(() => expect(inventoryReads()).toBe(inventories + 1))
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
