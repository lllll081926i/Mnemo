export function resolvedChange(change, choices, policy) {
  return change.resolutions?.[choices?.[change.path] || policy || 'keep-both'] || change
}

export function summarizeSync(changes = [], choices, policy) {
  const counts = { upload: 0, download: 0, conflict: 0, 'delete-local': 0, 'delete-remote': 0 }
  for (const change of changes || []) {
    const result = resolvedChange(change, choices, policy)
    if (result.blocked && !counts.blocked) counts.blocked = change.path + ' · ' + result.blocked + '，请更换冲突策略'
    if (change.action === 'conflict') counts.conflict++
    if (result.action === 'keep-both') { counts.upload += 2; counts.download++ }
    else if (result.action !== 'conflict' && Object.hasOwn(counts, result.action)) counts[result.action]++
  }
  return { ...counts, deletes: counts['delete-local'] + counts['delete-remote'] }
}
