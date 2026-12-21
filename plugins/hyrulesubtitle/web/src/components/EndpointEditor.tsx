import { useState } from 'react'
import { FlaskConical, List } from 'lucide-react'
import { request } from '../api'
import { useAction } from '../hooks'
import { Badge, Button, Input, SectionHeader, Select } from '../ui'
import type { Endpoint } from '../types'
import { Field } from './Common'
import { LocalTranscription } from './LocalTranscription'
export function EndpointEditor({ profileId, kind, value, onChange, saved }: { profileId: string; kind: 'transcription' | 'translation'; value: Endpoint; onChange: (value: Endpoint) => void; saved: boolean }) {
  const [models, setModels] = useState<string[]>([])
  const action = useAction()
  const title = kind === 'transcription' ? '语音识别' : '翻译'
  const local = kind === 'transcription' && value.engine === 'whisper_cpp'
  const loadModels = async () => {
    const result = await action.run(() => request<string[]>('/ai/models?' + new URLSearchParams({ profile_id: profileId, kind })), '模型列表已读取。')
    if (result.ok) setModels(result.data)
  }
  return <section className="stack compact">
    <SectionHeader title={title} actions={<Badge>{local ? '本地 Whisper' : 'OpenAI 兼容接口'}</Badge>} />
    {kind === 'transcription' && <Field label="识别引擎">{id => <Select id={id} value={value.engine || 'openai'} options={[{ value: 'openai', label: 'OpenAI 兼容接口' }, { value: 'whisper_cpp', label: '本地 whisper.cpp' }]} onValueChange={engine => { setModels([]); onChange({ ...value, engine: engine as Endpoint['engine'], model: engine === 'whisper_cpp' ? 'base' : '', model_path: '', binary: '', threads: 0 }) }} />}</Field>}
    {!local && <div className="form-grid">
        <Field label={title + '接口地址'}>{id => <Input id={id} type="url" value={value.base_url} onChange={event => onChange({ ...value, base_url: event.target.value })} placeholder="https://服务地址/v1" autoComplete="off" />}</Field>
        <Field label={title + '接口密钥'} hint={value.api_key_configured ? '已配置；留空保留。' : '留空保留服务端已有值。'}>{id => <Input id={id} type="password" autoComplete="new-password" value={value.api_key} onChange={event => onChange({ ...value, api_key: event.target.value })} placeholder="留空保留" />}</Field>
      <Field label={title + '模型'}>{id => <Input id={id} value={value.model} onChange={event => onChange({ ...value, model: event.target.value })} placeholder={kind === 'transcription' ? '例如 whisper-1' : '填写翻译模型名称'} />}</Field>
      {models.length > 0 && <Field label={title + '模型列表'}>{id => <Select id={id} value={models.includes(value.model) ? value.model : ''} options={[{ value: '', label: '请选择模型' }, ...models.map(model => ({ value: model, label: model }))]} onValueChange={model => { if (model) onChange({ ...value, model }) }} />}</Field>}
    </div>}
    {local && <LocalTranscription profileId={profileId} value={value} onChange={onChange} saved={saved} />}
    {!local && <div className="row wrap"><Button size="sm" variant="secondary" disabled={!saved || action.busy} loading={action.busy} onClick={() => void loadModels()}><List size={14} />读取模型</Button><Button size="sm" variant="ghost" disabled={!saved || action.busy} onClick={() => void action.run(() => request('/ai/test_model', { profile_id: profileId, kind }), '模型测试成功。')}><FlaskConical size={14} />测试模型</Button>{!saved && <span className="muted">保存配置后可读取模型和测试。</span>}</div>}
  </section>
}
