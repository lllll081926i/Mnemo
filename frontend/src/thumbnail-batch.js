// 只缓存固定尺寸 128×128 的结果。描述符包含账号、空间、文件 ID 和版本。
export const thumbnailPrefix = 'mnemo-thumbnail:'

export function createThumbnailLoader(fetchBatch) {
  const cache = new Map()
  const pending = new Map()
  const groups = new Map()
  let timer

  async function flush() {
    timer = undefined
    const batches = [...groups.values()]
    groups.clear()
    for (const { account, drive, items } of batches) {
      for (let offset = 0; offset < items.length; offset += 25) {
        const batch = items.slice(offset, offset + 25)
        const revisions = Object.fromEntries(batch.map(item => [item.id, item.rev]))
        let result
        try {
          result = await fetchBatch(account, drive, revisions)
        } catch {
          // 当前批次失败时保留图标，不阻断后续批次。
        }
        for (const { key, id, rev, resolve } of batch) {
          const data = revisions[id] === rev ? result?.[id] : ''
          if (data) {
            cache.set(key, data)
            if (cache.size > 256) cache.delete(cache.keys().next().value)
          }
          pending.delete(key)
          resolve(data || '')
        }
      }
    }
  }

  return async function load(key) {
    if (cache.has(key)) return cache.get(key)
    if (pending.has(key)) return pending.get(key)
    let parts
    try { parts = JSON.parse(key.slice(thumbnailPrefix.length)) } catch { return '' }
    if (!Array.isArray(parts) || parts.length !== 4 || !parts.every(value => typeof value === 'string' && value)) return ''
    const [account, drive, id, rev] = parts
    const group = JSON.stringify([account, drive])
    if (!groups.has(group)) groups.set(group, { account, drive, items: [] })
    const promise = new Promise(resolve => groups.get(group).items.push({ key, id, rev, resolve }))
    pending.set(key, promise)
    timer ??= setTimeout(flush, 16)
    return promise
  }
}
