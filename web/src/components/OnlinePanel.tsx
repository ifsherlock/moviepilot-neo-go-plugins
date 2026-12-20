import { useEffect, useState } from 'react'
import { Download, Search } from 'lucide-react'
import { request } from '../api'
import { useAction } from '../hooks'
import { shortMessage } from '../messages'
import { Badge, Button, ChoiceChip, ConfirmDialog, DataTable, InlineNote, SearchInput, SectionHeader, Select, Surface } from '../ui'
import { LANGUAGES, PROVIDERS, mediaKey, mediaName, type Candidate, type HyruleConfig, type Job, type Media, type SearchResult } from '../types'
import { Field } from './Common'
export function OnlinePanel({ media, config, onQueued }: { media: Media[]; config?: HyruleConfig; onQueued: (job: Job) => void }) {
  const [query, setQuery] = useState('')
  const [target, setTarget] = useState('')
  const [providers, setProviders] = useState<string[] | undefined>()
  const [language, setLanguage] = useState(config?.language || 'zh')
  const [results, setResults] = useState<Candidate[]>([])
  const [sourceErrors, setSourceErrors] = useState<Record<string, string>>({})
  const [searched, setSearched] = useState(false)
  const [candidate, setCandidate] = useState<Candidate>()
  const [searchTarget, setSearchTarget] = useState('')
  const action = useAction()
  const file = media.find(item => mediaKey(item) === target) || media[0]
  const available = PROVIDERS.filter(provider => config?.providers[provider.value]?.enabled === true)
  const selectedProviders = providers ?? available.map(provider => provider.value)
  useEffect(() => { setResults([]); setSourceErrors({}); setSearched(false); setCandidate(undefined); if (file) setQuery(mediaName(file).replace(/[.][^.]+$/, '')) }, [file?.storage, file?.path])
  const search = async () => {
    const result = await action.run(async () => {
      if (!file || !query.trim()) throw new Error('请选择目标媒体并输入关键词')
      if (!selectedProviders.length) throw new Error('请至少选择一个已启用的字幕来源')
      const data = await request<SearchResult>('/online/search', { query: query.trim(), media: file, providers: selectedProviders, languages: [language] })
      if (!Array.isArray(data?.candidates)) throw new Error('/online/search 返回格式错误：缺少 candidates')
      return data
    }, '在线字幕搜索完成。')
    if (result.ok) { setResults(result.data.candidates); setSourceErrors(result.data.errors || {}); setSearchTarget(mediaKey(file)); setSearched(true) }
  }
  const apply = async () => {
    const result = await action.run(async () => {
      if (!file || !candidate || searchTarget !== mediaKey(file)) throw new Error('媒体目标已变化，请重新搜索字幕')
      const job = await request<Job>('/online/apply', { candidate, media: file, language })
      if (!job?.id) throw new Error('后端未返回任务编号，请刷新队列确认提交结果')
      return job
    }, '字幕下载与写入已加入队列。', 'info')
    if (result.ok) { setCandidate(undefined); onQueued(result.data) }
  }
  return <section className="stack">
    <Surface className="stack">
      <SectionHeader title="在线字幕" description="从启用的字幕源搜索，确认后提交下载与写入任务。" />
      <div className="form-grid"><Field label="目标媒体">{id => <Select id={id} value={file ? mediaKey(file) : ''} options={[{ value: '', label: '先到媒体页选择文件' }, ...media.map(item => ({ value: mediaKey(item), label: mediaName(item) }))]} onValueChange={setTarget} disabled={action.busy} />}</Field><Field label="搜索与写入语言">{id => <Select id={id} value={language} onValueChange={setLanguage} options={LANGUAGES} disabled={action.busy} />}</Field></div>
      <form className="row" onSubmit={event => { event.preventDefault(); void search() }}><SearchInput aria-label="在线字幕关键词" value={query} onValueChange={setQuery} placeholder="片名、年份、S01E01…" disabled={action.busy} /><Button type="submit" variant="primary" loading={action.busy && !candidate} disabled={!file || !query.trim() || !selectedProviders.length || action.busy}><Search size={15} />搜索字幕</Button></form>
      <div className="row wrap"><span className="muted">字幕来源</span>{available.map(provider => <ChoiceChip key={provider.value} selected={selectedProviders.includes(provider.value)} disabled={action.busy} onClick={() => setProviders(selectedProviders.includes(provider.value) ? selectedProviders.filter(value => value !== provider.value) : [...selectedProviders, provider.value])}>{provider.label}</ChoiceChip>)}</div>
      {!available.length && <InlineNote tone="warn">请到「设定」启用至少一个字幕来源。</InlineNote>}
      {Object.entries(sourceErrors).map(([source, error]) => <InlineNote key={source} tone="warn">{source}：{shortMessage(error)}</InlineNote>)}
    </Surface>
    <SectionHeader title="搜索结果" description={searched ? '共找到 ' + results.length + ' 条字幕。' : '选择媒体并搜索后展示真实字幕结果。'} />
    <DataTable data={results} loading={action.busy && !candidate} emptyTitle={searched ? '没有找到匹配字幕' : '等待搜索'} emptyDescription={searched ? '尝试缩短片名、增加年份或切换来源。' : '先选定目标媒体，再输入关键词。'} columns={[
      { accessorKey: 'title', header: '字幕名称', cell: ({ row }) => <div className="stack compact"><strong>{row.original.title}</strong><span className="muted">{row.original.provider} · {row.original.format || '未标注格式'}</span></div> },
      { accessorKey: 'language', header: '语言', cell: ({ row }) => <Badge>{row.original.language || '未标注'}</Badge> },
      { id: 'episode', header: '季集', cell: ({ row }) => <span className="tabular-nums muted">{row.original.season ? '第 ' + row.original.season + ' 季 ' : ''}{row.original.episode ? '第 ' + row.original.episode + ' 集' : '—'}</span> },
      { id: 'apply', header: '操作', cell: ({ row }) => <Button size="sm" variant="tonal" disabled={action.busy || !file} onClick={() => setCandidate(row.original)}><Download size={14} />下载并写入</Button> },
    ]} />
    <ConfirmDialog open={!!candidate} onOpenChange={value => { if (!value) setCandidate(undefined) }} title="下载并写入这条字幕？" description={<span className="stack compact"><strong>{candidate?.title}</strong><span>目标：{file ? mediaName(file) : '未选择'}</span><span>同名文件策略：{config?.overwrite_policy === 'backup_replace' ? '备份后替换' : config?.overwrite_policy === 'new_variant' ? '另存新版本' : '跳过'}</span></span>} tone="primary" confirmText="下载并写入" loading={action.busy} onConfirm={apply} />
  </section>
}
