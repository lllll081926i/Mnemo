const collator = new Intl.Collator('zh-Hans-CN', { numeric: true, sensitivity: 'base' })

export function compareFileNames(a, b) {
  const an = a.name || '', bn = b.name || ''
  const cmp = collator.compare(an, bn)
  if (cmp !== 0) return cmp
  if (an !== bn) return an < bn ? -1 : 1
  const ai = a.file_id || '', bi = b.file_id || ''
  return ai === bi ? 0 : (ai < bi ? -1 : 1)
}

export function sortedDirectories(files) {
  return files.filter(file => file.isDir).sort(compareFileNames)
}
