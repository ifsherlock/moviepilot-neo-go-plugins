import { request } from '../api'
import { useAction } from '../hooks'
import { Button, Input, NumberInput, SettingRow, Switch } from '../ui'
import type { Endpoint, Job } from '../types'
import { Field } from './Common'
export function LocalTranscription({ profileId, value, onChange, saved }: { profileId: string; value: Endpoint; onChange: (value: Endpoint) => void; saved: boolean }) {
  const action = useAction()
  const update = (change: Partial<Endpoint>) => onChange({ ...value, ...change })
  const download = () => action.run(async () => {
    const job = await request<Job>('/ai/models/download', { profile_id: profileId, model: value.model })
    if (!job?.id) throw new Error('后端未返回模型下载任务编号，请在 AI 生成队列确认')
    return job
  }, '模型下载已加入 AI 队列，可在队列与历史中查看。', 'info')
  return <>
    <div className="form-grid">
      <Field label="本地模型路径" hint="留空使用后端管理的模型；自定义模型填写完整路径。">{id => <Input id={id} className="mono" value={value.model_path || ''} onChange={event => update({ model_path: event.target.value })} />}</Field>
      <Field label="Whisper 程序路径">{id => <Input id={id} className="mono" value={value.binary || ''} placeholder="whisper-cli" onChange={event => update({ binary: event.target.value })} />}</Field>
      <Field label="识别线程数" hint="0 使用服务端默认线程数。">{id => <NumberInput id={id} min={0} max={32} value={value.threads || 0} onValueChange={threads => update({ threads })} />}</Field>
    </div>
    <SettingRow title="词级时间戳" control={<Switch aria-label="词级时间戳" checked={value.word_timestamps !== false} onCheckedChange={word_timestamps => update({ word_timestamps })} />} />
    <div className="row wrap"><Button variant="secondary" size="sm" loading={action.busy} disabled={!saved || !!value.model_path || !value.model} onClick={() => void download()}>下载识别模型</Button><span className="muted">按已保存方案下载内置模型；自定义路径请自行放置模型文件。</span></div>
  </>
}
