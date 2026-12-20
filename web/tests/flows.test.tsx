import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { GeneratePanel } from '../src/components/GeneratePanel'
import { JobsPanel } from '../src/components/JobsPanel'
import { OnlinePanel } from '../src/components/OnlinePanel'
import { UploadPanel } from '../src/components/UploadPanel'
import { useResource } from '../src/hooks'
import { combinedConfig, bodyOf, connect, toastMock, hyruleConfig, job, media, waitingChallenge, waitingJob } from './fixtures'
describe('字幕工作台交互', () => {
  it('AI生成提交真实GenerateRequest并回报入队', async () => {
    const fetch = connect(() => ({ job_id: 'job-1', request_id: 'r1', state: 'queued' }))
    const queued = vi.fn()
    render(<GeneratePanel media={[media]} config={combinedConfig} onQueued={queued} />)
    fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
    await waitFor(() => expect(queued).toHaveBeenCalledOnce())
    expect(fetch.mock.calls[0][0]).toBe('/ai')
    expect(bodyOf(fetch.mock.calls[0])).toMatchObject({ version: 1, media, profile_id: 'default', translate: false, bilingual: false, callback: true })
    // Both hyrule.safeID and aisubtitle.validRequestID enforce this contract.
    expect(bodyOf(fetch.mock.calls[0]).request_id).toMatch(/^[A-Za-z0-9_-]{1,128}$/)
  })
  it('AI生成读取嵌套默认翻译策略并保留请求编号', async () => {
    const fetch = connect(() => ({ job_id: 'j', request_id: 'r1', state: 'queued' }))
    const queued = vi.fn()
    render(<GeneratePanel media={[media]} config={{ ...combinedConfig, ai: { ...combinedConfig.ai, translate: true, bilingual: true } }} onQueued={queued} />)
    fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
    await waitFor(() => expect(queued).toHaveBeenCalledWith(expect.objectContaining({ request_id: 'r1' })))
    expect(fetch.mock.calls[0][0]).toBe('/ai')
    expect(bodyOf(fetch.mock.calls[0])).toMatchObject({ media, profile_id: 'default', callback: true, translate: true, bilingual: true })
    expect(bodyOf(fetch.mock.calls[0])).toMatchObject({ source_policy: 'auto', language_preference: 'english_first', target_language: 'zh' })
  })
  it('生成失败展示真实原因并允许重试', async () => {
    window.mpPluginBridge = { toast: toastMock(), fetch: vi.fn(async () => ({ status: 503, text: async () => JSON.stringify({ success: false, message: '识别服务不可用' }) })) } as never
    render(<GeneratePanel media={[media]} config={combinedConfig} onQueued={() => {}} />)
    fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('识别服务不可用'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '生成字幕' })).toBeEnabled()
  })
  it('展示嵌套进度，取消需确认后才调用', async () => {
    const fetch = connect(path => path === '/jobs' ? [{ ...job, state: 'running', progress: { percent: 25, stage: 'write', message: '正在写入' } }] : {})
    render(<JobsPanel revision={0} active />)
    expect(await screen.findByText('25% · write')).toBeInTheDocument()
    expect(screen.getByText('正在写入')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '取消' }))
    expect(fetch.mock.calls.some(call => call[0].endsWith('/cancel'))).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: '取消任务' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/jobs/job-1/cancel')).toBe(true))
  })
  it('在线搜索消费candidates/errors，写入异步任务只报入队', async () => {
    const candidate = { id: 'c1', title: '匹配字幕', provider: 'opensubtitles', language: 'chs', format: 'srt', download_url: 'https://example.invalid/a' }
    const fetch = connect(path => path === '/online/search' ? { candidates: [candidate], errors: { subhd: '连接超时' } } : job)
    const queued = vi.fn()
    render(<OnlinePanel media={[media]} config={hyruleConfig} onQueued={queued} />)
    fireEvent.click(screen.getByRole('button', { name: '搜索字幕' }))
    fireEvent.click(await screen.findByRole('button', { name: '下载并写入' }))
    expect(screen.getByText('subhd：连接超时')).toBeInTheDocument()
    expect(fetch.mock.calls.some(call => call[0] === '/online/apply')).toBe(false)
    const buttons = screen.getAllByRole('button', { name: '下载并写入' })
    fireEvent.click(buttons[buttons.length - 1])
    await waitFor(() => expect(queued).toHaveBeenCalledWith(job))
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/online/apply')!)).toEqual({ candidate, media, language: 'chs' })
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledWith('字幕下载与写入已加入队列。')
    expect(screen.queryByText(/字幕已写入/)).not.toBeInTheDocument()
  })
  it('上传使用空编码与自动匹配，IDX/SUB勾选及标记同步', async () => {
    const other = { ...media, path: '/movies/Other.mkv', title: '其他电影' }
    const assets = [{ asset_id: 'a1', name: 'Film.idx', format: 'idx', language: 'chi&eng', bitmap: true, size: 45, companion_id: 'a2', media }, { asset_id: 'a2', name: 'Film.sub', format: 'sub', language: 'chi&eng', bitmap: true, companion_id: 'a1', media }]
    const fetch = connect(path => path === '/upload' ? { session_id: 's1', media: [media, other], assets } : job)
    const oldRequest = globalThis.Request
    vi.stubGlobal('Request', class { headers = new Headers({ 'content-type': 'multipart/form-data; boundary=test' }); constructor(_url: string, init: RequestInit) { expect(JSON.parse(String((init.body as FormData).get('options'))).Encoding).toBe('') } async arrayBuffer() { return new ArrayBuffer(1) } })
    const queued = vi.fn()
    try {
      render(<UploadPanel media={[media, other]} config={hyruleConfig} onQueued={queued} />)
      fireEvent.change(screen.getByLabelText('上传字幕文件'), { target: { files: [new File(['字幕'], 'Film.idx'), new File(['字幕'], 'Film.sub')] } })
      fireEvent.click(screen.getByRole('button', { name: '上传并生成预览' }))
      await screen.findByText('预览与分配')
      expect(screen.getByLabelText('目标媒体 · Film.idx')).toHaveTextContent('测试电影')
      expect(screen.getByLabelText('Film.idx 语言')).toHaveTextContent('中英双语')
      fireEvent.click(screen.getByRole('checkbox', { name: '写入 Film.idx' }))
      expect(screen.getByRole('checkbox', { name: '写入 Film.sub' })).not.toBeChecked()
      fireEvent.click(screen.getByRole('checkbox', { name: '写入 Film.sub' }))
      fireEvent.click(screen.getAllByRole('checkbox', { name: '默认' })[0])
      expect(screen.getAllByRole('checkbox', { name: '默认' })[1]).toBeChecked()
      expect(fetch.mock.calls.some(call => call[0] === '/apply')).toBe(false)
      fireEvent.click(screen.getByRole('button', { name: '写入所选字幕（2）' }))
      await waitFor(() => expect(queued).toHaveBeenCalledWith(job))
      expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/apply')!)).toEqual({ session_id: 's1', overwrite_policy: 'skip', assignments: assets.map(asset => ({ asset_id: asset.asset_id, media, language: 'chi&eng', default: true, forced: false })) })
      expect(screen.queryByText(/字幕已写入/)).not.toBeInTheDocument()
    } finally { vi.stubGlobal('Request', oldRequest) }
  })
  it('媒体选择后AI生成并跳到真实队列', async () => {
    const fetch = connect(path => path === '/status' ? { enabled: true, counts: { queued: 1 }, writes: 0 } : path === '/config' ? combinedConfig : path.startsWith('/directories') ? [] : path.startsWith('/catalog?') ? { items: [{ id: 'movie:1', title: '测试电影', media_type: 'movie', target_count: 1, season_count: 0 }], total: 1, page: 1, page_size: 30, has_more: false, refreshing: false } : path.startsWith('/catalog/targets?') ? { media: { id: 'movie:1', title: '测试电影', media_type: 'movie' }, targets: [media], seasons: [] } : path.startsWith('/subtitles?') ? { media, subtitles: [] } : (path === '/jobs' || path === '/ai/jobs') ? [job] : { job_id: 'job-1', request_id: 'r1', state: 'queued' })
    render(<App />)
    expect(screen.queryByRole('tab', { name: /在线搜索/ })).not.toBeInTheDocument()
    fireEvent.click(await screen.findByRole('button', { name: '打开资源 测试电影' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'AI 生成' })).toBeEnabled())
    fireEvent.click(screen.getByRole('button', { name: 'AI 生成' }))
    fireEvent.click(await screen.findByRole('button', { name: '生成字幕' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/ai')).toBe(true))
    expect(await screen.findByRole('radio', { name: 'AI 生成' })).toBeInTheDocument()
    expect(screen.getByRole('dialog', { name: '队列与历史' })).toBeInTheDocument()
  })
})
it('过期读取不会覆盖更新选择', async () => {
  let finish: (value: string) => void = () => {}
  const old = new Promise<string>(resolve => { finish = resolve })
  function Probe({ id }: { id: number }) { const r = useResource(() => id === 1 ? old : Promise.resolve('新目录'), [id]); return <span>{r.data}</span> }
  const view = render(<Probe id={1} />); view.rerender(<Probe id={2} />)
  await screen.findByText('新目录'); finish('旧目录')
  await waitFor(() => expect(screen.queryByText('旧目录')).not.toBeInTheDocument())
})

it('队列将completed但待验证的attempt显示为等待人工验证', async () => {
  connect(path => path === '/jobs' ? [waitingJob()] : waitingChallenge())
  render(<JobsPanel revision={0} active />)
  expect(await screen.findByText('等待人工验证')).toBeInTheDocument()
  expect(screen.queryByText('已完成')).not.toBeInTheDocument()
})
