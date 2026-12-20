import { useState } from 'react'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { EndpointEditor } from '../src/components/EndpointEditor'
import type { Endpoint, LocalModelInventory } from '../src/types'
import { bodyOf, connect, job, profile } from './fixtures'

const local: Endpoint = { ...profile.transcription, engine: 'whisper_cpp', model: 'base' }
const inventory = (): LocalModelInventory => ({ models: [{ id: 'tiny', state: 'downloaded', bytes: 1024 }, { id: 'base', state: 'missing', bytes: 0 }] })
function Editor({ saved = true, value = local }: { saved?: boolean; value?: Endpoint }) {
  const [draft, setDraft] = useState(value)
  return <EndpointEditor profileId="local" kind="transcription" value={draft} onChange={setDraft} saved={saved && JSON.stringify(draft) === JSON.stringify(value)} />
}

describe('本地识别模型的选择和安装', () => {
  it('直接读取真实状态，把下载操作与模型放一起，未下载不提供识别测试', async () => {
    connect(() => inventory())
    render(<Editor />)
    const area = screen.getByRole('group', { name: '本地语音识别模型' })
    await waitFor(() => expect(within(area).getByRole('button', { name: '下载模型' })).toBeEnabled())
    expect(within(area).getByRole('combobox', { name: '语音识别模型' })).toHaveTextContent('base · 推荐 · 未下载')
    expect(screen.queryByRole('button', { name: '读取模型' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '测试识别' })).not.toBeInTheDocument()
    expect(screen.queryByLabelText('语音识别接口密钥')).not.toBeInTheDocument()
    expect(screen.getByText('本地识别高级设置').closest('details')).not.toHaveAttribute('open')
  })

  it('列出已下载和未下载的区别，选中已下载模型后直接检查识别程序', async () => {
    const fetch = connect(path => path === '/ai/models/local' ? inventory() : { ok: true })
    render(<Editor value={{ ...local, model: 'tiny' }} />)
    const select = screen.getByRole('combobox', { name: '语音识别模型' })
    await waitFor(() => expect(select).toBeEnabled())
    fireEvent.keyDown(select, { key: 'ArrowDown' })
    expect(await screen.findByRole('option', { name: 'base · 推荐 · 未下载' })).toBeInTheDocument()
    fireEvent.click(await screen.findByRole('option', { name: 'tiny · 已下载' }))
    const area = screen.getByRole('group', { name: '本地语音识别模型' })
    expect(within(area).getAllByText(/已下载/)).toHaveLength(1)
    expect(within(area).queryByRole('button', { name: '已下载' })).not.toBeInTheDocument()
    expect(within(area).queryByRole('button', { name: '下载模型' })).not.toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: '测试识别' }))
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0] === '/ai/test_model')).toBe(true))
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/ai/test_model')!)).toEqual({ profile_id: 'local', kind: 'transcription' })
  })

  it('新方案无需先保存也可下载，下载完成后原处变为已下载', async () => {
    const data = inventory()
    const fetch = connect(path => {
      if (path === '/ai/models/local') return data
      if (path === '/ai/models/download') {
        data.models[1].download = { ...job, kind: 'download_model', state: 'running', progress: { percent: 42, stage: 'model_download', message: '已下载 60 MiB' } }
        return data.models[1].download
      }
      throw new Error('意外请求 ' + path)
    })
    render(<Editor saved={false} />)
    const download = screen.getByRole('button', { name: '下载模型' })
    await waitFor(() => expect(download).toBeEnabled())
    fireEvent.click(download)
    expect(await screen.findByText('已下载 60 MiB')).toBeInTheDocument()
    expect(screen.getByText('42%')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '下载模型' })).not.toBeInTheDocument()
    expect(bodyOf(fetch.mock.calls.find(call => call[0] === '/ai/models/download')!)).toEqual({ model: 'base' })
    data.models[1] = { ...data.models[1], state: 'downloaded', bytes: 145_000_000, download: { ...data.models[1].download!, state: 'completed' } }
    await waitFor(() => expect(screen.getByRole('combobox', { name: '语音识别模型' })).toHaveTextContent('base · 推荐 · 已下载'), { timeout: 3000 })
    expect(screen.getByRole('button', { name: '测试识别' })).toBeDisabled()
    expect(screen.getByText('下载后保存配置，即可在当前方案中使用所选模型。')).toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('base 模型已下载，可以用于语音识别。')
  })

  it('下载失败原处提供重试，状态读取失败不冒充未下载', async () => {
    const data = inventory()
    data.models[1].download = { ...job, state: 'failed', error: '下载连接超时' }
    connect(() => data)
    const view = render(<Editor />)
    expect(await screen.findByRole('button', { name: '重新下载' })).toBeEnabled()
    expect(screen.getByText('下载连接超时')).toBeInTheDocument()
    view.unmount()
    connect(() => { throw new Error('磁盘无法读取') })
    render(<Editor />)
    expect(await screen.findByText(/模型状态读取失败：.*磁盘无法读取/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '下载模型' })).toBeDisabled()
    expect(screen.queryByText('未下载')).not.toBeInTheDocument()
  })

  it('自定义路径按保存后的实际文件检查，不显示内置模型下载按钮', async () => {
    const fetch = connect(() => ({ ...inventory(), custom: { state: 'downloaded', bytes: 1024 } }))
    render(<Editor value={{ ...local, model_path: '/models/custom.bin' }} />)
    expect(await screen.findByText('文件已就绪')).toBeInTheDocument()
    expect(fetch.mock.calls[0][0]).toBe('/ai/models/local?profile_id=local')
    expect(screen.queryByRole('button', { name: '下载模型' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '测试识别' })).toBeEnabled()
  })

  it('当前方案未保存时可选择和下载，测试识别须等待保存', async () => {
    const fetch = connect(() => inventory())
    render(<Editor saved={false} value={{ ...local, model: 'tiny' }} />)
    expect(await screen.findByRole('button', { name: '测试识别' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: '测试识别' }))
    expect(fetch.mock.calls.every(call => call[0] === '/ai/models/local')).toBe(true)
    expect(window.mpPluginBridge!.toast.error).not.toHaveBeenCalled()
  })
})
