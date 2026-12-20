import { useState } from 'react'
import { RefreshCw, Star, Trash2 } from 'lucide-react'
import { request } from '../api'
import { useAction, useResource } from '../hooks'
import { Badge, Button, ConfirmDialog, DangerConfirmDialog, DataTable, InlineNote, SectionHeader, Select } from '../ui'
import { mediaKey, mediaName, type Media, type StorageEntry, type SubtitleInventory } from '../types'
import { Field, LoadError, formatBytes, formatTime } from './Common'
interface Mutation { operation: 'delete' | 'default'; media: Media; entry: StorageEntry; default: boolean }
const isDefault = (entry: StorageEntry) => /[.]default[.]/i.test(entry.name)
const isPair = (entry: StorageEntry) => /[.](idx|sub)$/i.test(entry.name)
export function Inventory({ media, revision, onChanged }: { media: Media[]; revision: number; onChanged?: () => void }) {
  const [target, setTarget] = useState('')
  const [mutation, setMutation] = useState<Mutation>()
  const file = media.find(item => mediaKey(item) === target) || media[0]
  const inventory = useResource(() => request<SubtitleInventory>('/subtitles?' + new URLSearchParams({ path: file!.path, storage: file!.storage })), [file?.storage, file?.path, revision], !!file)
  const action = useAction()
  const mutate = async () => {
    if (!mutation) return
    const result = await action.run(() => request('/subtitles/' + mutation.operation, { media: mutation.media, path: mutation.entry.path, default: mutation.default }), mutation.operation === 'delete' ? '所选字幕已删除，库存已刷新。' : '默认字幕标记已更新，库存已刷新。')
    // 配对删除可能只完成其中一份；失败时同样重读真实库存。
    await inventory.refresh()
    if (result.ok) { setMutation(undefined); onChanged?.() }
  }
  const choose = (entry: StorageEntry, operation: Mutation['operation']) => {
    if (file) setMutation({ operation, media: file, entry, default: operation === 'default' && !isDefault(entry) })
  }
  const error = action.error ? <span role="alert">{action.error}</span> : undefined
  return <section className="stack">
    <SectionHeader title="字幕库存" description="读取目标媒体同目录的字幕文件。" actions={<Button size="sm" variant="secondary" disabled={!file || inventory.loading} onClick={() => void inventory.refresh()}><RefreshCw size={14} />刷新库存</Button>} />
    {media.length > 1 && <Field label="查看哪个媒体的字幕">{id => <Select id={id} value={file ? mediaKey(file) : ''} options={media.map(item => ({ value: mediaKey(item), label: mediaName(item) }))} onValueChange={setTarget} />}</Field>}
    <LoadError error={inventory.error} retry={() => void inventory.refresh()} />
    {inventory.data?.subtitles.some(isPair) && <InlineNote tone="info">IDX / SUB 可成对删除。当前默认标记接口逐文件改名，配对字幕暂不提供默认切换。</InlineNote>}
    <DataTable data={inventory.data?.subtitles || []} loading={inventory.loading && !!file} emptyTitle={file ? '这个媒体暂无字幕' : '先选择媒体查看字幕'} emptyDescription="支持外部文本字幕和 SUP、SUB / IDX 图形字幕。" columns={[
      { accessorKey: 'name', header: '字幕文件', cell: ({ row }) => <span className="row wrap"><span className="mono break" title={row.original.path}>{row.original.name}</span>{isDefault(row.original) && <Badge tone="accent">默认</Badge>}</span> },
      { accessorKey: 'size', header: '大小', cell: ({ row }) => <span className="tabular-nums">{formatBytes(row.original.size)}</span> },
      { accessorKey: 'mod_time', header: '修改时间', cell: ({ row }) => <span className="tabular-nums muted">{formatTime(row.original.mod_time)}</span> },
      { id: 'actions', header: '操作', cell: ({ row }) => <div className="row">{!isPair(row.original) && <Button size="xs" variant="ghost" disabled={action.busy} aria-label={(isDefault(row.original) ? '取消默认 ' : '设为默认 ') + row.original.name} onClick={() => choose(row.original, 'default')}><Star size={13} />{isDefault(row.original) ? '取消默认' : '设为默认'}</Button>}<Button size="xs" variant="ghost" disabled={action.busy} aria-label={'删除字幕 ' + row.original.name} onClick={() => choose(row.original, 'delete')}><Trash2 size={13} />删除</Button></div> },
    ]} />
    <DangerConfirmDialog open={mutation?.operation === 'delete'} onOpenChange={open => { if (!open) setMutation(undefined) }} title="删除这份字幕？" description={<span className="stack compact"><span className="mono break">{mutation?.entry.path}</span>{error}</span>} impacts={['只删除这份字幕；若后端识别为 VobSub，会同时删除同名 IDX / SUB 配对文件。', '媒体视频和其他字幕均保留。']} confirmText="确认删除字幕" loading={action.busy} onConfirm={mutate} />
    <ConfirmDialog open={mutation?.operation === 'default'} onOpenChange={open => { if (!open && !action.busy) setMutation(undefined) }} title={mutation?.default ? '将这份字幕设为默认？' : '取消该媒体的默认字幕标记？'} description={<span className="stack compact"><span className="mono break">{mutation?.entry.path}</span><span>{mutation?.default ? '会添加 default 文件名标记，并取消该媒体其他字幕的默认标记。' : '后端将移除该媒体字幕的 default 文件名标记。'}</span>{error}</span>} confirmText={mutation?.default ? '设为默认字幕' : '取消默认标记'} tone="primary" loading={action.busy} onConfirm={mutate} />
  </section>
}
