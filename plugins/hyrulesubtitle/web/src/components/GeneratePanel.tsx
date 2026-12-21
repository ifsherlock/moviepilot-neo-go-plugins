import { useState } from 'react'
import { Sparkles } from 'lucide-react'
import { request } from '../api'
import { newRequestId } from '../requestId'
import { useAction, useResource } from '../hooks'
import { Badge, Button, InlineNote, Input, SectionHeader, Select, SettingRow, Surface, Switch } from '../ui'
import { LANGUAGE_PREFERENCES, SOURCE_POLICIES, SPEECH_LANGUAGES, mediaKey, mediaName, type CombinedConfig, type GenerateRequest, type LanguagePreference, type Media, type Receipt, type SourcePolicy, type SubtitleInventory } from '../types'
import { Field, LoadError } from './Common'
export function GeneratePanel({ media, config, onQueued }: { media: Media[]; config?: CombinedConfig; onQueued: (receipt: Receipt) => void }) {
  const ai = config?.ai
  const [targetMedia, setTargetMedia] = useState('')
  const [profile, setProfile] = useState<string>()
  const [source, setSource] = useState('auto')
  const [target, setTarget] = useState(ai?.target_language || 'zh')
  const [translate, setTranslate] = useState(ai?.translate ?? false)
  const [bilingual, setBilingual] = useState(ai?.bilingual ?? false)
  const [sourcePolicy, setSourcePolicy] = useState<SourcePolicy>(ai?.source_policy || 'auto')
  const [preference, setPreference] = useState<LanguagePreference>(ai?.language_preference || 'english_first')
  const [reuse, setReuse] = useState('')
  const [subtitlePath, setSubtitlePath] = useState('')
  const action = useAction()
  const profileId = profile ?? (ai?.default_profile || ai?.profiles[0]?.id || '')
  const file = media.find(item => mediaKey(item) === targetMedia) || media[0]
  const inventory = useResource(() => request<SubtitleInventory>('/subtitles?' + new URLSearchParams({ path: file!.path, storage: file!.storage })), [file?.path, file?.storage], sourcePolicy === 'matched_external' && !!file)
  const sourceSubtitles = (inventory.data?.subtitles || []).filter(entry => /[.](srt|ass|ssa|vtt)$/i.test(entry.path))
  const subtitle = sourceSubtitles.find(entry => entry.path === subtitlePath)
  const enabled = config?.enabled && ai?.enabled
  const valid = enabled && ai?.profiles.some(item => item.id === profileId) && (sourcePolicy !== 'reuse' || !!reuse.trim()) && (sourcePolicy !== 'matched_external' || !!subtitle)
  const generate = async () => {
    const result = await action.run(async () => {
      if (!file) throw new Error('请先选择一个媒体文件')
      if (!file.path || !file.storage) throw new Error('媒体缺少路径或存储标识')
      if (file.path.toLowerCase().endsWith('.strm')) throw new Error('AI 识别需要实际视频，STRM 媒体请使用在线字幕')
      const payload: GenerateRequest = { version: 1, request_id: newRequestId(), media: file, profile_id: profileId, source_language: source === 'auto' ? undefined : source, target_language: target, translate, bilingual: translate && bilingual, callback: true, source_subtitle: subtitle && sourcePolicy === 'matched_external' ? { name: subtitle.name, path: subtitle.path, language: source === 'auto' ? '' : source, format: subtitle.name.split('.').pop()!.toLowerCase() } : undefined, source_policy: sourcePolicy, language_preference: preference, reuse_job_id: sourcePolicy === 'reuse' ? reuse.trim() : undefined }
      const receipt = await request<Receipt>('/ai', payload)
      if (!receipt?.job_id || !receipt.request_id) throw new Error('后端未返回任务编号或请求编号，请刷新队列确认提交结果')
      return receipt
    }, 'AI 字幕生成已加入队列。', 'info')
    if (result.ok) onQueued(result.data)
  }
  return <Surface className="stack">
    <SectionHeader title="AI 字幕生成" description="按来源策略提取字幕或识别语音，按需翻译，完成后自动写入媒体目录。" actions={<Badge tone="accent">AI 字幕</Badge>} />
    <div className="target-summary"><span className="muted">当前目标</span><strong>{file ? mediaName(file) : '尚未选择媒体'}</strong>{media.length > 1 && <Select aria-label="AI 目标媒体" value={file ? mediaKey(file) : ''} options={media.map(item => ({ value: mediaKey(item), label: mediaName(item) }))} onValueChange={setTargetMedia} disabled={action.busy} />}</div>
    <Field label="处理方案">{id => <Select id={id} value={profileId} disabled={action.busy} options={[{ value: '', label: '请选择处理方案' }, ...(ai?.profiles || []).map(item => ({ value: item.id, label: item.name }))]} onValueChange={setProfile} />}</Field>
    <div className="form-grid">
      <Field label="字幕来源">{id => <Select id={id} value={sourcePolicy} onValueChange={value => setSourcePolicy(value as SourcePolicy)} options={SOURCE_POLICIES} disabled={action.busy} />}</Field>
      <Field label="来源语言偏好">{id => <Select id={id} value={preference} onValueChange={value => setPreference(value as LanguagePreference)} options={LANGUAGE_PREFERENCES} disabled={action.busy} />}</Field>
      <Field label="音频语言">{id => <Select id={id} value={source} onValueChange={setSource} options={[{ value: 'auto', label: '自动识别' }, ...SPEECH_LANGUAGES]} disabled={action.busy} />}</Field>
      <Field label="翻译目标语言">{id => <Select id={id} value={target} onValueChange={setTarget} options={[...SPEECH_LANGUAGES, { value: 'chs', label: '简体中文' }, { value: 'cht', label: '繁体中文' }]} disabled={!translate || action.busy} />}</Field>
    </div>
    {sourcePolicy === 'matched_external' && <><LoadError error={inventory.error} retry={() => void inventory.refresh()} /><Field label="原文字幕" hint="从当前媒体的外挂文本字幕中选择。">{id => <Select id={id} value={subtitle?.path || ''} disabled={action.busy || inventory.loading} options={[{ value: '', label: inventory.loading ? '正在读取字幕…' : sourceSubtitles.length ? '请选择原文字幕' : '当前媒体没有外挂文本字幕' }, ...sourceSubtitles.map(entry => ({ value: entry.path, label: entry.name }))]} onValueChange={setSubtitlePath} />}</Field></>}
    {sourcePolicy === 'reuse' && <Field label="原文任务编号">{id => <Input id={id} value={reuse} onChange={event => setReuse(event.target.value)} disabled={action.busy} />}</Field>}
    <SettingRow title="翻译字幕" description="识别完成后翻译至目标语言。" control={<Switch aria-label="翻译字幕" checked={translate} disabled={action.busy} onCheckedChange={value => { setTranslate(value); if (!value) setBilingual(false) }} />} />
    <SettingRow title="双语字幕" description="保留原文并逐句附上译文。" control={<Switch aria-label="双语字幕" checked={bilingual} disabled={!translate || action.busy} onCheckedChange={setBilingual} />} />
    {!enabled && <InlineNote tone="warn">请在右上角插件设置中启用字幕业务和 AI 字幕。</InlineNote>}
    {enabled && !ai?.profiles.length && <InlineNote tone="warn">请先在右上角插件设置中添加 AI 处理方案。</InlineNote>}
    <Button variant="primary" loading={action.busy} disabled={!file || !valid} onClick={() => void generate()}><Sparkles size={16} />生成字幕</Button>
  </Surface>
}
