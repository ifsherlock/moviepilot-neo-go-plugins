import { useEffect, useRef, useState } from 'react'
import { FileUp, Upload, X } from 'lucide-react'
import { request, upload } from '../api'
import { useAction } from '../hooks'
import { Badge, Button, Checkbox, DangerConfirmDialog, EmptyState, InlineNote, Input, SectionHeader, Select, SettingRow, Surface, Switch, Well } from '../ui'
import { LANGUAGES, OVERWRITE, mediaKey, mediaName, type Assignment, type HyruleConfig, type Job, type Media, type UploadSession, type WritePolicy } from '../types'
import { Field, formatBytes, formatTime } from './Common'
interface Draft { enabled: boolean; target: string; language: string; default: boolean; forced: boolean }
export function UploadPanel({ media, config, onQueued }: { media: Media[]; config?: HyruleConfig; onQueued: (job: Job) => void }) {
  const input = useRef<HTMLInputElement>(null)
  const [files, setFiles] = useState<File[]>([])
  const [dragging, setDragging] = useState(false)
  const [language, setLanguage] = useState('')
  const [encoding, setEncoding] = useState('')
  const [format, setFormat] = useState('')
  const [simplify, setSimplify] = useState(false)
  const [policy, setPolicy] = useState<WritePolicy>('skip')
  const [session, setSession] = useState<UploadSession>()
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const [confirm, setConfirm] = useState(false)
  const [localError, setLocalError] = useState('')
  const action = useAction()
  useEffect(() => { if (config) { setPolicy(config.overwrite_policy); setSimplify(config.simplify) } }, [config])
  const selectFiles = (incoming: File[]) => {
    setLocalError('')
    const valid = incoming.filter(file => /[.](srt|ass|ssa|vtt|webvtt|sub|idx|sup|smi|sami|ttml|dfxp|sbv|zip|rar|7z)$/i.test(file.name))
    if (valid.length !== incoming.length) setLocalError('只接收支持的字幕文件和 ZIP / RAR / 7z 压缩包，其他文件已忽略。')
    if (valid.some(file => file.size > 100 * 1024 * 1024)) { setLocalError('单个文件不能超过 100 MiB。'); return }
    setFiles(previous => [...previous, ...valid.filter(file => !previous.some(existing => existing.name === file.name && existing.size === file.size && existing.lastModified === file.lastModified))])
    setSession(undefined)
  }
  const preview = async () => {
    const result = await action.run(async () => {
      if (files.length > 128) throw new Error('一次最多上传 128 个文件')
      const value = await upload<UploadSession>(files, media, { Language: language, Encoding: encoding, Simplify: simplify, TargetFormat: format })
      if (!value?.session_id || !Array.isArray(value.media) || !Array.isArray(value.assets) || value.assets.some(asset => !asset.asset_id)) throw new Error('/upload 返回格式错误：需要 session_id、media、assets[].asset_id')
      return value
    }, '预览已就绪，请检查字幕匹配。', 'info')
    if (!result.ok) return
    const next: Record<string, Draft> = {}
    for (const asset of result.data.assets) next[asset.asset_id] = { enabled: true, target: asset.media && result.data.media.some(file => mediaKey(file) === mediaKey(asset.media!)) ? mediaKey(asset.media) : result.data.media.length === 1 ? mediaKey(result.data.media[0]) : '', language: asset.language || 'und', default: config?.default_subtitle ?? false, forced: false }
    for (const asset of result.data.assets) {
      if (asset.companion_id && next[asset.companion_id]) next[asset.companion_id] = { ...next[asset.asset_id] }
    }
    setDrafts(next); setSession(result.data)
  }
  const targets = session?.media || []
  const update = (id: string, change: Partial<Draft>) => setDrafts(previous => {
    const next = { ...previous, [id]: { ...previous[id], ...change } }
    const companion = session?.assets.find(asset => asset.asset_id === id)?.companion_id
    if (companion && previous[companion]) next[companion] = { ...previous[companion], ...change }
    return next
  })
  const included = session?.assets.filter(asset => drafts[asset.asset_id]?.enabled) || []
  const complete = included.length > 0 && included.every(asset => targets.some(file => mediaKey(file) === drafts[asset.asset_id]?.target))
  const apply = async () => {
    const result = await action.run(async () => {
      if (!session || !complete) throw new Error('请为每条选中的字幕指定有效媒体目标')
      const assignments: Assignment[] = included.map(asset => {
        const draft = drafts[asset.asset_id]
        return { asset_id: asset.asset_id, media: targets.find(file => mediaKey(file) === draft.target)!, language: draft.language, default: draft.default, forced: draft.forced }
      })
      const job = await request<Job>('/apply', { session_id: session.session_id, assignments, overwrite_policy: policy })
      if (!job?.id) throw new Error('后端未返回任务编号，请刷新队列确认提交结果')
      return job
    }, '字幕写入已加入队列。', 'info')
    if (result.ok) { setConfirm(false); setSession(undefined); setFiles([]); onQueued(result.data) }
  }
  return <Surface className="stack">
    <SectionHeader title="上传与匹配" description="预览解包结果，逐条分配媒体，再提交写入任务。" actions={files.length ? <Badge>{files.length} 个文件</Badge> : undefined} />
    <Input ref={input} className="file-input" type="file" multiple accept=".srt,.ass,.ssa,.vtt,.webvtt,.sub,.idx,.sup,.smi,.sami,.ttml,.dfxp,.sbv,.zip,.rar,.7z" aria-label="上传字幕文件" disabled={action.busy} onChange={event => { selectFiles(Array.from(event.target.files || [])); event.target.value = '' }} />
    <Well className={'drop-zone ' + (dragging ? 'is-dragging' : '')} onDragOver={event => { event.preventDefault(); if (!action.busy) setDragging(true) }} onDragLeave={() => setDragging(false)} onDrop={event => { event.preventDefault(); setDragging(false); if (!action.busy) selectFiles(Array.from(event.dataTransfer.files)) }}>
      <FileUp size={28} className="muted" /><strong>拖入字幕或 ZIP / RAR / 7z 压缩包</strong><p className="muted">文本字幕、SUP 图形字幕、SUB / IDX 配对字幕</p><Button variant="secondary" size="sm" disabled={action.busy} onClick={() => input.current?.click()}>选择文件</Button>
    </Well>
    {files.length > 0 && <div className="stack compact">{files.map((file, index) => <div key={file.name + index} className="row spread file-row"><span className="truncate" title={file.name}>{file.name}</span><span className="row"><span className="muted tabular-nums">{formatBytes(file.size)}</span><Button aria-label={'移除 ' + file.name} variant="ghost" size="icon-xs" disabled={action.busy} onClick={() => { setFiles(previous => previous.filter((_, at) => at !== index)); setSession(undefined) }}><X size={14} /></Button></span></div>)}</div>}
    <div className="form-grid"><Field label="语言识别">{id => <Select id={id} value={language} options={[{ value: '', label: '自动检测语言' }, ...LANGUAGES]} disabled={action.busy} onValueChange={value => { setLanguage(value); setSession(undefined) }} />}</Field><Field label="文本编码">{id => <Select id={id} value={encoding} disabled={action.busy} onValueChange={value => { setEncoding(value); setSession(undefined) }} options={[{ value: '', label: '自动检测' }, { value: 'utf-8', label: 'UTF-8' }, { value: 'gb18030', label: 'GB18030 / GBK' }, { value: 'big5', label: 'Big5' }]} />}</Field></div>
    <details><summary>文本转换选项</summary><div className="stack details-content"><Field label="输出格式" hint="图形字幕请选择保留原格式。">{id => <Select id={id} value={format} options={[{ value: '', label: '保留原格式' }, ...['srt', 'ass', 'vtt'].map(value => ({ value, label: value.toUpperCase() }))]} onValueChange={value => { setFormat(value); setSession(undefined) }} />}</Field><SettingRow title="繁体转简体" control={<Switch aria-label="上传字幕繁转简" checked={simplify} onCheckedChange={value => { setSimplify(value); setSession(undefined) }} />} /></div></details>
    {!media.length && <InlineNote tone="info">请先在媒体浏览中选择字幕目标。</InlineNote>}
    {localError && <p className="muted" role="alert">{localError}</p>}
    <Button variant="secondary" loading={action.busy && !confirm} disabled={!files.length || !media.length || action.busy} onClick={() => void preview()}><Upload size={15} />上传并生成预览</Button>
    {session && <section className="stack preview-list">
      <SectionHeader title="预览与分配" description={session.created_at ? '会话创建于 ' + formatTime(session.created_at) + '，24 小时内有效。' : '取消勾选可跳过字幕；本次目标固定为上传时选择的媒体。'} />
      {!session.assets.length && <EmptyState title="未解析到字幕" description="请检查文件格式和编码后重新上传。" />}
      {session.assets.map(asset => {
        const draft = drafts[asset.asset_id]
        if (!draft) return null
        return <Well key={asset.asset_id} className="stack compact">
          <div className="row"><Checkbox aria-label={'写入 ' + asset.name} checked={draft.enabled} onCheckedChange={value => update(asset.asset_id, { enabled: value === true })} /><strong className="break">{asset.name}</strong><Badge>{asset.format}</Badge>{asset.companion_id && <Badge>IDX / SUB 配对</Badge>}</div>
          <div className="row wrap muted tabular-nums"><span>{formatBytes(asset.size)}</span><span>{asset.bitmap ? '图形字幕 · 保留原始字节' : '文本字幕'}</span>{!!asset.season && <span>第 {asset.season} 季</span>}{!!asset.episode && <span>第 {asset.episodes?.length ? asset.episodes.join(' / ') : asset.episode} 集</span>}</div>
          {asset.preview && <details><summary>查看字幕内容预览</summary><pre className="subtitle-preview mono">{asset.preview}</pre></details>}
          <Field label={'目标媒体 · ' + asset.name}>{id => <Select id={id} value={draft.target} disabled={!draft.enabled || action.busy} options={[{ value: '', label: '请选择匹配的媒体' }, ...targets.map(file => ({ value: mediaKey(file), label: mediaName(file) }))]} onValueChange={value => update(asset.asset_id, { target: value })} />}</Field>
          <div className="row"><Select aria-label={asset.name + ' 语言'} value={draft.language} disabled={!draft.enabled || action.busy} options={LANGUAGES.some(item => item.value === draft.language) ? LANGUAGES : [...LANGUAGES, { value: draft.language, label: asset.language_label || draft.language }]} onValueChange={value => update(asset.asset_id, { language: value })} /><label className="row nowrap"><Checkbox checked={draft.default} disabled={!draft.enabled || action.busy} onCheckedChange={value => update(asset.asset_id, { default: value === true })} />默认</label><label className="row nowrap"><Checkbox checked={draft.forced} disabled={!draft.enabled || action.busy} onCheckedChange={value => update(asset.asset_id, { forced: value === true })} />强制</label></div>
        </Well>
      })}
      <Field label="同名文件处理">{id => <Select id={id} value={policy} options={OVERWRITE} onValueChange={value => setPolicy(value as WritePolicy)} disabled={action.busy} />}</Field>
      <Button variant="primary" disabled={!complete || action.busy} loading={action.busy && confirm} onClick={() => policy === 'backup_replace' ? setConfirm(true) : void apply()}>写入所选字幕（{included.length}）</Button>
    </section>}
    <DangerConfirmDialog open={confirm} onOpenChange={setConfirm} title="备份并替换已有字幕？" description="后端会保留原始字幕备份，再替换同名文件。" impacts={['本次提交 ' + included.length + ' 条字幕', '写入在后台队列中执行']} confirmText="确认备份并替换" loading={action.busy} onConfirm={apply} />
  </Surface>
}
