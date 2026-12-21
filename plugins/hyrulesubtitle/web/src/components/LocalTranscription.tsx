import { Input, NumberInput, SettingRow, Switch } from '../ui'
import type { Endpoint } from '../types'
import { Field } from './Common'
import { LocalModelPicker } from './LocalModelPicker'
export function LocalTranscription({ profileId, value, onChange, saved }: { profileId: string; value: Endpoint; onChange: (value: Endpoint) => void; saved: boolean }) {
  const update = (change: Partial<Endpoint>) => onChange({ ...value, ...change })
  return <>
    <LocalModelPicker profileId={profileId} value={value} onChange={onChange} saved={saved} />
    <details><summary>本地识别高级设置</summary><div className="stack details-content"><div className="form-grid">
      <Field label="本地模型路径" hint="留空使用后端管理的模型；自定义模型填写完整路径。">{id => <Input id={id} className="mono" value={value.model_path || ''} onChange={event => update({ model_path: event.target.value })} />}</Field>
      <Field label="Whisper 程序路径">{id => <Input id={id} className="mono" value={value.binary || ''} placeholder="whisper-cli" onChange={event => update({ binary: event.target.value })} />}</Field>
      <Field label="识别线程数" hint="0 使用服务端默认线程数。">{id => <NumberInput id={id} min={0} max={32} value={value.threads || 0} onValueChange={threads => update({ threads })} />}</Field>
    </div>
    <SettingRow title="词级时间戳" control={<Switch aria-label="词级时间戳" checked={value.word_timestamps !== false} onCheckedChange={word_timestamps => update({ word_timestamps })} />} />
    </div></details>
  </>
}
