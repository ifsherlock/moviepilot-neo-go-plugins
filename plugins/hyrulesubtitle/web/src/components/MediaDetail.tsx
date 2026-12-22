import { useState } from 'react'
import { ArrowLeft, Captions, CaptionsOff, FileUp, Globe, RefreshCw, Sparkles } from 'lucide-react'
import { Badge, Button, Checkbox, DataTable, EmptyState, SectionHeader, SegmentedControl, Surface } from '../ui'
import { catalogTypeName, type CatalogItem, type CatalogTarget } from '../catalog'
import { mediaKey, mediaName, type Media } from '../types'
import { Inventory } from './Inventory'
import { LoadError, formatBytes } from './Common'
export type MediaOperation = 'upload' | 'online' | 'generate'
interface Props {
  item?: CatalogItem
  targets: CatalogTarget[]
  seasons: number[]
  loading: boolean
  error: string
  revision: number
  onBack: () => void
  onRefresh: () => void
  onChanged: () => void
  onOperation: (operation: MediaOperation, media: Media[]) => void
}
function SubtitleButton({ target, onClick }: { target: CatalogTarget; onClick: () => void }) {
  const count = target.subtitle_count
  const status = count == null ? '查看外挂字幕' : count === 0 ? '暂无外挂字幕' : '已有 ' + count + ' 份外挂字幕'
  const Icon = count === 0 ? CaptionsOff : Captions
  return <Button size="xs" variant="ghost" title={status} aria-label={'查看字幕 ' + (target.name || mediaName(target))} aria-description={status} onClick={onClick}>
    <Icon size={16} aria-hidden className={(count ?? 0) > 0 ? 'subtitle-present' : 'subtitle-muted'} />字幕
  </Button>
}
export function MediaDetail({ item, targets, seasons, loading, error, revision, onBack, onRefresh, onChanged, onOperation }: Props) {
  const [season, setSeason] = useState('all')
  const [selectedKeys, setSelectedKeys] = useState<string[]>([])
  const [inventoryKey, setInventoryKey] = useState<string>()
  const visible = targets.filter(target => season === 'all' || target.season === Number(season))
  const selected = visible.filter(target => selectedKeys.includes(mediaKey(target)))
  const scope = selected.length ? selected : visible
  const inventory = visible.find(target => mediaKey(target) === inventoryKey) || (visible.length === 1 ? visible[0] : undefined)
  const allSelected = visible.length > 0 && visible.every(target => selectedKeys.includes(mediaKey(target)))
  const toggle = (target: Media) => setSelectedKeys(keys => keys.includes(mediaKey(target)) ? keys.filter(key => key !== mediaKey(target)) : [...keys, mediaKey(target)])
  const disabled = loading || !scope.length
  return <section className="stack" aria-label="媒体详情">
    <Surface className="stack">
      <div className="row spread wrap"><div className="row"><Button variant="ghost" size="icon-sm" aria-label="返回媒体列表" onClick={onBack}><ArrowLeft size={18} /></Button><SectionHeader title={item?.title || (targets.length === 1 ? mediaName(targets[0]) : '所选媒体')} description={(item ? catalogTypeName(item.media_type) + (item.year ? ' · ' + item.year : '') + ' · ' : '') + targets.length + ' 个媒体文件'} /></div><Button size="sm" variant="secondary" disabled={loading} onClick={onRefresh}><RefreshCw size={14} />刷新列表</Button></div>
      {seasons.length > 0 && <SegmentedControl ariaLabel="选择季" value={season} onValueChange={value => { setSeason(value); setSelectedKeys([]); setInventoryKey(undefined) }} options={[{ value: 'all', label: '全部季' }, ...seasons.map(value => ({ value: String(value), label: value === 0 ? '特别篇' : '第 ' + value + ' 季' }))]} />}
      <LoadError error={error} retry={onRefresh} />
      <div className="row spread wrap"><span className="muted tabular-nums">当前 {visible.length} 个目标 · 已选 {selected.length} 个</span><div className="row wrap">
        <Button size="sm" variant="ghost" disabled={!visible.length} onClick={() => setSelectedKeys(allSelected ? [] : visible.map(mediaKey))}>{allSelected ? '取消全选' : '全选当前列表'}</Button>
        <Button size="sm" variant="primary" disabled={disabled} onClick={() => onOperation('upload', scope)}><FileUp size={14} />{selected.length ? '上传选中字幕' : '上传字幕'}</Button><Button size="sm" variant="secondary" disabled={disabled} onClick={() => onOperation('online', scope)}><Globe size={14} />在线字幕</Button>
        <Button size="sm" variant="secondary" disabled={disabled} onClick={() => onOperation('generate', scope)}><Sparkles size={14} />AI 生成</Button>
      </div></div>
      <DataTable className="inset-table" data={visible} loading={loading} emptyTitle="没有可用媒体目标" emptyDescription="可刷新列表，或通过高级目录浏览选择媒体。" columns={[
        { id: 'select', header: '选择', cell: ({ row }) => <Checkbox aria-label={'选择 ' + (row.original.name || mediaName(row.original))} checked={selectedKeys.includes(mediaKey(row.original))} onCheckedChange={() => toggle(row.original)} /> },
        { id: 'name', header: '媒体文件', cell: ({ row }) => <div className="stack compact"><strong>{row.original.name || mediaName(row.original)}</strong><span className="mono muted break">{row.original.path}</span></div> },
        { id: 'episode', header: '季集', cell: ({ row }) => <span className="tabular-nums muted">{[row.original.season != null ? 'S' + row.original.season : '', row.original.episode != null ? 'E' + row.original.episode : ''].filter(Boolean).join(' ') || '—'}</span> },
        { accessorKey: 'size', header: '大小', cell: ({ row }) => <span className="tabular-nums muted">{formatBytes(row.original.size)}</span> },
        { id: 'actions', header: '操作', cell: ({ row }) => <div className="row wrap">
          <SubtitleButton target={row.original} onClick={() => setInventoryKey(mediaKey(row.original))} />
          <Button size="xs" variant="ghost" onClick={() => onOperation('upload', [row.original])}>上传</Button>
          <Button size="xs" variant="ghost" onClick={() => onOperation('online', [row.original])}>在线</Button>
          <Button size="xs" variant="ghost" disabled={row.original.path.toLowerCase().endsWith('.strm')} onClick={() => onOperation('generate', [row.original])}>AI</Button>
        </div> },
      ]} />
    </Surface>
    {inventory && <section className="stack"><div className="row wrap"><Badge>{inventory.name || mediaName(inventory)}</Badge><span className="muted">外挂字幕</span></div><Inventory media={[inventory]} revision={revision} onChanged={onChanged} /></section>}
    {!targets.length && !loading && !error && <EmptyState title="此资源暂无可操作视频" description="请检查媒体库整理结果。" />}
  </section>
}
