import { Plus, Trash2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { Badge, Button, DangerConfirmDialog, EmptyState, InlineNote, Input, SectionHeader, Well } from '../ui'
import type { Profile } from '../types'
import { newRequestId } from '../requestId'
import { Field } from './Common'
import { EndpointEditor } from './EndpointEditor'
export function ProfileEditor({ profiles, onChange, savedIds, dirty }: { profiles: Profile[]; onChange: (profiles: Profile[]) => void; savedIds: string[]; dirty: boolean }) {
  const [remove, setRemove] = useState<string>()
  const names = useRef<(HTMLInputElement | null)[]>([])
  const pendingFocus = useRef<number | null>(null)
  // Editing an ID must not change a draft row's identity or saved status.
  const rows = useRef(new WeakMap<Profile, { key: string; saved: boolean }>())
  const identity = (profile: Profile) => {
    let row = rows.current.get(profile)
    if (!row) {
      row = { key: newRequestId(), saved: savedIds.includes(profile.id) }
      rows.current.set(profile, row)
    }
    return row
  }
  const update = (index: number, change: Partial<Profile>) => onChange(profiles.map((profile, at) => {
    if (at !== index) return profile
    const updated = { ...profile, ...change }
    rows.current.set(updated, identity(profile))
    return updated
  }))
  const add = () => {
    // IDs only identify entries in this config; sandbox HTTP pages need no UUID API.
    // Reserve saved IDs too, so a replacement cannot inherit a removed entry's key.
    const used = new Set([...savedIds.map(id => id.trim()), ...profiles.map(profile => profile.id.trim())])
    let sequence = 1
    while (used.has('profile-' + sequence)) sequence++
    pendingFocus.current = profiles.length
    const profile: Profile = { id: 'profile-' + sequence, name: '新处理方案', transcription: { engine: 'openai', base_url: '', api_key: '', model: 'whisper-1' }, translation: { base_url: '', api_key: '', model: '' } }
    rows.current.set(profile, { key: newRequestId(), saved: false })
    onChange([...profiles, profile])
  }
  useEffect(() => {
    if (pendingFocus.current === null) return
    const input = names.current[pendingFocus.current]
    pendingFocus.current = null
    input?.focus()
    input?.scrollIntoView({ block: 'nearest' })
  }, [profiles.length])
  return <section className="stack">
    <SectionHeader title="AI 处理方案" description="每个方案包含一组语音识别接口和一组翻译接口。" actions={<Button variant="secondary" size="sm" onClick={add}><Plus size={14} />添加方案</Button>} />
    {profiles.some(profile => !identity(profile).saved) && <InlineNote tone="info" role="status">已添加处理方案，填写接口后请保存配置。</InlineNote>}
    {!profiles.length && <EmptyState title="还没有处理方案" description="添加服务地址和模型后即可生成 AI 字幕。" />}
    {profiles.map((profile, index) => {
      const row = identity(profile)
      return <Well key={row.key} className="stack">
        <div className="row spread"><strong>{profile.name || '未命名方案'}</strong><div className="row"><Badge>{profile.id}</Badge><Button variant="ghost" size="icon-sm" aria-label={'删除方案 ' + profile.name} onClick={() => setRemove(row.key)}><Trash2 size={14} /></Button></div></div>
        <div className="form-grid"><Field label="方案名称">{id => <Input id={id} ref={input => { names.current[index] = input }} value={profile.name} onChange={event => update(index, { name: event.target.value })} />}</Field><Field label="方案 ID" hint={row.saved ? '已有方案 ID 固定，确保留空密钥仍能正确保留。' : '识别与翻译任务使用的方案标识。'}>{id => <Input id={id} className="mono" value={profile.id} disabled={row.saved} onChange={event => update(index, { id: event.target.value })} />}</Field></div>
        <EndpointEditor profileId={profile.id} kind="transcription" value={profile.transcription} onChange={transcription => update(index, { transcription })} saved={!dirty && row.saved} />
        <EndpointEditor profileId={profile.id} kind="translation" value={profile.translation} onChange={translation => update(index, { translation })} saved={!dirty && row.saved} />
      </Well>
    })}
    <DangerConfirmDialog open={!!remove} onOpenChange={value => { if (!value) setRemove(undefined) }} title="删除这个处理方案？" description="保存配置后生效；如果它是默认方案，请同时选择新的默认方案。" confirmText="删除方案" onConfirm={() => { onChange(profiles.filter(profile => identity(profile).key !== remove)); setRemove(undefined) }} />
  </section>
}
