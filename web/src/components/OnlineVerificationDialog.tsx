import { useEffect, useState } from 'react'
import { request } from '../api'
import { useAction, useResource } from '../hooks'
import { notify, shortMessage } from '../messages'
import { challengePath } from '../onlineChallenges'
import type { OnlineChallengeResult } from '../types'
import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, InlineNote, Input } from '../ui'
import { Field, LoadError } from './Common'

function pageLink(raw: string) {
  try { const url = new URL(raw); return ['http:', 'https:'].includes(url.protocol) && !url.username && !url.password ? url.href : undefined }
  catch { return undefined }
}
export function OnlineVerificationDialog({ id, verificationOnly = false, onClose, onOutcome }: { id: string; verificationOnly?: boolean; onClose: () => void; onOutcome: (view: OnlineChallengeResult) => void }) {
  const resource = useResource(() => request<OnlineChallengeResult>(challengePath(id)), [id])
  const [updated, setUpdated] = useState<OnlineChallengeResult>()
  const [captcha, setCaptcha] = useState('')
  const [now, setNow] = useState(Date.now)
  const [checked, setChecked] = useState(false)
  const action = useAction()
  const view = updated || resource.data
  const challenge = view?.challenge
  const deadline = challenge ? Date.parse(challenge.expires_at) : NaN
  const remaining = Number.isFinite(deadline) ? Math.max(0, Math.ceil((deadline - now) / 1000)) : undefined
  const expired = view?.status === 'expired' || remaining === 0
  const waiting = view?.status === 'waiting_verification'
  const expiredMessage = verificationOnly ? '验证已过期，请重新发起验证。' : '验证已过期，请重新下载。'
  const link = challenge && pageLink(challenge.page_url)
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [])
  const accept = (next: OnlineChallengeResult) => {
    setUpdated(next)
    if (next.status === 'waiting_verification') { setChecked(true); return }
    onOutcome(next)
    if (next.continuation_job_id || next.status === 'cancelled' || next.status === 'verified') onClose()
  }
  const resume = async () => {
    const result = await action.run(() => request<OnlineChallengeResult>(challengePath(id) + '/resume', challenge?.kind === 'captcha' ? { captcha_code: captcha.trim() } : {}), '')
    if (!result.ok) return
    accept(result.data)
    if (result.data.status === 'verified') void notify('success', 'SubHD 验证通过，下载时将复用当前会话。')
    else if (result.data.continuation_job_id) void notify('info', '验证通过，已继续下载与写入。')
    else if (['failed', 'expired'].includes(result.data.status)) void notify('error', result.data.challenge.error || expiredMessage)
  }
  const cancel = async () => {
    const result = await action.run(() => request<OnlineChallengeResult>(challengePath(id) + '/cancel', {}), '已取消人工验证。', 'info')
    if (result.ok) accept(result.data)
  }
  return <Dialog open onOpenChange={open => { if (!open && !action.busy) onClose() }}><DialogContent size="sm"><DialogHeader>
    <DialogTitle>{verificationOnly ? 'SubHD 公众号验证' : '完成字幕下载验证'}</DialogTitle>
    <DialogDescription>{verificationOnly ? '验证通过后，后续下载会使用这个会话。' : '完成站点要求后，继续这次字幕下载与写入。'}</DialogDescription>
  </DialogHeader>
    <DialogBody className="stack">
      <LoadError error={resource.error} retry={() => void resource.refresh()} />
      {!view && resource.loading && <p className="muted">正在读取验证信息…</p>}
      {challenge && <>
        <p>{challenge.message}</p>
        {challenge.kind === 'wechat' && <><p>请在微信搜索公众号「火星研究社」，发送下面的六位数字。</p><strong className="mono tabular-nums" aria-label="公众号验证数字">{challenge.code}</strong></>}
        {challenge.kind === 'captcha' && <>
          {challenge.content && (challenge.content_type === 'image/svg+xml' ? <iframe title="下载图形验证码" sandbox="" src={'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(challenge.content)} /> : <p>{challenge.content}</p>)}
          <Field label="人工验证码">{field => <Input id={field} value={captcha} onChange={event => setCaptcha(event.target.value)} autoComplete="off" disabled={action.busy || expired} />}</Field>
        </>}
        {challenge.kind === 'browser' && <InlineNote tone="warn">此验证需要在浏览器中完成，请打开站点页面处理。插件不会自动通过验证。</InlineNote>}
        {link && <a href={link} target="_blank" rel="noopener noreferrer">打开站点验证页面</a>}
        {remaining !== undefined && <p className="muted tabular-nums" role="timer">{expired ? expiredMessage : '验证剩余 ' + Math.floor(remaining / 60) + ':' + String(remaining % 60).padStart(2, '0')}</p>}
        {checked && waiting && !expired && <InlineNote tone="warn">站点尚未确认验证完成，请完成后再次检查。</InlineNote>}
        {challenge.error && <InlineNote tone="err">{shortMessage(challenge.error)}</InlineNote>}
      </>}
      {action.error && <p role="alert">{action.error}</p>}
    </DialogBody>
    <DialogFooter><Button variant="ghost" disabled={action.busy} onClick={onClose}>稍后处理</Button><Button variant="secondary" disabled={!view || action.busy} onClick={() => void cancel()}>取消验证</Button>
      {challenge && ['wechat', 'captcha'].includes(challenge.kind) && <Button variant="primary" loading={action.busy} disabled={!waiting || expired || action.busy || challenge.kind === 'captcha' && !captcha.trim()} onClick={() => void resume()}>{verificationOnly ? '检查验证状态' : challenge.kind === 'wechat' ? '我已完成，检查并继续' : '提交验证码并继续'}</Button>}
    </DialogFooter>
  </DialogContent></Dialog>
}
