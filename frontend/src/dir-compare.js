// 双栏目录对比引擎（O(N) 哈希表比对，零深拷贝，支持状态汇总）

function sameTrustedHash(left, right) {
  if (!left || !right) return null
  const leftAlgo = String(left.content_hash_name || '').trim().toLowerCase()
  const rightAlgo = String(right.content_hash_name || '').trim().toLowerCase()
  const leftHash = String(left.content_hash || '').trim().toLowerCase()
  const rightHash = String(right.content_hash || '').trim().toLowerCase()
  if (!leftAlgo || !rightAlgo || !leftHash || !rightHash || leftAlgo !== rightAlgo) return null
  return leftHash === rightHash
}

function groupByName(files) {
  const groups = new Map()
  for (const file of files) {
    if (!file?.name) continue
    if (!groups.has(file.name)) groups.set(file.name, [])
    groups.get(file.name).push(file)
  }
  return groups
}

export function compareDirectoryLists(leftFiles = [], rightFiles = []) {
  const leftMap = groupByName(leftFiles)
  const rightMap = groupByName(rightFiles)
  const names = new Set([...leftMap.keys(), ...rightMap.keys()])
  const rows = []
  const counts = { leftOnly: 0, rightOnly: 0, ambiguous: 0, different: 0, hashMatch: 0, sameMeta: 0 }

  for (const name of names) {
    const leftGroup = leftMap.get(name) || []
    const rightGroup = rightMap.get(name) || []
    if (leftGroup.length > 1 || rightGroup.length > 1) {
      // 重名时两侧均逐项显示，不猜测配对关系。
      for (const [side, group] of [['left', leftGroup], ['right', rightGroup]]) {
        for (const file of group) {
          const key = JSON.stringify([name, side, file.file_id])
          rows.push({ key, name, status: 'ambiguous', detail: `重名待核对 · ${file.file_id}`, [side]: file, isDir: !!file.isDir })
          counts.ambiguous++
        }
      }
      continue
    }
    const left = leftGroup[0] || null
    const right = rightGroup[0] || null
    let status
    let detail
    if (left && !right) {
      status = 'leftOnly'
      detail = '仅左栏存在'
    } else if (!left && right) {
      status = 'rightOnly'
      detail = '仅右栏存在'
    } else if (!!left.isDir !== !!right.isDir) {
      status = 'different'
      detail = '类型不同（文件 / 文件夹）'
    } else if (left.isDir) {
      status = 'sameMeta'
      detail = '同名文件夹（未递归扫描）'
    } else {
      const hashResult = sameTrustedHash(left, right)
      if (hashResult === true) {
        status = 'hashMatch'
        detail = `${String(left.content_hash_name).toUpperCase()} 哈希一致`
      } else if (hashResult === false) {
        status = 'different'
        detail = `${String(left.content_hash_name).toUpperCase()} 哈希不一致`
      } else if (left.size !== right.size) {
        status = 'different'
        detail = '文件大小不同'
      } else {
        status = 'sameMeta'
        detail = '名称与大小一致（未比对哈希）'
      }
    }
    counts[status]++
    rows.push({ key: JSON.stringify([name, left?.file_id, right?.file_id]), name, status, detail, left, right, isDir: !!(left?.isDir || right?.isDir) })
  }

  const order = { ambiguous: -1, leftOnly: 0, rightOnly: 1, different: 2, sameMeta: 3, hashMatch: 4 }
  rows.sort((a, b) => (order[a.status] - order[b.status]) || (Number(b.isDir) - Number(a.isDir)) || a.name.localeCompare(b.name, 'zh-CN', { numeric: true }) || a.key.localeCompare(b.key))
  return { rows, counts }
}
