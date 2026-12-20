import { Input, NumberInput, SectionHeader, Select, SettingRow, Surface, Switch } from '../ui'
import { LANGUAGE_PREFERENCES, OVERWRITE, SOURCE_POLICIES, SPEECH_LANGUAGES, type AIConfig, type LanguagePreference, type SourcePolicy, type WritePolicy } from '../types'
import { Field } from './Common'
import { ProfileEditor } from './ProfileEditor'
export function AISettings({ value, onChange, savedIds, dirty }: { value: AIConfig; onChange: (value: AIConfig) => void; savedIds: string[]; dirty: boolean }) {
  const update = (change: Partial<AIConfig>) => onChange({ ...value, ...change })
  const profileIds = new Set<string>()
  const profileOptions = value.profiles.flatMap(profile => {
    const id = profile.id.trim()
    if (!id || id !== profile.id || profileIds.has(id)) return []
    profileIds.add(id)
    return [{ value: id, label: profile.name }]
  })
  return <>
    <Surface className="stack"><SectionHeader title="AI 字幕" description="在此管理本地或远程语音识别、字幕来源及翻译策略。" />
      <SettingRow title="启用 AI 字幕" description="关闭后仍可上传或搜索在线字幕。" control={<Switch aria-label="启用 AI 字幕" checked={value.enabled} onCheckedChange={enabled => update({ enabled })} />} />
      <div className="form-grid"><Field label="默认处理方案">{id => <Select id={id} value={value.default_profile} options={[{ value: '', label: '使用第一个方案' }, ...profileOptions]} onValueChange={default_profile => update({ default_profile })} />}</Field><Field label="AI 同名字幕处理">{id => <Select id={id} value={value.write_policy} options={OVERWRITE} onValueChange={policy => update({ write_policy: policy as WritePolicy })} />}</Field>
      <Field label="默认字幕来源">{id => <Select id={id} value={value.source_policy} options={SOURCE_POLICIES} onValueChange={policy => update({ source_policy: policy as SourcePolicy })} />}</Field>
      <Field label="默认来源语言偏好">{id => <Select id={id} value={value.language_preference} options={LANGUAGE_PREFERENCES} onValueChange={preference => update({ language_preference: preference as LanguagePreference })} />}</Field>
      <Field label="默认翻译目标语言">{id => <Select id={id} value={value.target_language} options={[...SPEECH_LANGUAGES, { value: 'chs', label: '简体中文' }, { value: 'cht', label: '繁体中文' }]} onValueChange={target_language => update({ target_language })} />}</Field>
      <Field label="音频分段（秒）">{id => <NumberInput id={id} value={value.segment_seconds} min={1} max={600} onValueChange={segment_seconds => update({ segment_seconds })} />}</Field><Field label="翻译批大小（句）">{id => <NumberInput id={id} value={value.batch_size} min={1} max={100} onValueChange={batch_size => update({ batch_size })} />}</Field></div>
      <SettingRow title="默认翻译字幕" control={<Switch aria-label="默认翻译字幕" checked={value.translate} onCheckedChange={translate => update({ translate, bilingual: translate && value.bilingual })} />} />
      <SettingRow title="默认生成双语" control={<Switch aria-label="默认生成双语" checked={value.bilingual} disabled={!value.translate} onCheckedChange={bilingual => update({ bilingual })} />} />
    </Surface>
    <Surface className="stack"><ProfileEditor profiles={value.profiles} onChange={profiles => update({ profiles })} savedIds={savedIds} dirty={dirty} /></Surface>
    <Surface className="stack"><SectionHeader title="任务执行参数" description="超时、重试和本地媒体处理程序。" />
      <div className="form-grid"><Field label="接口超时（秒）">{id => <NumberInput id={id} value={value.request_timeout_seconds} min={1} max={3600} onValueChange={request_timeout_seconds => update({ request_timeout_seconds })} />}</Field><Field label="媒体命令超时（秒）">{id => <NumberInput id={id} value={value.command_timeout_seconds} min={1} max={7200} onValueChange={command_timeout_seconds => update({ command_timeout_seconds })} />}</Field>
      <Field label="最大重试次数">{id => <NumberInput id={id} value={value.max_retries} min={0} max={8} onValueChange={max_retries => update({ max_retries })} />}</Field><Field label="重试等待（毫秒）">{id => <NumberInput id={id} value={value.retry_delay_ms} min={1} max={30000} onValueChange={retry_delay_ms => update({ retry_delay_ms })} />}</Field>
      <Field label="FFmpeg 程序路径">{id => <Input id={id} className="mono" value={value.ffmpeg} onChange={event => update({ ffmpeg: event.target.value })} />}</Field><Field label="FFprobe 程序路径">{id => <Input id={id} className="mono" value={value.ffprobe} onChange={event => update({ ffprobe: event.target.value })} />}</Field>
      <Field label="CPU 线程上限" hint="需在宿主配置中修改并重启插件后生效。">{id => <Input id={id} value={value.max_cpu_threads} readOnly className="tabular-nums" />}</Field>
      <Field label="模型下载超时（秒）">{id => <NumberInput id={id} value={value.model_timeout_seconds} min={1} max={86400} onValueChange={model_timeout_seconds => update({ model_timeout_seconds })} />}</Field>
      <Field label="模型大小上限（字节）">{id => <NumberInput id={id} value={value.model_max_bytes} min={4} max={10737418240} onValueChange={model_max_bytes => update({ model_max_bytes })} />}</Field>
      <Field label="工作进程数" hint="此项由宿主配置管理，修改后需重启插件。">{id => <Input id={id} value={value.workers} readOnly className="tabular-nums" />}</Field><Field label="队列容量" hint="此项由宿主配置管理，修改后需重启插件。">{id => <Input id={id} value={value.queue_capacity} readOnly className="tabular-nums" />}</Field></div>
    </Surface>
  </>
}
