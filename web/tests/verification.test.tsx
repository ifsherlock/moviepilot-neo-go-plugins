import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { JobsPanel } from '../src/components/JobsPanel'
import { OnlineVerificationDialog } from '../src/components/OnlineVerificationDialog'
import { bodyOf, connect, waitingChallenge, waitingJob } from './fixtures'

describe('在线字幕人工验证', () => {
  it('公众号保留前导零，未确认可重试，确认后交接续任务', async () => {
    const waiting = waitingChallenge()
    const resumed = { ...waiting, status: 'queued', continuation_job_id: 'next-1', challenge: { ...waiting.challenge, state: 'completed', code: undefined } }
    let checks = 0
    const fetch = connect(path => path.endsWith('/resume') ? ++checks === 1 ? waiting : resumed : waiting)
    const onOutcome = vi.fn(), onClose = vi.fn()
    render(<OnlineVerificationDialog id="c1" onOutcome={onOutcome} onClose={onClose} />)
    expect(await screen.findByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    expect(screen.getByText(/公众号「火星研究社」/)).toBeInTheDocument()
    expect(screen.getByRole('timer')).toHaveTextContent(/验证剩余 1:0[45]/)
    const resume = screen.getByRole('button', { name: '我已完成，检查并继续' })
    fireEvent.click(resume)
    await screen.findByText('站点尚未确认验证完成，请完成后再次检查。')
    expect(screen.getByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    expect(onOutcome).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
    fireEvent.click(resume)
    await waitFor(() => expect(onOutcome).toHaveBeenCalledWith(resumed))
    expect(onClose).toHaveBeenCalledOnce()
    const calls = fetch.mock.calls.filter(call => call[0].endsWith('/resume'))
    expect(calls).toHaveLength(2)
    for (const call of calls) expect(bodyOf(call)).toEqual({})
    expect(fetch.mock.calls.every(call => call[0].startsWith('/online/challenges/c1'))).toBe(true)
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledWith('验证通过，已继续下载与写入。')
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  })

  it('取消调用challenge接口，稍后处理仅关闭弹窗', async () => {
    const waiting = waitingChallenge()
    const cancelled = { ...waiting, status: 'cancelled' }
    const fetch = connect(path => path.endsWith('/cancel') ? cancelled : waiting)
    const onOutcome = vi.fn(), onClose = vi.fn()
    render(<OnlineVerificationDialog id="c1" onOutcome={onOutcome} onClose={onClose} />)
    await screen.findByLabelText('公众号验证数字')
    fireEvent.click(screen.getByRole('button', { name: '稍后处理' }))
    expect(onClose).toHaveBeenCalledOnce()
    expect(fetch).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: '取消验证' }))
    await waitFor(() => expect(onOutcome).toHaveBeenCalledWith(cancelled))
    expect(bodyOf(fetch.mock.calls.find(call => call[0].endsWith('/cancel'))!)).toEqual({})
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  })

  it('检查出错展示真实原因并保留重试和取消入口', async () => {
    const waiting = waitingChallenge()
    let checks = 0
    connect(path => {
      if (path.endsWith('/resume') && ++checks === 1) throw new Error('站点暂时不可用')
      return waiting
    })
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    const resume = await screen.findByRole('button', { name: '我已完成，检查并继续' })
    fireEvent.click(resume)
    expect(await screen.findByRole('alert')).toHaveTextContent('站点暂时不可用')
    expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledWith('站点暂时不可用')
    expect(screen.getByRole('button', { name: '取消验证' })).toBeEnabled()
    expect(resume).toBeEnabled()
    fireEvent.click(resume)
    await screen.findByText('站点尚未确认验证完成，请完成后再次检查。')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('过期数字码禁止继续且不发起恢复请求', async () => {
    const waiting = waitingChallenge()
    const fetch = connect(() => ({ ...waiting, challenge: { ...waiting.challenge, expires_at: new Date(Date.now() - 1000).toISOString() } }))
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    await screen.findByText('验证已过期，请重新下载。')
    fireEvent.click(screen.getByRole('button', { name: '我已完成，检查并继续' }))
    expect(screen.getByRole('button', { name: '我已完成，检查并继续' })).toBeDisabled()
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('图形验证码隔离展示，仅提交用户人工填写的内容', async () => {
    const waiting = waitingChallenge()
    const captcha = { ...waiting, challenge: { ...waiting.challenge, kind: 'captcha', code: undefined, content: '<svg xmlns="http://www.w3.org/2000/svg"><text>1234</text></svg>', content_type: 'image/svg+xml' } }
    const fetch = connect(() => captcha)
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    const input = await screen.findByRole('textbox', { name: '人工验证码' })
    const image = screen.getByTitle('下载图形验证码')
    expect(image).toHaveAttribute('sandbox', '')
    expect(image.getAttribute('src')).toMatch(/^data:image\/svg\+xml;/)
    const submit = screen.getByRole('button', { name: '提交验证码并继续' })
    expect(submit).toBeDisabled()
    fireEvent.change(input, { target: { value: ' user-code ' } })
    fireEvent.click(submit)
    await waitFor(() => expect(fetch.mock.calls.some(call => call[0].endsWith('/resume'))).toBe(true))
    expect(bodyOf(fetch.mock.calls.find(call => call[0].endsWith('/resume'))!)).toEqual({ captcha_code: 'user-code' })
  })

  it.each(['https://example.invalid/verify', 'javascript:alert(1)'])('browser仅说明与安全链接，无确认成功入口 %s', async page_url => {
    const waiting = waitingChallenge()
    const fetch = connect(() => ({ ...waiting, challenge: { ...waiting.challenge, kind: 'browser', page_url } }))
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    await screen.findByText(/此验证需要在浏览器中完成/)
    expect(screen.queryByRole('button', { name: /继续/ })).not.toBeInTheDocument()
    if (page_url.startsWith('https:')) expect(screen.getByRole('link')).toHaveAttribute('href', page_url)
    else expect(screen.queryByRole('link')).not.toBeInTheDocument()
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  })

  it.each(['行', '详情'])('队列%s入口打开验证并交接取消结果', async entry => {
    const waiting = waitingChallenge()
    const cancelled = { ...waiting, status: 'cancelled' }
    let stopped = false
    connect(path => {
      if (path === '/jobs') return [waitingJob()]
      if (path.endsWith('/cancel')) { stopped = true; return cancelled }
      return stopped ? cancelled : waiting
    })
    const onVerification = vi.fn(), onChanged = vi.fn()
    render(<JobsPanel revision={0} active onVerification={onVerification} onChanged={onChanged} />)
    await screen.findByRole('button', { name: '完成验证' })
    if (entry === '详情') {
      fireEvent.click(screen.getByRole('button', { name: '测试电影' }))
      const detail = await screen.findByRole('dialog', { name: '处理详情' })
      fireEvent.click(within(detail).getByRole('button', { name: '完成验证' }))
    } else fireEvent.click(screen.getByRole('button', { name: '完成验证' }))
    const dialog = await screen.findByRole('dialog', { name: '完成字幕下载验证' })
    await within(dialog).findByLabelText('公众号验证数字')
    fireEvent.click(within(dialog).getByRole('button', { name: '取消验证' }))
    await waitFor(() => expect(onVerification).toHaveBeenCalledWith(cancelled))
    expect(onChanged).not.toHaveBeenCalled()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })
})
