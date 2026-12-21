import '@testing-library/jest-dom/vitest'
import { afterEach, vi } from 'vitest'
import { cleanup } from '@testing-library/react'
import { catalogQueryClient } from '../src/catalogQueries'
afterEach(() => { cleanup(); catalogQueryClient.clear(); vi.restoreAllMocks(); delete window.mpPluginBridge })
class Observer { observe() {} unobserve() {} disconnect() {} }
vi.stubGlobal('ResizeObserver', Observer)
Object.defineProperty(HTMLElement.prototype, 'scrollIntoView', { configurable: true, value() {} })
Object.defineProperty(HTMLElement.prototype, 'hasPointerCapture', { configurable: true, value() { return false } })
Object.defineProperty(HTMLElement.prototype, 'setPointerCapture', { configurable: true, value() {} })
Object.defineProperty(HTMLElement.prototype, 'releasePointerCapture', { configurable: true, value() {} })
