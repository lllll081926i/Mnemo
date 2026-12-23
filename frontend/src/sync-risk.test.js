import { expect, it } from 'vitest'
import { summarizeSync } from './sync-risk'

it('统计上传下载冲突与两侧删除，不把冲突当成已决定的删除', () => {
  expect(summarizeSync([{ action: 'upload' }, { action: 'download' }, { action: 'conflict' }, { action: 'delete-local' }, { action: 'delete-remote' }])).toEqual({ upload: 1, download: 1, conflict: 1, 'delete-local': 1, 'delete-remote': 1, deletes: 2 })
  expect(summarizeSync().deletes).toBe(0)
})

it('按最终策略统计删除，并区分不可用的覆盖操作', () => {
  const changes = [{ action: 'conflict', path: 'a', resolutions: {
    local: { action: 'delete-remote' }, remote: { action: 'download' }, 'keep-both': { action: 'upload', blocked: '不能覆盖' },
  } }]
  expect(summarizeSync(changes, {}, 'local')['delete-remote']).toBe(1)
  expect(summarizeSync(changes, { a: 'remote' }, 'local').deletes).toBe(0)
  expect(summarizeSync(changes).blocked).toContain('不能覆盖')
})
