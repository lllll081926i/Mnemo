import { mount, flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import FileVersions from './FileVersions.vue'
import { ListFileVersions, SaveFileVersion } from '../api'

vi.mock('../api', () => ({
  ListFileVersions: vi.fn(),
  SaveFileVersion: vi.fn(),
  formatBytes: n => n + ' B',
}))

it('只允许按选定的旧版本另存，跳过当前版本和删除标记', async () => {
  ListFileVersions.mockResolvedValue([{ id: '3', current: true }, { id: '2', deleted: true }, { id: '1', size: 3 }])
  SaveFileVersion.mockResolvedValue('D:/saved.txt')
  const wrapper = mount(FileVersions, {
    props: { user: 'account', drive: 'drive', file: { file_id: 'id', name: 'source.txt' } },
    global: { stubs: { Modal: { template: '<section><slot /></section>' } } },
  })
  await flushPromises()
  expect(wrapper.findAll('li button')).toHaveLength(1)
  await wrapper.get('li button').trigger('click')
  expect(SaveFileVersion).toHaveBeenCalledWith('account', 'drive', 'id', '1', 'source.txt')
  await flushPromises()
  expect(wrapper.emitted('toast')[0][0]).toContain('D:/saved.txt')
  wrapper.unmount()
})
