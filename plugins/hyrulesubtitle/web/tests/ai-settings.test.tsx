import { useState } from 'react'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { AISettings } from '../src/components/AISettings'
import { ProfileEditor } from '../src/components/ProfileEditor'
import { SettingsPanel } from '../src/components/SettingsPanel'
import { useConfig } from '../src/useConfig'
import type { CombinedConfig, Profile } from '../src/types'
import { bodyOf, combinedConfig, connect, profile } from './fixtures'

function Settings() {
  const config = useConfig()
  return <SettingsPanel config={config} />
}
function Profiles() {
  const [profiles, setProfiles] = useState<Profile[]>([{ ...profile, id: 'profile-2' }])
  return <ProfileEditor profiles={profiles} onChange={setProfiles} savedIds={['profile-1', 'profile-2']} dirty />
}
function emptyConfig(): CombinedConfig {
  return { ...combinedConfig, ai: { ...combinedConfig.ai, profiles: [], default_profile: '' } }
}
function store(initial = emptyConfig(), rejectSave?: () => boolean) {
  let config = initial
  return connect((path, body) => {
    if (path !== '/config') throw new Error('意外请求 ' + path)
    if (body) {
      if (rejectSave?.()) throw new Error('配置保存失败，请稍后重试')
      const next = body as unknown as CombinedConfig
      config = { ...next, ai: { ...next.ai, profiles: next.ai.profiles.map(item => ({
        ...item,
        transcription: { ...item.transcription, api_key: '', api_key_configured: !!item.transcription.api_key || config.ai.profiles.some(old => old.id === item.id && old.transcription.api_key_configured) },
        translation: { ...item.translation, api_key: '', api_key_configured: !!item.translation.api_key || config.ai.profiles.some(old => old.id === item.id && old.translation.api_key_configured) },
      })) } }
    }
    return config
  })
}
const fill = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } })

