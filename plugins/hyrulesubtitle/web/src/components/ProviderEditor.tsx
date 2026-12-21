import { useEffect, useRef, useState } from 'react'
import { Plus, Trash2 } from 'lucide-react'
import { Badge, Button, DangerConfirmDialog, EmptyState, Input, SectionHeader, Select, SettingRow, Switch, Well } from '../ui'
import { useAction } from '../hooks'
import { notify } from '../messages'
import { startSubHDVerification } from '../onlineChallenges'
import { OnlineVerificationDialog } from './OnlineVerificationDialog'
import { PROVIDERS, type ProviderConfig } from '../types'
import { Field } from './Common'

function SubHDVerification({ enabled }: { enabled: boolean }) {
  const action = useAction()
  const [challengeId, setChallengeId] = useState('')
  const [grant, setGrant] = useState<{ expiresAt?: string }>()
  const expires = Date.parse(grant?.expiresAt || '')
  const verified = !!grant && !(expires <= Date.now())
  const expiry = verified && expires > 0 ? new Date(expires).toLocaleString('zh-CN', { dateStyle: 'medium', timeStyle: 'short' }) : ''
  const start = async () => {
    const result = await action.run(() => startSubHDVerification(verified), '')
    if (!result.ok) return
    if (result.data.status === 'verified') {
      setGrant(result.data)
      void notify('success', 'SubHD 已验证，当前会话有效。')
      return
    }
    setChallengeId(result.data.id)
  }
  return <>
    <SettingRow title={<span className="row">公众号验证{verified && <Badge tone="ok">已验证</Badge>}</span>}
      description={!enabled ? '请先启用 SubHD 并保存配置。' : verified ? (expiry ? '有效至 ' + expiry : '当前授权有效。') + ' 续期成功后才会替换原授权。' : '搜索无需验证。可提前验证，也可在下载时验证。修改配置后请先保存。'}
      control={<Button variant="secondary" size="sm" loading={action.busy} disabled={!enabled || action.busy} onClick={() => void start()}>{verified ? '立即续期' : '开始验证'}</Button>} />
    {challengeId && <OnlineVerificationDialog id={challengeId} verificationOnly onClose={() => setChallengeId('')}
      onOutcome={view => { if (view.status === 'verified') setGrant({ expiresAt: view.grant_expires_at }) }} />}
  </>
}

export function ProviderEditor({ providers, onChange }: { providers: Record<string, ProviderConfig>; onChange: (providers: Record<string, ProviderConfig>) => void }) {
  const [newId, setNewId] = useState('')
  const [remove, setRemove] = useState<string>()
  const initializedSubHD = useRef(false)
  useEffect(() => {
    const provider = providers.subhd
    if (!provider) { initializedSubHD.current = false; return }
    if (initializedSubHD.current) return
    initializedSubHD.current = true
    if (!provider.user_agent && !provider.user_agent_configured) onChange({ ...providers, subhd: { ...provider, user_agent: navigator.userAgent } })
  }, [providers, onChange])
  const update = (key: string, change: Partial<ProviderConfig>) => onChange({ ...providers, [key]: { ...providers[key], ...change } })
  const available = PROVIDERS.filter(provider => !providers[provider.value])
  return <section className="stack">
    <SectionHeader title="在线字幕服务商" description="来源和字段与后端支持的五个字幕协议保持一致。" />
    {available.length > 0 && <div className="row"><Select aria-label="添加字幕来源" value={newId} options={[{ value: '', label: '选择要添加的字幕来源' }, ...available]} onValueChange={setNewId} /><Button variant="secondary" size="sm" disabled={!newId} onClick={() => { onChange({ ...providers, [newId]: { enabled: true } }); setNewId('') }}><Plus size={14} />添加</Button></div>}
    {!Object.keys(providers).length && <EmptyState title="尚未配置字幕来源" description="选择来源并填写其需要的凭据。" />}
    {Object.entries(providers).map(([key, provider]) => {
      const apiSource = ['opensubtitles', 'assrt', 'subdl'].includes(key)
      return <Well key={key} className="stack">
        <div className="row spread"><strong>{PROVIDERS.find(item => item.value === key)?.label || key}</strong><Button variant="ghost" size="icon-sm" aria-label={'删除服务商 ' + key} onClick={() => setRemove(key)}><Trash2 size={14} /></Button></div>
        <SettingRow title="启用此来源" control={<Switch aria-label={'启用 ' + key} checked={provider.enabled === true} onCheckedChange={enabled => update(key, { enabled })} />} />
        <div className="form-grid"><Field label={apiSource ? 'API 地址' : '站点地址'} hint="留空使用服务商默认地址。">{id => <Input id={id} type="url" value={(apiSource ? provider.api_url : provider.base_url) || ''} onChange={event => update(key, apiSource ? { api_url: event.target.value } : { base_url: event.target.value })} />}</Field>
        {apiSource && <Field label="API 密钥" hint={provider.api_key_configured ? '已配置；留空保留。' : '留空保留已有值。'}>{id => <Input id={id} type="password" autoComplete="new-password" value={provider.api_key || ''} onChange={event => update(key, { api_key: event.target.value })} />}</Field>}
        {key === 'opensubtitles' && <><Field label="用户名">{id => <Input id={id} autoComplete="off" value={provider.username || ''} onChange={event => update(key, { username: event.target.value })} />}</Field><Field label="密码" hint={provider.password_configured ? '已配置；留空保留。' : '下载字幕需要登录凭据。'}>{id => <Input id={id} type="password" autoComplete="new-password" value={provider.password || ''} onChange={event => update(key, { password: event.target.value })} />}</Field></>}
        {key === 'subdl' && <Field label="下载地址" hint="留空使用默认下载源。">{id => <Input id={id} type="url" value={provider.download_base_url || ''} onChange={event => update(key, { download_base_url: event.target.value })} />}</Field>}</div>
        {key === 'subhd' && <Field label="浏览器 User-Agent" hint="首次自动读取，保存后固定；可重新获取。">{id => <div className="row"><Input id={id} className="mono" value={provider.user_agent || ''} autoComplete="off" onChange={event => update(key, { user_agent: event.target.value })} /><Button variant="secondary" onClick={() => update(key, { user_agent: navigator.userAgent })}>使用当前浏览器</Button></div>}</Field>}
        {key === 'subhd' && <SubHDVerification key={JSON.stringify([provider.enabled, provider.base_url, provider.user_agent])} enabled={provider.enabled === true} />}
        {key === 'subhd' && <SettingRow title="自动发送 SubHD 续期提醒" description="到期前 3 天，每天 19:00 通过 Neo-Go 的「插件」通知发送验证数字。"
          control={<Switch aria-label="自动发送 SubHD 续期提醒" checked={!!provider.auto_renew_notification} onCheckedChange={auto_renew_notification => update(key, { auto_renew_notification })} />} />}
        {key === 'subtitlecat' && <SettingRow title="包含已有翻译字幕" control={<Switch aria-label="包含已有翻译字幕" checked={!!provider.include_translations} onCheckedChange={include_translations => update(key, { include_translations })} />} />}
      </Well>
    })}
    <DangerConfirmDialog open={!!remove} onOpenChange={value => { if (!value) setRemove(undefined) }} title="删除这个字幕来源？" description="保存配置后从在线搜索来源中移除。" confirmText="删除来源" onConfirm={() => { onChange(Object.fromEntries(Object.entries(providers).filter(([key]) => key !== remove))); setRemove(undefined) }} />
  </section>
}
