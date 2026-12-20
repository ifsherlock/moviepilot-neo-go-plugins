import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { EndpointEditor } from '../src/components/EndpointEditor'
import { GeneratePanel } from '../src/components/GeneratePanel'
import { JobsPanel } from '../src/components/JobsPanel'
import { bodyOf, combinedConfig, connect, job, media, profile } from './fixtures'

describe('合并后的AI接口', () => {
  it('HTTP沙箱没有randomUUID时仍可提交AI，同一时刻连续提交使用不同请求ID', async () => {
    const descriptor = Object.getOwnPropertyDescriptor(crypto, 'randomUUID')
    Object.defineProperty(crypto, 'randomUUID', { configurable: true, value: undefined })
    vi.spyOn(Date, 'now').mockReturnValue(1_800_000_000_000)
    try {
      const fetch = connect((_path, body) => ({ job_id: 'ai-' + body!.request_id, request_id: body!.request_id, state: 'queued' }))
      const queued = vi.fn()
      render(<GeneratePanel media={[media]} config={combinedConfig} onQueued={queued} />)
      fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
      await waitFor(() => expect(queued).toHaveBeenCalledTimes(1))
      fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
      await waitFor(() => expect(queued).toHaveBeenCalledTimes(2))
      const ids = fetch.mock.calls.map(call => bodyOf(call).request_id)
      expect(new Set(ids).size).toBe(2)
      expect(ids.every(id => /^ui-[a-z0-9-]+$/.test(id))).toBe(true)
      expect(fetch.mock.calls.every(call => call[0] === '/ai')).toBe(true)
      expect(window.mpPluginBridge!.toast.error).not.toHaveBeenCalled()
    } finally {
      if (descriptor) Object.defineProperty(crypto, 'randomUUID', descriptor)
      else Reflect.deleteProperty(crypto, 'randomUUID')
    }
  })
  it('方案选择来自config.ai，发送所选方案及来源策略', async () => {
    const fetch = connect(() => ({ job_id: 'g1', request_id: 'r1', state: 'queued' }))
    const queued = vi.fn()
    render(<GeneratePanel media={[media]} config={{ ...combinedConfig, ai: { ...combinedConfig.ai, profiles: [profile, { ...profile, id: 'local', name: '本地识别' }], default_profile: 'local', source_policy: 'embedded', translate: true, bilingual: true } }} onQueued={queued} />)
    expect(screen.getByRole('combobox', { name: '处理方案' })).toHaveTextContent('本地识别')
    fireEvent.keyDown(screen.getByRole('combobox', { name: '处理方案' }), { key: 'ArrowDown' })
    fireEvent.click(await screen.findByRole('option', { name: '默认识别' }))
    fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
    await waitFor(() => expect(queued).toHaveBeenCalledOnce())
    expect(fetch.mock.calls[0][0]).toBe('/ai')
    expect(bodyOf(fetch.mock.calls[0])).toMatchObject({ profile_id: 'default', source_policy: 'embedded', translate: true, bilingual: true, callback: true })
  })
  it('远程模型列表和测试均走/ai命名空间，密钥仅提示已配置', async () => {
    const fetch = connect(path => path.startsWith('/ai/models?') ? ['whisper-1'] : { ok: true })
    render(<EndpointEditor profileId="default" kind="transcription" value={profile.transcription} onChange={() => {}} saved />)
    expect(screen.getByLabelText('语音识别接口密钥')).toHaveValue('')
    expect(screen.getByText('已配置；留空保留。')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '读取模型' }))
    await screen.findByLabelText('语音识别模型列表')
    expect(fetch.mock.calls[0][0]).toBe('/ai/models?profile_id=default&kind=transcription')
    fireEvent.click(screen.getByRole('button', { name: '测试模型' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/ai/test_model')).toBe(true))
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/ai/test_model')!)).toEqual({ profile_id: 'default', kind: 'transcription' })
  })
  it('本地模型下载只提交已保存方案并报告入队', async () => {
    const fetch = connect(() => ({ ...job, kind: 'download_model' }))
    const props = { profileId: 'local', kind: 'transcription' as const, value: { ...profile.transcription, engine: 'whisper_cpp' as const, model: 'base' }, onChange: vi.fn() }
    const view = render(<EndpointEditor {...props} saved={false} />)
    expect(screen.getByRole('button', { name: '下载识别模型' })).toBeDisabled()
    expect(screen.queryByLabelText('语音识别接口密钥')).not.toBeInTheDocument()
    view.rerender(<EndpointEditor {...props} saved />)
    fireEvent.click(screen.getByRole('button', { name: '下载识别模型' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledWith('模型下载已加入 AI 队列，可在队列与历史中查看。'))
    expect(fetch.mock.calls[0][0]).toBe('/ai/models/download')
    expect(bodyOf(fetch.mock.calls[0])).toEqual({ profile_id: 'local', model: 'base' })
  })
  it('AI任务详情、重试和回写通知使用统一前缀', async () => {
    const fetch = connect(path => path === '/ai/jobs' ? [{ ...job, kind: 'generate_subtitle', state: 'failed', error: '服务忙' }] : path === '/ai/jobs/job-1' ? { ...job, kind: 'generate_subtitle', state: 'failed', error: '详情错误', result: { warnings: ['这是任务详情'] } } : path.startsWith('/ai/jobs?') ? [] : {})
    render(<JobsPanel revision={0} active initialView="ai" />)
    fireEvent.click(await screen.findByRole('button', { name: '测试电影' }))
    expect(await screen.findByText('这是任务详情')).toBeInTheDocument()
    expect(fetch.mock.calls.some(call => call[0] === '/ai/jobs/job-1')).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))
    fireEvent.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/ai/jobs/job-1/retry')).toBe(true))
    fireEvent.keyDown(screen.getByRole('combobox', { name: 'AI 队列类型' }), { key: 'ArrowDown' })
    fireEvent.click(await screen.findByRole('option', { name: '回写通知' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/ai/jobs?queue=callbacks')).toBe(true))
    expect(fetch.mock.calls.some(call => call[0].startsWith('/jobs'))).toBe(false)
  })

  it('指定外挂字幕来源时提交实际库存路径，不发送空来源', async () => {
    const fetch = connect(path => path.startsWith('/subtitles?') ? { media, subtitles: [{ name: 'Film.eng.srt', path: '/movies/Film.eng.srt', size: 30, storage: 'local' }] } : { job_id: 'g1', request_id: 'r1', state: 'queued' })
    const queued = vi.fn()
    render(<GeneratePanel media={[media]} config={{ ...combinedConfig, ai: { ...combinedConfig.ai, source_policy: 'matched_external' } }} onQueued={queued} />)
    expect(screen.getByRole('button', { name: '生成字幕' })).toBeDisabled()
    const select = await screen.findByRole('combobox', { name: '原文字幕' })
    await waitFor(() => expect(select).toBeEnabled())
    fireEvent.keyDown(select, { key: 'ArrowDown' })
    fireEvent.click(await screen.findByRole('option', { name: 'Film.eng.srt' }))
    fireEvent.click(screen.getByRole('button', { name: '生成字幕' }))
    await waitFor(() => expect(queued).toHaveBeenCalledOnce())
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/ai')!)).toMatchObject({ source_policy: 'matched_external', source_subtitle: { name: 'Film.eng.srt', path: '/movies/Film.eng.srt', format: 'srt', language: '' } })
  })
  it('切换本地识别引擎清理不兼容模型，由后端规范化默认模型', async () => {
    const onChange = vi.fn()
    render(<EndpointEditor profileId="default" kind="transcription" value={profile.transcription} onChange={onChange} saved />)
    fireEvent.keyDown(screen.getByRole('combobox', { name: '识别引擎' }), { key: 'ArrowDown' })
    fireEvent.click(await screen.findByRole('option', { name: '本地 whisper.cpp' }))
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ engine: 'whisper_cpp', model: '', model_path: '', threads: 0 }))
  })

  it('根业务关闭时AI配置即使启用也不可生成，不请求AI接口', () => {
    const fetch = connect(() => { throw new Error('不应提交任务') })
    render(<GeneratePanel media={[media]} config={{ ...combinedConfig, enabled: false }} onQueued={() => {}} />)
    expect(screen.getByRole('button', { name: '生成字幕' })).toBeDisabled()
    expect(screen.getByText('请在右上角插件设置中启用字幕业务和 AI 字幕。')).toBeInTheDocument()
    expect(fetch).not.toHaveBeenCalled()
  })
})
