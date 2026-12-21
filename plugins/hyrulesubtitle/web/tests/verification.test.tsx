import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import { ApiError } from '../src/api'
import { OnlineVerificationDialog } from '../src/components/OnlineVerificationDialog'
import { bodyOf, connect, waitingChallenge, waitingJob } from './fixtures'

describe('在线字幕人工验证', () => {
  const tick = async (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
  beforeEach(() => { vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] }) })
  afterEach(() => { vi.useRealTimers() })

  it('保留前导零，每五秒检查一次，站点确认前不通知，确认后仅交接一次', async () => {
    const waiting = waitingChallenge()
    const resumed = { ...waiting, status: 'queued', continuation_job_id: 'next-1', challenge: { ...waiting.challenge, state: 'completed', code: undefined } }
    let checks = 0
    const fetch = connect(path => path.endsWith('/resume') ? ++checks === 1 ? waiting : resumed : waiting)
    const onOutcome = vi.fn(), onClose = vi.fn()
    render(<OnlineVerificationDialog id="c1" onOutcome={onOutcome} onClose={onClose} />)
    expect(await screen.findByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    expect(screen.getByText('火星研究社').tagName).toBe('STRONG')
    expect(screen.queryByRole('link')).not.toBeInTheDocument()
    expect(screen.getByRole('timer')).toHaveTextContent('剩余 1:05')
    await tick(4999)
    expect(checks).toBe(0)
    await tick(1)
    expect(checks).toBe(1)
    expect(screen.getByLabelText('公众号验证数字')).toHaveTextContent(/^001234$/)
    expect(onOutcome).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
    expect(window.mpPluginBridge!.toast.info).not.toHaveBeenCalled()
    await tick(5000)
    await tick(15000)
    expect(onOutcome).toHaveBeenCalledWith(resumed)
    expect(onOutcome).toHaveBeenCalledOnce()
    expect(onClose).toHaveBeenCalledOnce()
    const calls = fetch.mock.calls.filter(call => call[0].endsWith('/resume'))
    expect(calls).toHaveLength(2)
    for (const call of calls) expect(bodyOf(call)).toEqual({})
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledWith('验证通过，已继续下载与写入。')
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  })

  it.each([true, false])('复制数字，剪贴板可用为 %s，失败时选中完整数字', async ok => {
    const writeText = ok ? vi.fn().mockResolvedValue(undefined) : vi.fn().mockRejectedValue(new Error('没有权限'))
    const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard')
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
    try {
      connect(() => waitingChallenge())
      render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
      fireEvent.click(await screen.findByRole('button', { name: '复制数字' }))
      expect(writeText).toHaveBeenCalledWith('001234')
      if (ok) expect(await screen.findByRole('button', { name: '已复制' })).toBeEnabled()
      else {
        await screen.findByText(/请手动复制/)
        expect(window.getSelection()?.toString()).toBe('001234')
      }
    } finally {
      if (original) Object.defineProperty(navigator, 'clipboard', original)
      else Reflect.deleteProperty(navigator, 'clipboard')
    }
  })

  it.each(['取消验证', '稍后处理', '关闭'])('%s停止轮询，忽略迟到的成功结果', async button => {
    const waiting = waitingChallenge()
    const cancelled = { ...waiting, status: 'cancelled' }
    let reply!: () => void
    const fetch = connect(path => {
      if (path.endsWith('/resume')) return new Promise(resolve => { reply = () => resolve({ ...waiting, status: 'queued', continuation_job_id: 'next-1' }) })
      return path.endsWith('/cancel') ? cancelled : waiting
    })
    const onOutcome = vi.fn(), onClose = vi.fn()
    const dialog = render(<OnlineVerificationDialog id="c1" onOutcome={onOutcome} onClose={onClose} />)
    await screen.findByLabelText('公众号验证数字')
    await tick(5000)
    fireEvent.click(screen.getByRole('button', { name: button }))
    await waitFor(() => expect(onClose).toHaveBeenCalledOnce())
    dialog.unmount()
    await act(async () => { reply() })
    await tick(10000)
    expect(fetch.mock.calls.filter(call => call[0].endsWith('/resume'))).toHaveLength(1)
    if (button === '取消验证') {
      expect(onOutcome).toHaveBeenCalledWith(cancelled)
      expect(onOutcome).toHaveBeenCalledOnce()
      expect(bodyOf(fetch.mock.calls.find(call => call[0].endsWith('/cancel'))!)).toEqual({})
    } else {
      expect(fetch).toHaveBeenCalledTimes(2)
      expect(onOutcome).not.toHaveBeenCalled()
    }
    expect(window.mpPluginBridge!.toast.success).not.toHaveBeenCalled()
  })

  it('检查出错暂停轮询，手动重试后继续等待', async () => {
    const waiting = waitingChallenge()
    let checks = 0
    connect(path => {
      if (path.endsWith('/resume') && ++checks === 1) throw new Error('站点暂时不可用')
      return waiting
    })
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    await screen.findByText('001234')
    await tick(5000)
    expect(screen.getByRole('alert')).toHaveTextContent('站点暂时不可用')
    await tick(12000)
    expect(checks).toBe(1)
    expect(window.mpPluginBridge!.toast.error).toHaveBeenCalledOnce()
    expect(screen.getByRole('button', { name: '取消验证' })).toBeEnabled()
    // 重试一开始就会清空错误，等模拟请求和轮询副作用一起完成后再推进时钟。
    await act(async () => { fireEvent.click(screen.getByRole('button', { name: '重试' })) })
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(checks).toBe(2)
    await tick(5000)
    expect(checks).toBe(3)
  })

  it.each(['expired', 'cancelled'])('重新打开已结束的验证 %s 不展示数字和发送说明', async status => {
    const fetch = connect(() => ({ ...waitingChallenge(), status }))
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    await screen.findByText(status === 'expired' ? '验证已过期，请重新下载。' : '验证已取消。')
    await tick(10000)
    expect(screen.queryByText('001234')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '取消验证' })).not.toBeInTheDocument()
    expect(fetch).toHaveBeenCalledTimes(1)
  })

  it('站点提前返回 410 时设置入口移除数字，停止轮询并提示重新验证', async () => {
    const fetch = connect(path => {
      if (path.endsWith('/resume')) throw new ApiError(path, 410, '已失效')
      return waitingChallenge()
    })
    render(<OnlineVerificationDialog id="c1" verificationOnly onOutcome={vi.fn()} onClose={vi.fn()} />)
    await screen.findByText('001234')
    await tick(5000)
    expect(screen.getByRole('timer')).toHaveTextContent('验证已过期，请重新发起验证。')
    expect(screen.queryByText('001234')).not.toBeInTheDocument()
    await tick(10000)
    expect(fetch).toHaveBeenCalledTimes(2)
  })

  it('倒计时归零后立即移除数字并停止查询', async () => {
    const waiting = waitingChallenge()
    waiting.challenge.expires_at = new Date(Date.now() + 5000).toISOString()
    const fetch = connect(() => waiting)
    render(<OnlineVerificationDialog id="c1" onOutcome={vi.fn()} onClose={vi.fn()} />)
    await screen.findByText('001234')
    await tick(5000)
    expect(screen.getByRole('timer')).toHaveTextContent('验证已过期，请重新下载。')
    expect(screen.queryByText('001234')).not.toBeInTheDocument()
    expect(screen.queryByText(/火星研究社/)).not.toBeInTheDocument()
    await tick(10000)
    expect(fetch).toHaveBeenCalledOnce()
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

  it.each(['行', '详情'])('历史验证不自动弹，可从队列%s打开并取消', async entry => {
    const waiting = waitingChallenge()
    const cancelled = { ...waiting, status: 'cancelled' }
    let stopped = false
    connect(path => {
      if (path === '/status') return { enabled: true, counts: {} }
      if (path.startsWith('/catalog?')) return { items: [], total: 0, page: 1, page_size: 30, has_more: false, refreshing: false }
      if (path === '/jobs') return [waitingJob(waiting)]
      if (path.endsWith('/cancel')) { stopped = true; return cancelled }
      return stopped ? cancelled : waiting
    })
    render(<App />)
    fireEvent.click(await screen.findByRole('button', { name: '队列与历史' }))
    await screen.findByRole('button', { name: '完成验证' })
    expect(screen.queryByLabelText('公众号验证数字')).not.toBeInTheDocument()
    if (entry === '详情') {
      fireEvent.click(screen.getByRole('button', { name: '测试电影' }))
      const detail = await screen.findByRole('dialog', { name: '处理详情' })
      fireEvent.click(within(detail).getByRole('button', { name: '完成验证' }))
    } else fireEvent.click(screen.getByRole('button', { name: '完成验证' }))
    const dialog = await screen.findByRole('dialog', { name: 'SubHD 公众号验证' })
    await within(dialog).findByLabelText('公众号验证数字')
    fireEvent.click(within(dialog).getByRole('button', { name: '取消验证' }))
    await screen.findByText('已取消')
    expect(screen.queryByRole('dialog', { name: 'SubHD 公众号验证' })).not.toBeInTheDocument()
    expect(window.mpPluginBridge!.toast.info).toHaveBeenCalledOnce()
  })
})
