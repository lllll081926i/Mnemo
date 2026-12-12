export const MAX_TEXT_PREVIEW_BYTES = 4 * 1024 * 1024
export const TEXT_STREAM_CHUNK_BYTES = 512 * 1024
const limitMessage = '文本文件超过 4 MB，请下载到本地查看'

export async function readTextChunk(url, offset = 0, length = TEXT_STREAM_CHUNK_BYTES, signal) {
  const start = Math.max(0, Math.floor(offset))
  const end = start + Math.max(1024, Math.floor(length)) - 1
  const response = await fetch(url, { headers: { Range: `bytes=${start}-${end}` }, signal })
  if (response.status !== 206 && response.status !== 200) {
    throw new Error(`HTTP ${response.status} 加载失败`)
  }
  if (response.status === 200) {
    // 上游不支持 Range：按上限截断读取，避免一次性拉爆内存
    const body = response.body
    if (!body) {
      const buf = new Uint8Array(await response.arrayBuffer())
      return { bytes: buf.subarray(start, Math.min(buf.length, end + 1)), total: buf.length, hasMore: end + 1 < buf.length, rangeSupported: false }
    }
    const reader = body.getReader()
    const chunks = []
    let read = 0
    const cap = start + length
    try {
      while (read < cap) {
        const { done, value } = await reader.read()
        if (done) break
        chunks.push(value)
        read += value.byteLength
      }
    } finally {
      void reader.cancel().catch(() => {})
      reader.releaseLock()
    }
    const total = Number(response.headers.get('Content-Length')) || read
    const merged = new Uint8Array(Math.min(read, cap))
    let pos = 0
    for (const c of chunks) {
      const take = Math.min(c.byteLength, merged.byteLength - pos)
      if (take <= 0) break
      merged.set(c.subarray(0, take), pos)
      pos += take
    }
    const slice = merged.subarray(Math.min(start, merged.byteLength))
    return { bytes: slice, total, hasMore: total > pos, rangeSupported: false }
  }
  const buf = new Uint8Array(await response.arrayBuffer())
  const cr = response.headers.get('Content-Range') || ''
  const match = cr.match(/bytes\s+(\d+)-(\d+)\/(\d+|\*)/i)
  const total = match && match[3] !== '*' ? Number(match[3]) : 0
  const loadedEnd = start + buf.byteLength
  return {
    bytes: buf,
    total,
    hasMore: total > 0 ? loadedEnd < total : buf.byteLength >= length,
    rangeSupported: true,
  }
}

export async function readTextPreview(response) {
  if (!response.ok) throw new Error(`HTTP ${response.status} 加载失败`)
  const body = response.body
  if (Number(response.headers.get('Content-Length')) > MAX_TEXT_PREVIEW_BYTES) {
    void body?.cancel().catch(() => {})
    throw new Error(limitMessage)
  }
  if (!body) return new Uint8Array()
  const reader = body.getReader()
  const chunks = []
  let byteLength = 0
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      byteLength += value.byteLength
      if (byteLength > MAX_TEXT_PREVIEW_BYTES) {
        void reader.cancel().catch(() => {})
        throw new Error(limitMessage)
      }
      chunks.push(value)
    }
  } finally {
    reader.releaseLock()
  }
  if (chunks.length === 1) return chunks[0]
  const buffer = new Uint8Array(byteLength)
  let offset = 0
  for (const chunk of chunks) {
    buffer.set(chunk, offset)
    offset += chunk.byteLength
  }
  return buffer
}
