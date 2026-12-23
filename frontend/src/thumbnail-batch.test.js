import { expect, it, vi } from 'vitest'
import { createThumbnailLoader, thumbnailPrefix } from './thumbnail-batch'

const key = (id, rev = 'r1', user = 'user') => thumbnailPrefix + JSON.stringify([user, 'drive', id, rev])

it('缩略图按账号分组，每批最多 25 张，复用同一版本并隔离新版本', async () => {
  const fetchBatch = vi.fn(async (account, drive, revisions) => revisions)
  const load = createThumbnailLoader(fetchBatch)
  const files = Array.from({ length: 26 }, (_, i) => key('id:' + i))
  const result = await Promise.all([...files, files[0], key('id:0', 'r1', 'other')].map(load))
  expect(result).toEqual(Array(28).fill('r1'))
  expect(fetchBatch.mock.calls.map(args => Object.keys(args[2]).length)).toEqual([25, 1, 1])
  expect(await load(files[0])).toBe('r1')
  expect(await load(key('id:0', 'r2'))).toBe('r2')
  expect(fetchBatch).toHaveBeenCalledTimes(4)
})

it('失败时回退图标，不缓存失败结果', async () => {
  const load = createThumbnailLoader(vi.fn().mockRejectedValueOnce(new Error('暂不可用')).mockResolvedValue({ photo: 'image' }))
  expect(await load(key('photo'))).toBe('')
  expect(await load(key('photo'))).toBe('image')
})
