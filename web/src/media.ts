import type { DirectoryMapping, DirectoryRoot, Job, Media, StorageEntry } from './types'
const VIDEO = /[.](mkv|mp4|avi|mov|m4v|ts|m2ts|wmv|webm|flv|strm)$/i
export const isVideo = (entry: StorageEntry) => !entry.is_dir && VIDEO.test(entry.path)
export function directoryRoots(mappings: DirectoryMapping[]): DirectoryRoot[] {
  const roots: DirectoryRoot[] = []
  const add = (name: string, storage: string, path?: string) => {
    if (path && !roots.some(root => root.path === path && root.storage === storage)) roots.push({ name, storage, path })
  }
  for (const mapping of mappings) {
    add(mapping.name + ' · 媒体库', mapping.library_storage || mapping.storage, mapping.library_path)
    add(mapping.name + ' · STRM', 'local', mapping.strm_path)
    add(mapping.name + ' · 下载', mapping.storage, mapping.download_path)
  }
  return roots
}
export function asMedia(entry: StorageEntry, storage: string): Media {
  return { path: entry.path, storage: entry.storage || storage, pick_code: entry.pick_code }
}
export function jobMedia(job: Job): Media | undefined {
  if (job.media) return job.media
  const payload = job.payload
  if (payload?.media) return payload.media
  if (payload?.assignments?.[0]?.media) return payload.assignments[0].media
  if (payload?.completion?.media) return payload.completion.media
  if (payload?.path) return { path: payload.path, storage: payload.storage || 'local' }
  return undefined
}
