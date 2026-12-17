export async function request(path, { method = 'GET', body, signal } = {}) {
  const response = await fetch(`${import.meta.env.DEV ? '/ui-api' : ''}${path}`, {
    method, body, signal, headers: { Accept: 'application/json' }, credentials: 'same-origin',
  })
  const json = response.headers.get('content-type')?.includes('application/json')
  const data = json ? await response.json() : await response.text()
  if (!response.ok) {
    const message = typeof data === 'string' && !data.startsWith('<') ? data.trim() : data?.error
    throw Object.assign(new Error(message || `Request failed (${response.status}). Try again.`), { status: response.status })
  }
  if (!json) throw new Error('The server returned an unexpected response. Reload and try again.')
  return data
}

export function bytes(value) {
  if (!Number.isFinite(Number(value)) || Number(value) < 0) return '—'
  let size = Number(value), index = 0
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  while (size >= 1024 && index < units.length - 1) { size /= 1024; index++ }
  return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: index ? 1 : 0 }).format(size)} ${units[index]}`
}

export function formatDate(value) {
  if (!value) return '—'
  const date = new Date(value.includes('T') ? value : value.replace(' ', 'T'))
  return Number.isNaN(date.valueOf()) ? value : new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', year: 'numeric' }).format(date)
}
