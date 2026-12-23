import { describe, expect, it } from 'vitest'
import { downloadBatchTargets, mergeLiveTasks } from './transfer-refresh'

it('全局暂停和恢复只向文件夹发送一次指令，保留独立任务和单独暂停的子项', () => {
  const group = { id: 'folder', isDir: true, status: 'downloading' }
  const child = { id: 'child', groupId: 'folder', status: 'downloading' }
  const single = { id: 'single', status: 'queued' }
  const tasks = [single, child, group, { id: 'done', status: 'completed' }]
  expect(downloadBatchTargets(tasks)).toEqual([group, single])
  child.status = 'paused'
  expect(downloadBatchTargets(tasks, true)).toEqual([child])
  group.status = 'paused'
  expect(downloadBatchTargets(tasks, true)).toEqual([group])
})

describe('传输任务刷新', () => {
  it('保留请求期间收到的最新进度与阶段', () => {
    const snapshot = [{ id: 'file', progress: 10, stage: 'hashing' }, { id: 'other', progress: 20 }]
    const events = new Map([['file', { id: 'file', progress: 80, stage: 'uploading' }]])
    expect(mergeLiveTasks(snapshot, events, (task) => task.id)).toEqual([
      { id: 'file', progress: 80, stage: 'uploading' },
      { id: 'other', progress: 20 },
    ])
  })

  it('不会用旧列表复活已移除任务，并保留新增任务', () => {
    const snapshot = [{ id: 'removed' }, { id: 'remaining' }]
    const events = new Map([['removed', null], ['new', { id: 'new', progress: 1 }]])
    expect(mergeLiveTasks(snapshot, events, (task) => task.id)).toEqual([
      { id: 'new', progress: 1 },
      { id: 'remaining' },
    ])
  })

  it('按最新顺序复用未变任务，保留嵌套字段删除和实时状态', () => {
    const previous = [{ id: 'one', parts: [{ name: '资料' }] }, { id: 'two', issue: { message: '旧错误' } }, { id: 'three', count: 1 }]
    const snapshot = [{ id: 'two' }, { id: 'one', parts: [{ name: '资料' }] }, { id: 'three', count: 0 }]
    const events = new Map([['three', { id: 'three', count: 2 }]])
    const next = mergeLiveTasks(snapshot, events, task => task.id, previous)
    expect(next.map(task => task.id)).toEqual(['two', 'one', 'three'])
    expect(next[0]).not.toHaveProperty('issue')
    expect(next[1]).toBe(previous[0])
    expect(next[2].count).toBe(2)
  })
})
