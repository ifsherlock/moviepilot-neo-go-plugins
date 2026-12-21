import { useRef, useState } from 'react'
import { Check, Copy, LoaderCircle } from 'lucide-react'
import { copyTextToClipboard } from '@/lib/clipboard'
import { Button } from '../ui'

// 与 MoviePilot 版 SubHDVerifyDialog 使用相同的 mdi-wechat（@mdi/svg 7.4.47）。
export function WechatIcon() {
  return <svg aria-hidden="true" width="26" height="26" viewBox="0 0 24 24" fill="var(--status-ok)" className="shrink-0">
    <path d="M9.5,4C5.36,4 2,6.69 2,10C2,11.89 3.08,13.56 4.78,14.66L4,17L6.5,15.5C7.39,15.81 8.37,16 9.41,16C9.15,15.37 9,14.7 9,14C9,10.69 12.13,8 16,8C16.19,8 16.38,8 16.56,8.03C15.54,5.69 12.78,4 9.5,4M6.5,6.5A1,1 0 0,1 7.5,7.5A1,1 0 0,1 6.5,8.5A1,1 0 0,1 5.5,7.5A1,1 0 0,1 6.5,6.5M11.5,6.5A1,1 0 0,1 12.5,7.5A1,1 0 0,1 11.5,8.5A1,1 0 0,1 10.5,7.5A1,1 0 0,1 11.5,6.5M16,9C12.69,9 10,11.24 10,14C10,16.76 12.69,19 16,19C16.67,19 17.31,18.92 17.91,18.75L20,20L19.38,18.13C20.95,17.22 22,15.71 22,14C22,11.24 19.31,9 16,9M14,11.5A1,1 0 0,1 15,12.5A1,1 0 0,1 14,13.5A1,1 0 0,1 13,12.5A1,1 0 0,1 14,11.5M18,11.5A1,1 0 0,1 19,12.5A1,1 0 0,1 18,13.5A1,1 0 0,1 17,12.5A1,1 0 0,1 18,11.5Z" />
  </svg>
}

export function WechatPrompt({ code, countdown, paused }: { code: string; countdown: string; paused: boolean }) {
  const digits = useRef<HTMLElement>(null)
  const [copyState, setCopyState] = useState<'copied' | 'manual'>()
  const copied = copyState === 'copied'
  const label = copied ? '已复制' : '复制数字'
  const copy = async () => {
    const ok = await copyTextToClipboard(code)
    if (!digits.current) return
    if (!ok) window.getSelection()?.selectAllChildren(digits.current)
    setCopyState(ok ? 'copied' : 'manual')
  }
  return <>
    <p>在微信里把这组六位数字发给<span className="inline-block">公众号 <strong>火星研究社</strong>。</span></p>
    <div className="row spread wechat-code">
      <strong ref={digits} aria-label="公众号验证数字" className="tabular-nums select-all">{code}</strong>
      <Button variant="ghost" size="icon" title={label} aria-label={label} onClick={() => void copy()}>
        {copied ? <Check size={19} color="var(--status-ok)" /> : <Copy size={18} />}
      </Button>
    </div>
    {copyState === 'manual' && <p role="status">自动复制失败，请手动复制上方数字。</p>}
    <div className="row text-[13px]">
      {!paused && <LoaderCircle aria-hidden="true" size={15} color="var(--status-ok)" className="motion-safe:animate-spin shrink-0" />}
      <span>{paused ? '已暂停检查' : '等待微信确认'} · <span role="timer" className="tabular-nums">剩余 {countdown}</span></span>
    </div>
  </>
}
