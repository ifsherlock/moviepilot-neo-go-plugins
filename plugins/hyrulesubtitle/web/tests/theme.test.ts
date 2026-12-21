import { describe, expect, it, vi } from 'vitest'
import iframeHtml from '../ui/iframe.html?raw'
import type { PluginBridgeTheme } from '../src/bridge'
import { waitForHostTheme } from '../src/theme'
function setup() {
  const root = document.createElement('html')
  root.setAttribute('data-theme-pending', '')
  let push: (theme: PluginBridgeTheme) => void = () => {}
  let resolve: (theme: PluginBridgeTheme) => void = () => {}
  let reject: (error: Error) => void = () => {}
  const response = new Promise<PluginBridgeTheme>((yes, no) => { resolve = yes; reject = no })
  const unsubscribe = vi.fn()
  const bridge = { getTheme: vi.fn(() => response), onThemeChange: vi.fn(listener => { push = listener; return unsubscribe }) }
  return { root, bridge, resolve, reject, unsubscribe, push: (theme: PluginBridgeTheme) => push(theme) }
}
describe('iframe 首帧主题', () => {
  it('入口不指定明暗，主题到达前透明且不绘制默认深色应用', () => {
    const doc = new DOMParser().parseFromString(iframeHtml, 'text/html')
    expect(doc.documentElement.hasAttribute('data-theme')).toBe(false)
    expect(doc.documentElement.hasAttribute('data-theme-pending')).toBe(true)
    const css = doc.querySelector('style')!.textContent!
    expect(css).toContain('background: transparent !important')
    expect(css).toContain('color-scheme: normal !important')
    expect(css).toContain('html[data-theme-pending] #root { visibility: hidden; }')
  })
  it('等官方主题后显示，后续明暗切换继续跟随宿主', async () => {
    const state = setup()
    const ready = waitForHostTheme(state.bridge, state.root)
    expect(state.root.hasAttribute('data-theme-pending')).toBe(true)
    expect(state.root.classList.contains('dark')).toBe(false)
    state.push('light')
    await ready
    expect(state.root.hasAttribute('data-theme-pending')).toBe(false)
    expect(state.root.className).toBe('light')
    state.push('dark')
    expect(state.root.className).toBe('dark')
    state.push('light')
    expect(state.root.className).toBe('light')
    state.resolve('light')
  })
  it('ready消息早于模块加载时主动读取主题，同样支持深色宿主', async () => {
    const state = setup()
    const ready = waitForHostTheme(state.bridge, state.root)
    expect(state.bridge.getTheme).toHaveBeenCalledOnce()
    state.resolve('dark')
    await ready
    expect(state.root.className).toBe('dark')
    expect(state.root.hasAttribute('data-theme-pending')).toBe(false)
  })
  it('同步失败明确拒绝初始化，保留透明首屏并清理订阅', async () => {
    const state = setup()
    const ready = waitForHostTheme(state.bridge, state.root)
    state.reject(new Error('宿主连接失败'))
    await expect(ready).rejects.toThrow('宿主连接失败')
    expect(state.root.hasAttribute('data-theme-pending')).toBe(true)
    expect(state.root.classList.contains('dark')).toBe(false)
    expect(state.unsubscribe).toHaveBeenCalledOnce()
  })
})
