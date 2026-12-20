import { useEffect, useState } from 'react'
import { RefreshCw, RotateCcw, Square } from 'lucide-react'
import { listOf, request } from '../api'
import { useAction, useResource } from '../hooks'
import { jobMedia } from '../media'
import { shortMessage } from '../messages'
import { isWaitingVerification, jobState } from '../jobState'
import { loadOnlineJobs } from '../onlineChallenges'
import { Badge, Button, ConfirmDialog, DangerConfirmDialog, DataTable, Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle, InlineNote, ProgressBar, SearchInput, SectionHeader, SegmentedControl, Select, Surface } from '../ui'
import { TERMINAL, mediaName, type Job, type OnlineChallengeResult, type WriteRecord } from '../types'
import { LoadError, formatTime } from './Common'
import { OnlineVerificationDialog } from './OnlineVerificationDialog'
const labels: Record<string, string> = { waiting_verification: '等待人工验证', queued: '排队中', running: '处理中', completed: '已完成', failed: '失败', cancelled: '已取消', expired: '验证已过期', written: '已写入', skipped: '已跳过', restored: '已还原', pending: '等待写入' }
const kinds: Record<string, string> = { catalog: '刷新媒体库', apply: '上传写入', online: '在线字幕', auto: '自动字幕', catchup: '整理补偿', ai_completed: 'AI 回写', generate_subtitle: 'AI 生成', download_model: '模型下载', subtitle_completed: '回写通知' }
function tone(state: string): 'ok' | 'err' | 'info' | 'warn' | 'neutral' { if (state === 'waiting_verification') return 'warn'; return ['completed', 'written', 'restored'].includes(state) ? 'ok' : state === 'failed' ? 'err' : ['running', 'queued'].includes(state) ? 'info' : 'neutral' }
type View = 'jobs' | 'ai' | 'history'
export function JobsPanel({ revision, active, onChanged, onVerification, initialView = 'jobs' }: { revision: number; active: boolean; onChanged?: () => void; onVerification?: (view: OnlineChallengeResult) => void; initialView?: 'jobs' | 'ai' }) {
  const [view, setView] = useState<View>(initialView)
  const [queue, setQueue] = useState('generation')
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState('all')
  const [detail, setDetail] = useState<Job | WriteRecord>()
  const [cancel, setCancel] = useState<Job>()
  const [restore, setRestore] = useState<WriteRecord>()
  const [verification, setVerification] = useState<string>()
  useEffect(() => { setView(initialView) }, [initialView])
  const aiQueue = view === 'ai'
  const suffix = aiQueue && queue === 'callbacks' ? '?queue=callbacks' : ''
  const base = aiQueue ? '/ai/jobs' : '/jobs'
  const path = base + suffix
  const jobs = useResource(async () => aiQueue ? listOf(await request<Job[]>(path)) : loadOnlineJobs(), [revision, path], active && view !== 'history')
  const history = useResource(async () => listOf(await request<WriteRecord[]>('/history')), [revision], active && view === 'history')
  const action = useAction()
  useEffect(() => {
    if (!active || view === 'history' || jobs.error || !jobs.data?.some(job => !TERMINAL.has(jobState(job)))) return
    const timer = window.setInterval(() => { if (!document.hidden) void jobs.refresh() }, 4000)
    return () => window.clearInterval(timer)
  }, [active, view, jobs.data, jobs.error, jobs.refresh])
  const control = async (job: Job, operation: 'cancel' | 'retry') => {
    const result = await action.run(() => request(base + '/' + encodeURIComponent(job.id) + '/' + operation + suffix, {}), operation === 'cancel' ? '取消请求已提交。' : '任务已重新加入队列。', 'info')
    if (result.ok) { setCancel(undefined); void jobs.refresh(); onChanged?.() }
  }
  const restoreBackup = async () => {
    if (!restore) return
    const result = await action.run(() => request<WriteRecord>('/restore', { id: restore.id }), '首份原始字幕备份已恢复，库存与历史已刷新。')
    if (result.ok) { setRestore(undefined); void history.refresh(); onChanged?.() }
  }
  const jobName = (job: Job) => { const media = jobMedia(job); return media ? mediaName(media) : kinds[job.kind] || job.kind || job.id }
  const matches = (name: string, state: string) => name.toLowerCase().includes(query.toLowerCase()) && (filter === 'all' || (filter === 'active' ? !TERMINAL.has(state) : state === filter))
  const filteredJobs = (jobs.data || []).filter(job => matches(jobName(job) + ' ' + job.id, jobState(job)))
  const filteredHistory = (history.data || []).filter(item => (mediaName(item.media) + ' ' + item.path).toLowerCase().includes(query.toLowerCase()))
  const options: { value: View; label: string }[] = [{ value: 'jobs', label: '字幕任务' }, { value: 'ai', label: 'AI 生成' }, { value: 'history', label: '写入历史' }]
  const isWriteHistory = view === 'history'
  const showDetail = async (job: Job) => {
    setDetail(job)
    if (!aiQueue) return
    const result = await action.run(() => request<Job>('/ai/jobs/' + encodeURIComponent(job.id) + suffix), '')
    if (result.ok) setDetail(result.data)
  }
  const currentDetail = detail && 'progress' in detail ? jobs.data?.find(job => job.id === detail.id) : undefined
  const jobDetail = detail && 'progress' in detail ? { ...detail, ...currentDetail, result: currentDetail?.result || detail.result } : undefined
  const detailMedia = jobDetail ? jobMedia(jobDetail) : detail && 'media' in detail ? detail.media : undefined
  const openVerification = (job: Job) => { setDetail(undefined); setVerification(job.result?.challenge_id) }
  const verified = (result: OnlineChallengeResult) => { onVerification?.(result); void jobs.refresh() }
  return <section className="stack">
    <Surface className="stack">
      <SectionHeader title="队列与历史" description="运行中的任务每 4 秒刷新；切走页面后停止刷新。" actions={<Button size="sm" variant="secondary" onClick={() => void (isWriteHistory ? history.refresh() : jobs.refresh())}><RefreshCw size={14} />刷新</Button>} />
      <div className="row spread wrap"><SegmentedControl<View> ariaLabel="任务视图" value={view} onValueChange={value => { setView(value); setFilter('all'); setDetail(undefined) }} options={options} /><div className="row filters"><SearchInput aria-label="筛选任务" value={query} onValueChange={setQuery} placeholder="片名或任务编号" />{!isWriteHistory && <Select aria-label="任务状态" value={filter} onValueChange={setFilter} options={[{ value: 'all', label: '全部状态' }, { value: 'active', label: '进行中' }, { value: 'waiting_verification', label: '等待人工验证' }, { value: 'completed', label: '已完成' }, { value: 'failed', label: '失败' }, { value: 'cancelled', label: '已取消' }]} />}</div></div>
      {aiQueue && <Select aria-label="AI 队列类型" value={queue} onValueChange={value => { setQueue(value); setDetail(undefined) }} options={[{ value: 'generation', label: '生成和模型下载' }, { value: 'callbacks', label: '回写通知' }]} />}
      <LoadError error={isWriteHistory ? history.error : jobs.error} retry={() => void (isWriteHistory ? history.refresh() : jobs.refresh())} />
    </Surface>
    {isWriteHistory ? <DataTable data={filteredHistory} loading={history.loading && !history.data} emptyTitle="暂无写入历史" emptyDescription="字幕真正写入、跳过或失败后记录在这里。" columns={[
      { accessorFn: record => mediaName(record.media), id: 'media', header: '媒体', cell: ({ row }) => <Button variant="ghost" size="sm" className="file-name" onClick={() => setDetail(row.original)}>{mediaName(row.original.media)}</Button> },
      { accessorKey: 'path', header: '字幕路径', cell: ({ row }) => <span className="mono break">{row.original.path}</span> },
      { accessorKey: 'source', header: '来源' },
      { accessorKey: 'state', header: '结果', cell: ({ row }) => <Badge tone={tone(row.original.state)}>{labels[row.original.state] || row.original.state}</Badge> },
      { accessorKey: 'created_at', header: '时间', cell: ({ row }) => <span className="tabular-nums">{formatTime(row.original.created_at)}</span> },
      { id: 'restore', header: '操作', cell: ({ row }) => row.original.state === 'written' && <Button size="sm" variant="secondary" disabled={action.busy} aria-label={'恢复备份 ' + row.original.path} onClick={() => setRestore(row.original)}><RotateCcw size={14} />恢复备份</Button> },
    ]} /> : <DataTable data={filteredJobs} loading={jobs.loading && !jobs.data} emptyTitle="队列中没有任务" emptyDescription="提交字幕处理后，可以在这里跟踪状态、查看错误或重试。" columns={[
      { accessorFn: jobName, id: 'media', header: '媒体 / 任务', cell: ({ row }) => <div className="stack compact"><Button size="sm" variant="ghost" className="file-name" onClick={() => void showDetail(row.original)}>{jobName(row.original)}</Button><span className="mono muted tabular-nums">{row.original.id}</span></div> },
      { accessorKey: 'kind', header: '类型', cell: ({ row }) => kinds[row.original.kind] || row.original.kind },
      { accessorFn: jobState, id: 'state', header: '状态', cell: ({ row }) => <Badge tone={tone(jobState(row.original))}>{labels[jobState(row.original)] || jobState(row.original)}</Badge> },
      { accessorFn: job => job.progress.percent, id: 'progress', header: '进度', cell: ({ row }) => <div className="progress-cell"><span className="tabular-nums muted">{row.original.progress.percent}% · {row.original.progress.stage || '等待'}</span><ProgressBar value={row.original.progress.percent} tone={row.original.state === 'failed' ? 'err' : 'accent'} />{row.original.progress.message && <span className="muted break">{shortMessage(row.original.progress.message)}</span>}</div> },
      { accessorKey: 'updated_at', header: '更新时间', cell: ({ row }) => <span className="tabular-nums muted">{formatTime(row.original.updated_at)}</span> },
      { id: 'actions', header: '操作', cell: ({ row }) => isWaitingVerification(row.original) ? <Button variant="tonal" size="sm" onClick={() => openVerification(row.original)}>完成验证</Button> : !TERMINAL.has(jobState(row.original)) ? <Button variant="ghost" size="sm" disabled={action.busy} onClick={() => setCancel(row.original)}><Square size={13} />取消</Button> : ['failed', 'cancelled'].includes(jobState(row.original)) && !row.original.result?.challenge_id && <Button variant="secondary" size="sm" disabled={action.busy} onClick={() => void control(row.original, 'retry')}><RotateCcw size={14} />重试</Button> },
    ]} />}
    <ConfirmDialog open={!!cancel} onOpenChange={value => { if (!value) setCancel(undefined) }} title="取消这个任务？" description="停止尚未完成的处理；之后可重新加入队列。" confirmText="取消任务" loading={action.busy} onConfirm={() => cancel ? control(cancel, 'cancel') : undefined} />
    <DangerConfirmDialog open={!!restore} onOpenChange={open => { if (!open) setRestore(undefined) }} title="恢复这份字幕的首份备份？" description={<span className="stack compact"><span className="mono break">{restore?.path}</span>{action.error && <span role="alert">{action.error}</span>}</span>} impacts={['用首份原始备份替换此字幕当前内容。', '没有备份时后端会返回明确错误，视频和其他字幕保留。']} confirmText="确认恢复备份" loading={action.busy} onConfirm={restoreBackup} />
    <Dialog open={!!detail} onOpenChange={value => { if (!value) setDetail(undefined) }}><DialogContent size="lg"><DialogHeader><DialogTitle>处理详情</DialogTitle><DialogDescription>任务进度、失败原因与输出记录。</DialogDescription></DialogHeader><DialogBody className="stack">
      <div className="detail-grid"><span className="muted">媒体</span><strong>{detailMedia ? mediaName(detailMedia) : jobDetail ? jobName(jobDetail) : '—'}</strong><span className="muted">编号</span><span className="mono tabular-nums break">{detail?.id}</span><span className="muted">路径</span><span className="mono break">{detailMedia?.path || '—'}</span><span className="muted">时间</span><span className="tabular-nums">{formatTime(detail?.created_at)}</span>{jobDetail && <><span className="muted">尝试次数</span><span className="tabular-nums">{jobDetail.attempt}</span><span className="muted">当前阶段</span><span>{jobDetail.progress.stage || '等待'}</span></>}</div>
      {jobDetail && isWaitingVerification(jobDetail) ? <><InlineNote tone="warn">等待人工验证 · {shortMessage(jobDetail.result?.challenge?.message || '在线字幕尚未下载或写入。')}</InlineNote><Button variant="primary" onClick={() => openVerification(jobDetail)}>完成验证</Button></> : <>{(jobDetail?.error || detail?.error) && <p role="alert" className="break">{shortMessage(jobDetail?.error || detail?.error)}</p>}{jobDetail?.progress.message && <p className="muted break">{shortMessage(jobDetail.progress.message)}</p>}</>}
      {jobDetail?.result?.warnings?.map((warning, index) => <InlineNote key={index} tone="warn">{shortMessage(warning)}</InlineNote>)}
      {jobDetail?.result?.writes?.map(record => <div key={record.id} className="row spread"><span className="mono break">{record.path}</span><Badge tone={tone(record.state)}>{labels[record.state] || record.state}</Badge></div>)}
      {jobDetail?.result?.subtitles?.map(subtitle => <div key={subtitle.name} className="row spread"><span className="mono break">{subtitle.name}</span><Badge>{subtitle.language}</Badge></div>)}
    </DialogBody></DialogContent></Dialog>
    {verification && <OnlineVerificationDialog key={verification} id={verification} onClose={() => setVerification(undefined)} onOutcome={verified} />}
  </section>
}
