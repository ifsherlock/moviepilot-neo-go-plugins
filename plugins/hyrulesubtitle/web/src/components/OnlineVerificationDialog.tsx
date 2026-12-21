import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { ApiError, request } from '../api'
import { useResource } from '../hooks'
import { notify, shortMessage } from '../messages'
import { challengePath } from '../onlineChallenges'
import type { OnlineChallengeResult } from '../types'
import { Button, Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, InlineNote, Input } from '../ui'
import { Field, LoadError } from './Common'
import { WechatIcon, WechatPrompt } from './WechatPrompt'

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
  const [pending, setPending] = useState<'resume' | 'cancel'>()
  const [error, setError] = useState('')
  const sequence = useRef(0)
  const view = updated || resource.data
  const challenge = view?.challenge
  const deadline = challenge ? Date.parse(challenge.expires_at) : NaN
  const remaining = Number.isFinite(deadline) ? Math.max(0, Math.ceil((deadline - now) / 1000)) : undefined
  const countdown = remaining === undefined ? '' : Math.floor(remaining / 60) + ':' + String(remaining % 60).padStart(2, '0')
  const expired = view?.status === 'expired' || (remaining === 0 && (view?.status === 'waiting_verification' || view?.status === 'resuming'))
  const waiting = view?.status === 'waiting_verification' && !expired
  const resuming = view?.status === 'resuming' && !expired
  const wechat = challenge?.kind === 'wechat'
  const code = wechat && /^[0-9]{6}$/.test(challenge.code || '') ? challenge.code : undefined
  const expiredMessage = verificationOnly ? '验证已过期，请重新发起验证。' : '验证已过期，请重新下载。'
  const link = challenge && !wechat && pageLink(challenge.page_url)
  const close = () => {
    sequence.current++
    onClose()
  }
  useEffect(() => () => { sequence.current++ }, [id])
  useEffect(() => {
    if (!waiting && !resuming) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [waiting, resuming])

  // 取消可以打断正在进行的查询，晚到的响应不能再交接任务或通知用户。
  const submit = async (operation: 'resume' | 'cancel') => {
    if (pending === 'cancel' || (pending && operation === 'resume') || Date.now() >= deadline) return
    const ticket = ++sequence.current
    setPending(operation)
    setError('')
    let next: OnlineChallengeResult
    try {
      const body = operation === 'resume' && challenge?.kind === 'captcha' ? { captcha_code: captcha.trim() } : {}
      next = resuming && operation === 'resume'
        ? await request<OnlineChallengeResult>(challengePath(id))
        : await request<OnlineChallengeResult>(challengePath(id) + '/' + operation, body)
    } catch (cause) {
      if (sequence.current !== ticket || Date.now() >= deadline) return
      if (cause instanceof ApiError && cause.status === 410 && view) {
        setUpdated({ ...view, status: 'expired' })
        return
      }
      const message = shortMessage(cause)
      setError(message)
      void notify('error', message)
      return
    } finally {
      if (sequence.current === ticket) setPending(undefined)
    }
    if (sequence.current !== ticket || Date.now() >= deadline) return
    setUpdated(next)
    if (next.status === 'waiting_verification' || next.status === 'resuming') {
      setChecked(next.challenge.kind === 'captcha' && challenge?.kind === 'captcha')
      return
    }
    onOutcome(next)
    if (next.status === 'verified') void notify('success', 'SubHD 验证通过，下载时将复用当前会话。')
    else if (next.status === 'cancelled') void notify('info', '已取消人工验证。')
    else if (next.continuation_job_id) void notify('info', '验证通过，已继续下载与写入。')
    else return
    close()
  }
  const check = useEffectEvent(() => { void submit('resume') })
  const polling = (resuming || (waiting && !!code && !!countdown)) && !pending && !error
  useEffect(() => {
    if (!polling) return
    // 请求一发出就使这轮定时器失效，避免界面刷新前重复查询。
    const ticket = sequence.current
    const timer = window.setInterval(() => {
      if (sequence.current === ticket) check()
    }, 5000)
    return () => window.clearInterval(timer)
  }, [polling, view])
  return <Dialog open onOpenChange={open => { if (!open) close() }}>
    <DialogContent size="sm" className={wechat ? 'max-w-[420px]' : undefined}>
      <DialogHeader className={wechat ? 'border-0' : undefined}>
        <DialogTitle className="row">{wechat && <WechatIcon />}{wechat || verificationOnly ? 'SubHD 公众号验证' : '完成字幕下载验证'}</DialogTitle>
        <DialogDescription className={wechat ? 'sr-only' : undefined}>{verificationOnly ? '验证通过后，后续下载会使用这个会话。' : '完成站点要求后，继续这次字幕下载与写入。'}</DialogDescription>
      </DialogHeader>
      <DialogBody className={wechat ? 'stack wechat-body' : 'stack'}>
        <LoadError error={resource.error} retry={() => void resource.refresh()} />
        {!view && resource.loading && <p className="muted">正在读取验证信息…</p>}
        {expired && <p role="timer">{expiredMessage}</p>}
        {view?.status === 'cancelled' && <p role="status">验证已取消。</p>}
        {resuming && !error && <p role="status">正在检查验证状态…</p>}
        {view?.status === 'failed' && <p role="alert">{verificationOnly ? '验证失败，请重新发起验证。' : '验证失败，请重新下载。'}</p>}
        {waiting && wechat && (code && countdown
          ? <WechatPrompt key={code} code={code} countdown={countdown} paused={!!error} />
          : <InlineNote tone="warn">未获取到有效的六位验证数字，请关闭后重新发起验证。</InlineNote>)}
        {waiting && challenge && !wechat && <>
          <p>{challenge.message}</p>
          {challenge.kind === 'captcha' && <>
            {challenge.content && (challenge.content_type === 'image/svg+xml' ? <iframe title="下载图形验证码" sandbox="" src={'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(challenge.content)} /> : <p>{challenge.content}</p>)}
            <Field label="人工验证码">{field => <Input id={field} value={captcha} onChange={event => setCaptcha(event.target.value)} autoComplete="off" disabled={!!pending} />}</Field>
          </>}
          {challenge.kind === 'browser' && <InlineNote tone="warn">此验证需要在浏览器中完成，请打开站点页面处理。插件不会自动通过验证。</InlineNote>}
          {link && <a href={link} target="_blank" rel="noopener noreferrer">打开站点验证页面</a>}
          {countdown && <p className="muted tabular-nums" role="timer">验证剩余 {countdown}</p>}
          {checked && <InlineNote tone="warn">站点尚未确认验证完成，请完成后再次检查。</InlineNote>}
        </>}
        {!expired && challenge?.error && <InlineNote tone="err">{shortMessage(challenge.error)}</InlineNote>}
        {!expired && error && <p role="alert">{error}</p>}
      </DialogBody>
      <DialogFooter className="flex-wrap py-2">
        {waiting || resuming ? <>
          {!verificationOnly && <Button variant="ghost" onClick={close}>稍后处理</Button>}
          <Button variant="ghost" className={wechat ? 'text-[var(--accent-text)]' : undefined} loading={pending === 'cancel'} onClick={() => void submit('cancel')}>取消验证</Button>
          {waiting && challenge?.kind === 'captcha' && <Button variant="primary" loading={pending === 'resume'} disabled={!!pending || !captcha.trim()} onClick={() => void submit('resume')}>提交验证码并继续</Button>}
          {error && (wechat || resuming) && <Button variant="primary" onClick={() => void submit('resume')}>重试</Button>}
        </> : view && <Button variant="ghost" onClick={close}>知道了</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>
}
