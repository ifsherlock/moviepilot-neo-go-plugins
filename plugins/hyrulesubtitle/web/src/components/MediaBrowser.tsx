import { useEffect, useRef, useState } from 'react'
import { ArrowUp, Folder, Film, RefreshCw } from 'lucide-react'
import { listOf, request } from '../api'
import { useResource } from '../hooks'
import { asMedia, directoryRoots, isVideo } from '../media'
import { Badge, Button, Checkbox, DataTable, Input, SearchInput, SectionHeader, Select, Surface } from '../ui'
import { mediaKey, mediaName, type DirectoryMapping, type DirectoryRoot, type Media, type StorageEntry } from '../types'
import { Field, LoadError, formatBytes } from './Common'
interface Props { selected: Media[]; onSelect: (media: Media[]) => void; revision: number }
export function MediaBrowser({ selected, onSelect, revision }: Props) {
  const roots = useResource(async () => {
    const mappings = listOf(await request<DirectoryMapping[]>('/directories'))
    if (mappings.some(mapping => !mapping.library_path && !mapping.strm_path && !mapping.download_path)) throw new Error('/directories 返回格式错误：需要包含媒体库路径的 DirectoryMapping')
    return directoryRoots(mappings)
  }, [])
  const [location, setLocation] = useState<DirectoryRoot>()
  const [draftPath, setDraftPath] = useState('')
  const [draftStorage, setDraftStorage] = useState('local')
  const [query, setQuery] = useState('')
  const search = useRef<HTMLInputElement>(null)
  useEffect(() => {
    if (!location && roots.data?.length) {
      const first = roots.data[0]; setLocation(first); setDraftPath(first.path); setDraftStorage(first.storage)
    }
  }, [roots.data, location])
  const media = useResource(async () => listOf(await request<StorageEntry[]>('/media?' + new URLSearchParams({ storage: location!.storage, path: location!.path }))), [location?.storage, location?.path, revision], !!location)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (search.current?.closest('[hidden]')) return
      if (event.key !== '/' || (event.target instanceof HTMLElement && event.target.closest('input,textarea,[contenteditable=true]'))) return
      event.preventDefault(); search.current?.focus()
    }
    window.addEventListener('keydown', onKey); return () => window.removeEventListener('keydown', onKey)
  }, [])
  const navigate = (path: string) => { if (location) { setLocation({ ...location, path }); setDraftPath(path); setQuery('') } }
  const toggle = (entry: StorageEntry) => {
    const value = asMedia(entry, location!.storage)
    onSelect(selected.some(item => mediaKey(item) === mediaKey(value)) ? selected.filter(item => mediaKey(item) !== mediaKey(value)) : [...selected, value])
  }
  const files = (media.data || []).filter(entry => entry.is_dir || isVideo(entry)).filter(entry => entry.name.toLowerCase().includes(query.toLowerCase()))
  const videos = files.filter(entry => !entry.is_dir)
  const isSelected = (entry: StorageEntry) => selected.some(item => mediaKey(item) === mediaKey(asMedia(entry, location!.storage)))
  const allSelected = videos.length > 0 && videos.every(isSelected)
  const activeRoot = roots.data?.filter(root => root.storage === location?.storage && (location?.path === root.path || location?.path.startsWith(root.path.replace(/[/]+$/, '') + '/'))).sort((a, b) => b.path.length - a.path.length)[0]
  return <Surface className="stack browser">
    <SectionHeader title="媒体浏览" description="选择字幕目标文件；仅展示目录和支持的视频文件。" actions={<Button size="icon-sm" variant="ghost" aria-label="刷新媒体" onClick={() => { void roots.refresh(); if (location) void media.refresh() }}><RefreshCw size={15} /></Button>} />
    <div className="form-grid">
      <Field label="媒体目录">{id => <Select id={id} value={activeRoot ? mediaKey(activeRoot) : ''} options={[{ value: '', label: '选择已配置目录' }, ...(roots.data || []).map(root => ({ value: mediaKey(root), label: root.name }))]} onValueChange={value => { const root = roots.data?.find(item => mediaKey(item) === value); if (root) { setLocation(root); setDraftPath(root.path); setDraftStorage(root.storage); setQuery('') } }} />}</Field>
      <Field label="筛选文件（/）">{id => <SearchInput ref={search} id={id} value={query} onValueChange={setQuery} placeholder="片名、文件名或集数" />}</Field>
    </div>
    <form className="stack compact" onSubmit={event => { event.preventDefault(); const path = draftPath.trim(); if (path) { setLocation({ name: '当前目录', storage: draftStorage.trim(), path }); setQuery('') } }}>
      <div className="row"><Button size="icon-sm" variant="secondary" aria-label="上一级目录" disabled={!location || !activeRoot || location.path === activeRoot.path} onClick={() => navigate(location!.path.replace(/[/]+$/, '').split('/').slice(0, -1).join('/') || '/')}><ArrowUp size={15} /></Button><Input aria-label="当前路径" className="mono" value={draftPath} onChange={event => setDraftPath(event.target.value)} placeholder="/media" required /><Button size="sm" type="submit" variant="secondary" disabled={!draftPath.trim() || media.loading}>前往</Button></div>
    </form>
    <LoadError error={roots.error} retry={() => void roots.refresh()} /><LoadError error={media.error} retry={() => void media.refresh()} />
    <div className="row spread muted"><span className="tabular-nums">{files.length} 个项目 · 已选 {selected.length} 个媒体</span><div className="row">{selected.length > 0 && <Button size="xs" variant="ghost" onClick={() => onSelect([])}>清除选择</Button>}<Button size="xs" variant="ghost" disabled={!videos.length} onClick={() => onSelect(allSelected ? selected.filter(item => !videos.some(entry => mediaKey(asMedia(entry, location!.storage)) === mediaKey(item))) : [...selected.filter(item => !videos.some(entry => mediaKey(asMedia(entry, location!.storage)) === mediaKey(item))), ...videos.map(entry => asMedia(entry, location!.storage))])}>{allSelected ? '取消本页' : '选择本页'}</Button></div></div>
    <DataTable className="inset-table" data={files} loading={media.loading && !!location} emptyTitle={roots.loading ? '正在读取目录' : '此处没有媒体'} emptyDescription="可切换已配置媒体目录，或检查目录映射。" columns={[
      { id: 'selection', header: '选择', cell: ({ row }) => row.original.is_dir ? <Folder size={16} className="muted" /> : <Checkbox aria-label={'选择 ' + row.original.name} checked={isSelected(row.original)} onCheckedChange={() => toggle(row.original)} /> },
      { accessorKey: 'name', header: '名称', cell: ({ row }) => <Button variant="ghost" size="sm" className="file-name" title={row.original.path} onClick={() => row.original.is_dir ? navigate(row.original.path) : toggle(row.original)}>{row.original.is_dir ? <Folder size={15} /> : <Film size={15} />}<span>{row.original.name}</span></Button> },
      { accessorKey: 'size', header: '大小', cell: ({ row }) => <span className="tabular-nums muted">{row.original.is_dir ? '目录' : formatBytes(row.original.size)}</span> },
    ]} />
    {selected.length > 0 && <div className="row wrap">{selected.map(item => <Badge key={mediaKey(item)} title={item.path}>{mediaName(item)}</Badge>)}</div>}
  </Surface>
}
