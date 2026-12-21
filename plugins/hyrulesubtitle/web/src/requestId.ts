// Ordinary UI identifiers; available in HTTP sandboxes without secure-context APIs.
const pageId = Date.now().toString(36) + '-' + Math.random().toString(36).slice(2)
let sequence = 0
export function newRequestId(): string {
  return 'ui-' + pageId + '-' + (++sequence).toString(36)
}
