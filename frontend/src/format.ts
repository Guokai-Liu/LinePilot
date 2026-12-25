const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

function partsInZone(iso: string, timeZone: string) {
  const formatter = new Intl.DateTimeFormat('en-CA', {
    timeZone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
    weekday: 'short',
  })
  const parts: Record<string, string> = {}
  formatter.formatToParts(new Date(iso)).forEach((part) => {
    parts[part.type] = part.value
  })
  return parts
}

export function fmtDate(iso: string | undefined, timeZone: string): string {
  if (!iso) return '—'
  const p = partsInZone(iso, timeZone)
  return `${p.month}-${p.day}`
}

export function fmtDateTime(iso: string | undefined, timeZone: string): string {
  if (!iso) return '—'
  const p = partsInZone(iso, timeZone)
  return `${p.month}-${p.day} ${p.hour}:${p.minute}`
}

export function fmtDateLong(iso: string | undefined, timeZone: string): string {
  if (!iso) return '—'
  const p = partsInZone(iso, timeZone)
  const weekIdx = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].indexOf(p.weekday)
  return `${p.year}-${p.month}-${p.day} ${weekIdx >= 0 ? WEEKDAYS[weekIdx] : p.weekday}`
}

export function fmtTime(iso: string | undefined, timeZone: string): string {
  if (!iso) return '—'
  const p = partsInZone(iso, timeZone)
  return `${p.hour}:${p.minute}`
}

export function fmtDateOnly(iso: string | undefined, timeZone: string): string {
  if (!iso) return '—'
  const p = partsInZone(iso, timeZone)
  return `${p.year}-${p.month}-${p.day}`
}

export function fmtIsoParts(iso: string | undefined, timeZone: string): string {
  if (!iso) return '—'
  const p = partsInZone(iso, timeZone)
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`
}

export function fromMin(origin: string, minutes: number): string {
  return new Date(new Date(origin).getTime() + minutes * 60000).toISOString()
}

export function fmtRelative(origin: string, minutes: number, timeZone: string): string {
  return fmtDateTime(fromMin(origin, minutes), timeZone)
}

export function fmtMinutes(value: number | undefined | null): string {
  if (value === undefined || value === null) return '—'
  const sign = value < 0 ? '−' : ''
  const abs = Math.abs(value)
  if (abs < 60) return `${sign}${abs} 分钟`
  const h = Math.floor(abs / 60)
  const m = abs % 60
  if (h >= 24) {
    const d = Math.floor(h / 24)
    const rh = h % 24
    return `${sign}${d} 天 ${rh} 小时${m > 0 ? ` ${m} 分` : ''}`
  }
  return `${sign}${h} 小时${m > 0 ? ` ${m} 分` : ''}`
}

export function fmtPct(value: number | undefined | null, digits = 1): string {
  if (value === undefined || value === null || Number.isNaN(value)) return '—'
  return `${value.toFixed(digits)}%`
}

export function fmtNum(value: number | undefined | null): string {
  if (value === undefined || value === null) return '—'
  return new Intl.NumberFormat('zh-CN').format(value)
}

export function methodLabel(method: string): string {
  return ({ fcfs: 'FCFS · 队列顺序', edd: 'EDD · 最早交期', spt: 'SPT · 最短工时', cpsat: 'CP-SAT · 精确优化' } as Record<string, string>)[method] || method
}

export function methodShort(method: string): string {
  return ({ fcfs: 'FCFS', edd: 'EDD', spt: 'SPT', cpsat: 'CP-SAT' } as Record<string, string>)[method] || method
}

export const woStatusLabel: Record<string, string> = {
  planned: '待发布', released: '已释放', in_progress: '执行中', paused: '已暂停', awaiting_qc: '待检',
  rework: '返工中', awaiting_receipt: '待入库', closed: '已关闭', cancelled: '已取消',
}
export const opStatusLabel: Record<string, string> = { pending: '待开工', in_progress: '执行中', paused: '已暂停', done: '已完工', cancelled: '已取消' }
export const inspKindLabel: Record<string, string> = { incoming: '来料检验', final: '完工检验', recheck: '返工复检' }
export const inspStatusLabel: Record<string, string> = { pending: '待判定', completed: '已完成' }
export const suggestionStatusLabel: Record<string, string> = { open: '待确认', partial: '部分转单', converted: '已转单', dismissed: '已忽略' }

export function localDateParts(iso: string, timeZone: string): { date: string; time: string; weekday: string } {
  const p = partsInZone(iso, timeZone)
  const weekIdx = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'].indexOf(p.weekday)
  return {
    date: `${p.year}-${p.month}-${p.day}`,
    time: `${p.hour}:${p.minute}`,
    weekday: weekIdx >= 0 ? WEEKDAYS[weekIdx] : p.weekday,
  }
}

export function currentShiftLabel(iso: string, timeZone: string, shifts: {name: string; start_min: number; end_min: number; weekdays: number}[]): string {
  const p = partsInZone(iso, timeZone)
  const minutes = Number(p.hour) * 60 + Number(p.minute)
  const shift = shifts.find((s) => minutes >= s.start_min && minutes < s.end_min)
  return shift?.name || '非班次'
}

export function toLocalInput(iso: string | undefined, timeZone: string): string {
  if (!iso) return ''
  const p = partsInZone(iso, timeZone)
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`
}

function zoneOffsetMs(date: Date, timeZone: string): number {
  const fmt = new Intl.DateTimeFormat('en-US', {
    timeZone, year: 'numeric', month: '2-digit', day: '2-digit',
    hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
  })
  const p: Record<string, string> = {}
  fmt.formatToParts(date).forEach((part) => { p[part.type] = part.value })
  const asUtc = Date.UTC(Number(p.year), Number(p.month) - 1, Number(p.day), Number(p.hour), Number(p.minute), Number(p.second))
  return asUtc - date.getTime()
}

/** Interpret a datetime-local value in the scenario timezone and return ISO UTC. */
export function zonedInputToIso(local: string, timeZone: string): string {
  const m = local.match(/^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/)
  if (!m) return new Date(local).toISOString()
  const guess = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]), Number(m[4]), Number(m[5]), 0)
  let date = new Date(guess - zoneOffsetMs(new Date(guess), timeZone))
  date = new Date(guess - zoneOffsetMs(date, timeZone))
  return date.toISOString()
}
