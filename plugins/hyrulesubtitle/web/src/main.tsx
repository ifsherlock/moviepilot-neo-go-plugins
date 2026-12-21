import React, { Component, type ErrorInfo, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import { observePanelHeight } from './panelHeight'
import { waitForHostTheme } from './theme'
import { Button, InlineNote, Surface } from './ui'
import './style.css'
class Boundary extends Component<{ children: ReactNode }, { error: string }> {
  state = { error: '' }
  static getDerivedStateFromError(error: Error) { return { error: error.message } }
  componentDidCatch(error: Error, info: ErrorInfo) { console.error('字幕界面错误', error, info.componentStack) }
  render() { return this.state.error ? <Surface className="stack"><InlineNote tone="err">字幕界面加载失败：{this.state.error}</InlineNote><Button variant="secondary" onClick={() => window.location.reload()}>重新加载</Button></Surface> : this.props.children }
}
const container = document.getElementById('root')!
const root = createRoot(container)
async function start() {
  const bridge = window.mpPluginBridge
  if (!bridge) throw new Error('官方 bridge.js 未加载')
  await waitForHostTheme(bridge)
  const stop = observePanelHeight(container, bridge)
  if (import.meta.hot) import.meta.hot.dispose(stop)
  root.render(<React.StrictMode><Boundary><App /></Boundary></React.StrictMode>)
}
void start().catch(error => {
  console.error('字幕界面主题初始化失败', error)
  root.render(<div role="alert" className="startup-error"><p>无法同步宿主主题，请重新加载插件。</p><button onClick={() => window.location.reload()}>重新加载</button></div>)
})