describe('AI 处理方案设置', () => {
  it('默认方案选项排除空白和重复的草稿 ID，保留已有方案且修正后可选', async () => {
    const errors = vi.spyOn(console, 'error')
    const profiles = [profile,
      { ...profile, id: profile.id, name: '撞 ID 草稿' },
      { ...profile, id: '', name: '空 ID 草稿' },
      { ...profile, id: '   ', name: '空白 ID 草稿' },
      { ...profile, id: ' padded ', name: '未完成 ID 草稿' },
      { ...profile, id: 'local', name: '本地方案' },
    ]
    const onChange = vi.fn()
    const props = { value: { ...combinedConfig.ai, profiles }, onChange, savedIds: [profile.id], dirty: true }
    const view = render(<AISettings {...props} />)
    fireEvent.keyDown(screen.getByRole('combobox', { name: '默认处理方案' }), { key: 'ArrowDown' })
    expect((await screen.findAllByRole('option')).map(option => option.textContent)).toEqual(['使用第一个方案', profile.name, '本地方案'])
    fireEvent.click(screen.getByRole('option', { name: '本地方案' }))
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ default_profile: 'local', profiles }))
    view.rerender(<AISettings {...props} value={{ ...props.value, profiles: profiles.map((item, index) => index === 1 ? { ...item, id: 'corrected' } : item) }} />)
    fireEvent.keyDown(screen.getByRole('combobox', { name: '默认处理方案' }), { key: 'ArrowDown' })
    expect((await screen.findAllByRole('option')).map(option => option.textContent)).toEqual(['使用第一个方案', profile.name, '撞 ID 草稿', '本地方案'])
    expect(errors).not.toHaveBeenCalled()
  })

  it('新方案撞已有ID后仍能编辑修正，保存成功后才固定身份', async () => {
    const fetch = store(combinedConfig)
    render(<Settings />)
    fireEvent.click(await screen.findByRole('button', { name: '添加方案' }))
    const [saved, draft] = screen.getAllByLabelText('方案 ID')
    expect(saved).toBeDisabled()
    fireEvent.change(draft, { target: { value: profile.id } })
    expect(draft).toBeEnabled()
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('处理方案 ID 重复，请为每个方案设置独立 ID'))
    expect(fetch.mock.calls.filter(call => call[1]?.body)).toHaveLength(0)
    fireEvent.change(draft, { target: { value: 'corrected-profile' } })
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument())
    expect(screen.getAllByLabelText('方案 ID').every(input => input.hasAttribute('disabled'))).toBe(true)
    expect(bodyOf(fetch.mock.calls.find(call => call[1]?.body)!).ai.profiles.map((item: Profile) => item.id)).toEqual([profile.id, 'corrected-profile'])
  })

  it('删除撞ID的草稿只删除该行，保留已保存方案', async () => {
    store(combinedConfig)
    render(<Settings />)
    fireEvent.click(await screen.findByRole('button', { name: '添加方案' }))
    fireEvent.change(screen.getAllByLabelText('方案 ID')[1], { target: { value: profile.id } })
    fireEvent.click(screen.getByRole('button', { name: '删除方案 新处理方案' }))
    fireEvent.click(await screen.findByRole('button', { name: /^删除方案$/ }))
    expect(screen.getAllByLabelText('方案 ID')).toHaveLength(1)
    expect(screen.getByLabelText('方案 ID')).toHaveValue(profile.id)
    expect(screen.getByLabelText('方案 ID')).toBeDisabled()
    expect(screen.getByLabelText('方案名称')).toHaveValue(profile.name)
    expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument()
  })

  it('不提供 randomUUID 的沙箱仍能连续添加，避开草稿和已保存的 ID，并聚焦新方案', () => {
    const descriptor = Object.getOwnPropertyDescriptor(crypto, 'randomUUID')
    Object.defineProperty(crypto, 'randomUUID', { configurable: true, value: undefined })
    try {
      render(<Profiles />)
      fireEvent.click(screen.getByRole('button', { name: '添加方案' }))
      expect(screen.getAllByLabelText('方案 ID').map(input => (input as HTMLInputElement).value)).toEqual(['profile-2', 'profile-3'])
      expect(screen.getAllByLabelText('方案名称')[1]).toHaveFocus()
      expect(screen.getByRole('status')).toHaveTextContent('已添加处理方案，填写接口后请保存配置。')
      fireEvent.click(screen.getByRole('button', { name: '添加方案' }))
      expect(screen.getAllByLabelText('方案 ID').map(input => (input as HTMLInputElement).value)).toEqual(['profile-2', 'profile-3', 'profile-4'])
      expect(screen.getAllByLabelText('方案名称')[2]).toHaveFocus()
    } finally {
      if (descriptor) Object.defineProperty(crypto, 'randomUUID', descriptor)
      else Reflect.deleteProperty(crypto, 'randomUUID')
    }
  })

  it('空配置新增、编辑并保存后重读；再编辑保留 ID 和空密钥语义，不调用模型接口', async () => {
    const fetch = store()
    render(<Settings />)
    fireEvent.click(await screen.findByRole('button', { name: '添加方案' }))
    fill('方案名称', '家用识别方案')
    fill('语音识别接口地址', 'https://asr.example.invalid/v1')
    fill('语音识别接口密钥', 'test-transcription-key')
    fill('语音识别模型', 'whisper-1')
    fill('翻译接口地址', 'https://translate.example.invalid/v1')
    fill('翻译模型', 'translator')
    expect(screen.getAllByRole('button', { name: '测试模型' }).every(button => button.hasAttribute('disabled'))).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument())
    const posts = () => fetch.mock.calls.filter(call => call[1]?.body)
    expect(posts()).toHaveLength(1)
    expect(bodyOf(posts()[0]).ai.profiles).toEqual([expect.objectContaining({
      id: 'profile-1', name: '家用识别方案',
      transcription: expect.objectContaining({ base_url: 'https://asr.example.invalid/v1', api_key: 'test-transcription-key', model: 'whisper-1' }),
      translation: expect.objectContaining({ base_url: 'https://translate.example.invalid/v1', model: 'translator' }),
    })])
    expect(screen.getByLabelText('方案 ID')).toBeDisabled()
    expect(screen.getByLabelText('语音识别接口密钥')).toHaveValue('')
    expect(screen.queryByText('已添加处理方案，填写接口后请保存配置。')).not.toBeInTheDocument()
    fill('方案名称', '更新后的方案')
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: '保存配置' })).not.toBeInTheDocument())
    expect(bodyOf(posts()[1]).ai.profiles[0]).toMatchObject({ id: 'profile-1', name: '更新后的方案', transcription: { api_key: '' } })
    expect(bodyOf(posts()[1]).ai.profiles[0].transcription).not.toHaveProperty('api_key_configured')
    expect(fetch.mock.calls.every(call => call[0] === '/config')).toBe(true)
    expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。')
  })

  it('无效方案给出校验反馈且不提交，修正草稿后能保存', async () => {
    const fetch = store()
    render(<Settings />)
    fireEvent.click(await screen.findByRole('button', { name: '添加方案' }))
    fill('方案名称', '')
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('处理方案需要 ID 和名称'))
    expect(fetch.mock.calls.filter(call => call[1]?.body)).toHaveLength(0)
    expect(screen.getByLabelText('方案名称')).toHaveValue('')
    fill('方案名称', '修正后的方案')
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。'))
    expect(fetch.mock.calls.filter(call => call[1]?.body)).toHaveLength(1)
  })

  it('服务端保存失败保留草稿并反馈错误，允许重试', async () => {
    let fail = true
    const fetch = store(emptyConfig(), () => fail)
    render(<Settings />)
    fireEvent.click(await screen.findByRole('button', { name: '添加方案' }))
    fill('方案名称', '等待重试的方案')
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('配置保存失败，请稍后重试'))
    expect(screen.getByLabelText('方案名称')).toHaveValue('等待重试的方案')
    expect(screen.getByRole('button', { name: '保存配置' })).toBeEnabled()
    fail = false
    fireEvent.click(screen.getByRole('button', { name: '保存配置' }))
    await waitFor(() => expect(window.mpPluginBridge!.toast.success).toHaveBeenCalledWith('配置已保存。'))
    expect(fetch.mock.calls.filter(call => call[1]?.body)).toHaveLength(2)
    expect(screen.getByLabelText('方案 ID')).toBeDisabled()
  })
})
