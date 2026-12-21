import { useCallback, useEffect, useState } from 'react'
import { request } from './api'
import { useAction, useResource } from './hooks'
import { type CatalogItem, type CatalogQuery, type CatalogTarget, type CatalogStatus } from './catalog'
import { invalidateCatalog, useCatalog, useCatalogTargets } from './catalogQueries'
import { useConfig } from './useConfig'
import { useJobWatch } from './useJobWatch'
import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, InlineNote } from './ui'
import type { Job, Media, Receipt, Status } from './types'
import { CatalogHome } from './components/CatalogHome'
import { WorkspaceActions } from './components/WorkspaceActions'
import { MediaBrowser } from './components/MediaBrowser'
import { MediaDetail, type MediaOperation } from './components/MediaDetail'
import { UploadPanel } from './components/UploadPanel'
import { GeneratePanel } from './components/GeneratePanel'
import { OnlinePanel } from './components/OnlinePanel'
import { JobsPanel } from './components/JobsPanel'
import { OnlineVerificationDialog } from './components/OnlineVerificationDialog'
import { SettingsModal } from './components/SettingsModal'
import { LoadError } from './components/Common'
type Overlay = 'settings' | 'jobs' | 'advanced' | null
export function App() {
  const [overlay, setOverlay] = useState<Overlay>(null)
  const [revision, setRevision] = useState(0)
  const [queueRevision, setQueueRevision] = useState(0)
  const [query, setQuery] = useState<CatalogQuery>({ query: '', type: 'all', page: 1, page_size: 30 })
  const [browseSelected, setBrowseSelected] = useState<Media[]>([])
  const [item, setItem] = useState<CatalogItem>()
  const [manual, setManual] = useState<CatalogTarget[]>([])
  const [operation, setOperation] = useState<{ kind: MediaOperation; media: Media[] }>()
  const [jobView, setJobView] = useState<'jobs' | 'ai'>('jobs')
  const changed = useCallback(() => { setRevision(value => value + 1); void invalidateCatalog() }, [])
  const status = useResource(() => request<Status>('/status'), [revision])
  const config = useConfig(overlay === 'settings' || !!operation)
  const watch = useJobWatch(changed)
  const refresh = useAction()
  const active = !!item || manual.length > 0
  const catalog = useCatalog(query, !active)
  const detail = useCatalogTargets(item)
  const targets = item ? detail.data?.targets || [] : manual
  const showJobs = () => { setOperation(undefined); setOverlay('jobs') }
  const queued = (job: Job) => { watch.add(job.id, 'local'); setJobView('jobs'); changed(); showJobs() }
  const generated = (receipt: Receipt) => { watch.add(receipt.job_id, 'ai', receipt.request_id); setJobView('ai'); changed(); showJobs() }
  const indexing = catalog.data?.refreshing
  useEffect(() => {
    if (active || !indexing || catalog.error) return
    const timer = window.setInterval(() => { if (!document.hidden && !catalog.loading) void catalog.refresh() }, 4000)
    return () => window.clearInterval(timer)
  }, [active, indexing, catalog.error, catalog.loading, catalog.refresh])
  const refreshCatalog = async () => {
    await refresh.run(async () => {
      const index = await request<CatalogStatus>('/catalog/refresh', {})
      if (index.error || index.state === 'error') throw new Error('/catalog/refresh · ' + (index.error || '媒体库索引失败'))
      await invalidateCatalog(); await status.refresh()
    }, '已请求刷新媒体库清单。', 'info')
  }
  const retryCatalog = () => { if (catalog.indexFailed) void refreshCatalog(); else void catalog.refresh() }
  const enterManual = () => { setItem(undefined); setManual(browseSelected); setOverlay(null) }
  const actions = <WorkspaceActions running={status.data?.counts.running} onBrowse={() => setOverlay('advanced')} onJobs={showJobs} onSettings={() => setOverlay('settings')} />
  return <div className={'workbench stack' + (active ? '' : ' catalog-workbench')}>
    {active && <div className="row detail-toolbar" aria-label="媒体操作">{actions}</div>}
    <LoadError error={status.error} retry={() => void status.refresh()} />
    {(config.saved?.enabled ?? status.data?.enabled) === false && <InlineNote tone="warn">字幕业务当前已停用，请点右上角「插件设置」开启。</InlineNote>}
    {watch.count > 0 && <div className="row spread muted"><span className="tabular-nums">正在跟踪 {watch.count} 个字幕任务。</span><Button size="xs" variant="ghost" onClick={() => { showJobs(); void watch.refresh() }}>查看任务进度</Button></div>}
    <div className="catalog-home-slot" hidden={active}><CatalogHome actions={actions} page={catalog.data} query={query} loading={catalog.loading} refreshing={refresh.busy} error={catalog.error} onSearch={setQuery} onRefresh={() => void refreshCatalog()} onRetry={retryCatalog} onOpen={value => { setItem(value); setManual([]) }} /></div>
    {active && <MediaDetail key={item?.id || manual.map(media => media.path).join(',')} item={detail.data?.media || item} targets={targets} seasons={detail.data?.seasons || []} loading={!!item && detail.loading && !detail.data} error={item ? detail.error : ''} revision={revision} onBack={() => { setItem(undefined); setManual([]) }} onRefresh={() => item ? void detail.refresh() : changed()} onChanged={changed} onOperation={(kind, media) => setOperation({ kind, media })} />}
    {overlay === 'settings' && <SettingsModal open={overlay === 'settings'} onOpenChange={open => setOverlay(open ? 'settings' : null)} config={config} />}
    <Dialog open={overlay === 'jobs'} onOpenChange={open => setOverlay(open ? 'jobs' : null)}><DialogContent size="full"><DialogHeader><DialogTitle>队列与历史</DialogTitle><DialogDescription>跟踪后台任务和查看真实处理结果。</DialogDescription></DialogHeader><DialogBody>{overlay === 'jobs' && <><LoadError error={watch.error} retry={() => void watch.refresh()} /><JobsPanel revision={revision + queueRevision} active onChanged={changed} onOpenVerification={watch.openVerification} initialView={jobView} /></>}</DialogBody></DialogContent></Dialog>
    <Dialog open={overlay === 'advanced'} onOpenChange={open => setOverlay(open ? 'advanced' : null)}><DialogContent size="full"><DialogHeader><DialogTitle>高级目录浏览</DialogTitle><DialogDescription>按实际存储目录选文件，作为媒体资源列表之外的补充入口。</DialogDescription></DialogHeader><DialogBody>{overlay === 'advanced' && <MediaBrowser selected={browseSelected} onSelect={setBrowseSelected} revision={revision} />}</DialogBody><DialogFooter><Button variant="primary" disabled={!browseSelected.length} onClick={enterManual}>打开所选媒体（{browseSelected.length}）</Button></DialogFooter></DialogContent></Dialog>
    <Dialog open={!!operation} onOpenChange={open => { if (!open) setOperation(undefined) }}><DialogContent size="xl"><DialogHeader><DialogTitle>{operation?.kind === 'upload' ? '上传字幕' : operation?.kind === 'online' ? '在线字幕' : 'AI 字幕生成'}</DialogTitle><DialogDescription>对所选媒体执行字幕操作，后台任务可在队列中跟踪。</DialogDescription></DialogHeader><DialogBody className="stack"><LoadError error={config.error} retry={() => void config.refresh()} />{operation && (config.loading || !config.saved) ? <span className="muted">{config.error ? '操作配置加载失败，请重试。' : '正在读取操作配置…'}</span> : <>{operation?.kind === 'upload' && <UploadPanel media={operation.media} config={config.saved} onQueued={queued} />}{operation?.kind === 'online' && <OnlinePanel media={operation.media} config={config.saved} onQueued={queued} />}{operation?.kind === 'generate' && <GeneratePanel media={operation.media} config={config.saved} onQueued={generated} />}</>}</DialogBody></DialogContent></Dialog>
    {watch.verificationId && <OnlineVerificationDialog key={watch.verificationId} id={watch.verificationId} onClose={watch.closeVerification}
      onOutcome={view => { watch.verification(view); setQueueRevision(value => value + 1) }} />}
  </div>
}
