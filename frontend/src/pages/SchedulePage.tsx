import { useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  AlertTriangle, ArrowRight, Ban, CalendarClock, CheckCircle2, ChevronDown, Clock3, Eye, GitCompareArrows,
  Lock, LockOpen, Play, Plus, RefreshCw, ShieldCheck, Square, Unlock, X, Zap,
} from 'lucide-react'
import { api, errorText, post } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { fmtDateTime, fmtMinutes, fmtNum, fmtPct, fmtRelative, fromMin, methodLabel, methodShort, opStatusLabel, toLocalInput, zonedInputToIso } from '../format'
import type {
  Assignment, CandidateDetail, CandidateSummary, InventoryOverview, MasterData, PlanVersionSummary, PlanningCaseSummary,
  ScheduleResult, ScheduleSnapshot, SnapshotResource, SnapshotTask, SnapshotWorkOrder, SolveJobSummary, SchedulingState,
} from '../types'
import { Badge, Button, Card, Drawer, EmptyBlock, ErrorBlock, Field, Input, InlineNotice, LoadingBlock, Modal, SectionHead, Select, Textarea } from '../ui'

interface GanttData {
  key: 'base' | 'candidate'
  title: string
  subtitle: string
  snapshot: ScheduleSnapshot
  assignments: Assignment[]
}

const WC_COLORS: Record<string, string> = {
  'WC-MODULE': '#4a7fbd', 'WC-ASSY': '#2e8b83', 'WC-TEST': '#c08b2f', 'WC-PACK': '#7c6ab6',
}

function assignmentMap(assignments: Assignment[]): Map<string, Assignment> {
  return new Map(assignments.map((a) => [a.task_id, a]))
}

function completionByOrder(snapshot: ScheduleSnapshot, assignments: Assignment[]): Map<string, number> {
  const ends = new Map(assignments.map((a) => [a.task_id, a.end_min]))
  const out = new Map<string, number>()
  snapshot.orders.forEach((o) => {
    let max = 0
    o.terminal_task_ids.forEach((id) => { max = Math.max(max, ends.get(id) || 0) })
    out.set(o.order_id, max)
  })
  return out
}

interface CompareDiff {
  changed: number
  added: number
  removed: number
  affectedOrders: string[]
  deltas: { order_id: string; base?: number; cand?: number; delta: number; late: boolean }[]
}

function compareGantt(base: GanttData | null, cand: GanttData | null): CompareDiff | null {
  if (!base || !cand) return null
  const b = assignmentMap(base.assignments)
  const c = assignmentMap(cand.assignments)
  const affected = new Set<string>()
  const taskOrder = new Map<string, string>()
  const allTasks = [...base.snapshot.tasks, ...cand.snapshot.tasks]
  allTasks.forEach((t) => taskOrder.set(t.task_id, t.order_id))
  let changed = 0, added = 0, removed = 0
  c.forEach((a, id) => {
    const old = b.get(id)
    if (!old) { added++; affected.add(taskOrder.get(id) || '') } else if (old.machine_id !== a.machine_id || old.start_min !== a.start_min || old.end_min !== a.end_min) {
      changed++; affected.add(taskOrder.get(id) || '')
    }
  })
  b.forEach((_, id) => { if (!c.has(id)) { removed++; affected.add(taskOrder.get(id) || '') } })
  const bc = completionByOrder(base.snapshot, base.assignments)
  const cc = completionByOrder(cand.snapshot, cand.assignments)
  const due = new Map([...base.snapshot.orders, ...cand.snapshot.orders].map((o) => [o.order_id, o.due_min]))
  const deltas = [...new Set([...bc.keys(), ...cc.keys()])].sort().map((oid) => {
    const old = bc.get(oid)
    const now = cc.get(oid)
    return { order_id: oid, base: old, cand: now, delta: (now || 0) - (old || 0), late: now !== undefined && now > (due.get(oid) || Infinity) }
  })
  return { changed, added, removed, affectedOrders: [...affected].filter(Boolean).sort(), deltas }
}

function selectedJob(job: SolveJobSummary): boolean { return job.status === 'queued' || job.status === 'running' }

export default function SchedulePage() {
  const { bootstrap, refresh, can, toast } = useApp()
  const tz = bootstrap!.state.timezone
  const [searchParams, setSearchParams] = useSearchParams()
  const initialCase = searchParams.get('case') || ''
  const [activeCaseID, setActiveCaseID] = useState(initialCase)
  const [highlightOrder, setHighlightOrder] = useState(searchParams.get('order') || '')
  const [selectedTask, setSelectedTask] = useState<{ data: GanttData; task: SnapshotTask } | null>(null)
  const [compareID, setCompareID] = useState<string | null>(null)
  const [compareDetail, setCompareDetail] = useState<CandidateDetail | null>(null)
  const [compareLoading, setCompareLoading] = useState(false)
  const [caseModal, setCaseModal] = useState<null | 'downtime' | 'material_delay'>(null)
  const [urgentModal, setUrgentModal] = useState(false)
  const [batchBusy, setBatchBusy] = useState(false)

  const { data: sched, loading, error, reload } = useLoad<SchedulingState>(() => api('/api/scheduling'), [])
  const { data: master } = useLoad<MasterData>(() => api('/api/master-data'), [])
  const { data: inventory } = useLoad<InventoryOverview>(() => api('/api/inventory'), [])

  useEffect(() => {
    const c = searchParams.get('case')
    if (c && c !== activeCaseID) setActiveCaseID(c)
    const o = searchParams.get('order') || ''
    if (o !== highlightOrder) setHighlightOrder(o)
    // Only react to explicit URL changes; local selection writes the same URL.
  }, [searchParams])

  const planningCases = sched?.planning_cases || []
  const activeCase = planningCases.find((c) => c.id === activeCaseID) || null
  const activeCaseStale = activeCase ? activeCase.state_version !== (sched?.current_version || 0) : false

  const contextCandidates = (sched?.candidates || []).filter((c) => (activeCaseID ? c.case_id === activeCaseID : !c.case_id)).filter((c) => c.status !== 'DISCARDED')
  const contextJobs = (sched?.jobs || []).filter((j) => (activeCaseID ? j.case_id === activeCaseID : !j.case_id)).slice(0, 8)
  const runningJobs = contextJobs.filter(selectedJob)

  useEffect(() => {
    if (runningJobs.length === 0) return
    const timer = window.setInterval(() => { void reload() }, 900)
    return () => window.clearInterval(timer)
  }, [runningJobs.length, reload])

  const baseData: GanttData | null = sched?.current_plan ? {
    key: 'base',
    title: `当前已发布计划 V${String(sched.current_plan.summary.version_no).padStart(2, '0')}`,
    subtitle: `${methodLabel(sched.current_plan.summary.method)} · ${fmtDateTime(sched.current_plan.summary.published_at, tz)} · ${sched.current_plan.summary.published_by}`,
    snapshot: sched.current_plan.snapshot,
    assignments: sched.current_plan.assignments,
  } : null
  const candData: GanttData | null = compareDetail ? {
    key: 'candidate',
    title: `${methodLabel(compareDetail.summary.method)} · 候选 ${compareDetail.summary.id}`,
    subtitle: compareDetail.summary.name || '',
    snapshot: compareDetail.snapshot,
    assignments: compareDetail.result.assignments,
  } : null
  const diff = compareGantt(baseData, candData)

  const viewWindow = useMemo(() => {
    const all = [...(baseData?.assignments || []), ...(candData?.assignments || [])]
    if (all.length === 0) return { start: 0, end: 1440, width: 1000, ticks: [0, 720, 1440] as number[] }
    const min = Math.min(...all.map((a) => a.start_min))
    const max = Math.max(...all.map((a) => a.end_min))
    const start = Math.max(0, Math.floor((min - 120) / 60) * 60)
    const end = Math.max(start + 480, Math.ceil((max + 90) / 60) * 60)
    const ticks: number[] = []
    const step = end - start > 2400 ? 1440 : end - start > 900 ? 720 : 360
    for (let t = Math.ceil(start / step) * step; t <= end; t += step) ticks.push(t)
    return { start, end, ticks }
  }, [baseData, candData])

  const currentPlanStale = !!sched?.current_plan && sched.current_plan.summary.state_version !== sched.current_version
  const showContextSnapshot = candData?.snapshot || baseData?.snapshot || null
  const nowMin = Number(showContextSnapshot?.meta?.now_min ?? 0)
  const waiting = useMemo(() => {
    if (!showContextSnapshot) return [] as { wo: SnapshotWorkOrder; material: SnapshotWorkOrder['materials'][number] }[]
    const rows: { wo: SnapshotWorkOrder; material: SnapshotWorkOrder['materials'][number] }[] = []
    showContextSnapshot.work_orders.forEach((wo) => wo.materials.forEach((m) => {
      if (m.blocked || m.ready_min > nowMin + 1) rows.push({ wo, material: m })
    }))
    return rows
  }, [showContextSnapshot, nowMin])

  const updateURL = (caseID: string, orderID: string) => {
    const next = new URLSearchParams(searchParams)
    if (caseID) next.set('case', caseID); else next.delete('case')
    if (orderID) next.set('order', orderID); else next.delete('order')
    setSearchParams(next, { replace: true })
  }
  const chooseCase = (id: string) => {
    setActiveCaseID(id); setCompareID(null); setCompareDetail(null); setSelectedTask(null)
    updateURL(id, highlightOrder)
  }
  const chooseOrder = (id: string) => {
    setHighlightOrder(id)
    updateURL(activeCaseID, id)
  }

  const runBatch = async (caseID: string) => {
    setBatchBusy(true)
    try {
      await post('/api/schedule-batches', { case_id: caseID, methods: ['fcfs', 'edd', 'spt', 'cpsat'] })
      toast.info('已启动 4 个异步求解任务；它们共用同一份快照。进度可查、可取消。')
      await refresh()
    } catch (e) { toast.error(e) } finally { setBatchBusy(false) }
  }

  const viewComparison = async (c: CandidateSummary) => {
    if (compareID === c.id) { setCompareID(null); setCompareDetail(null); return }
    setCompareID(c.id); setCompareLoading(true)
    try {
      setCompareDetail(await api<CandidateDetail>(`/api/candidates/${c.id}`))
    } catch (e) { toast.error(e); setCompareID(null); setCompareDetail(null) } finally { setCompareLoading(false) }
  }

  const publishCandidate = async (c: CandidateSummary) => {
    try {
      const res = await post<{ plan_id: string; version_no: number }>(`/api/candidates/${c.id}/publish`, {})
      toast.success(`已发布 V${String(res.version_no).padStart(2, '0')}（${res.plan_id}）；历史版本已保留`)
      setCompareID(null); setCompareDetail(null)
      await refresh()
    } catch (e) { toast.error(e); await refresh() }
  }

  const discardCandidate = async (c: CandidateSummary) => {
    try {
      await post(`/api/candidates/${c.id}/discard`, {})
      toast.success('已撤销未发布候选；已发布计划和现场数据不受影响')
      if (compareID === c.id) { setCompareID(null); setCompareDetail(null) }
      await refresh()
    } catch (e) { toast.error(e) }
  }

  const cancelJob = async (j: SolveJobSummary) => {
    try { await post(`/api/schedule-jobs/${j.id}/cancel`, {}); toast.info('已请求取消求解任务'); await refresh() } catch (e) { toast.error(e) }
  }

  if (loading && !sched) return <div className="page"><LoadingBlock label="正在读取排程快照与已发布计划…" /></div>
  if (error && !sched) return <div className="page"><ErrorBlock message={error} onRetry={() => void reload()} /></div>
  if (!sched) return null
  const methods = ['fcfs', 'edd', 'spt', 'cpsat']
  const visibleOrders = [...new Set([...(baseData?.snapshot.orders || []).map((o) => o.order_id), ...(candData?.snapshot.orders || []).map((o) => o.order_id)])]
  const canRun = can('schedule:run')
  const canPublish = can('schedule:publish')

  return (
    <div className="page schedule-page">
      <header className="page-intro">
        <div>
          <div className="eyebrow">APS 有限产能排程 · 同一约束公平对照</div>
          <h1>把缺口变成可执行顺序，再把变化讲清楚。</h1>
          <p className="page-description">Go 生成只读快照，Python / CP-SAT 与三种规则共用同一时点、订单与材料就绪时间；所有候选都经 Go 独立校验后才可发布。</p>
        </div>
        <div className="page-actions">
          <Button variant="secondary" onClick={() => setUrgentModal(true)} icon={<Zap size={15} />} disabled={!can('orders:write')} title={!can('orders:write') ? '当前身份无权插入急单' : '急单插入：真实新增需求并重算物料'}>急单插入</Button>
          <Button variant="secondary" onClick={() => openCaseModal('downtime')} icon={<CalendarClock size={15} />} disabled={!can('planning_case:write')} title={!can('planning_case:write') ? '当前身份无权创建假设' : '设备停机假设'}>停机假设</Button>
          <Button variant="secondary" onClick={() => openCaseModal('material_delay')} icon={<Clock3 size={15} />} disabled={!can('planning_case:write')} title={!can('planning_case:write') ? '当前身份无权创建假设' : '来料延期假设'}>来料延期假设</Button>
          <Button variant="primary" loading={batchBusy} onClick={() => void runBatch(activeCaseID)} disabled={!canRun || activeCaseStale} icon={<Play size={15} />} title={activeCaseStale ? '该假设已过期，请重新创建基线' : !canRun ? '当前身份无权试算' : '运行四种方法'}>试算四种方法</Button>
        </div>
      </header>

      {(currentPlanStale || activeCaseStale) && (
        <InlineNotice tone="warn" title="状态版本已变化，旧计划/假设已过期">
          {currentPlanStale ? <>已发布计划依据 v{sched.current_plan?.summary.state_version}，现场数据已是 v{sched.current_version}。旧候选只能查看，不能覆盖当前计划；请重新运行基线四种方法后再发布。</> : null}
          {activeCaseStale ? <>所选假设依据 v{activeCase?.state_version}，现场已是 v{sched.current_version}；请重新创建/复制基线，不能使用旧预览发布。</> : null}
        </InlineNotice>
      )}

      <Card className="panel schedule-context-panel">
        <div className="context-row">
          <div className="context-label"><GitCompareArrows size={16} /><div><strong>试算上下文</strong><small>基线读取当前现场；假设读取已保存快照</small></div></div>
          <Select aria-label="试算上下文" value={activeCaseID} onChange={(e) => chooseCase(e.target.value)} className="context-select">
            <option value="">基线 · 当前现场数据</option>
            {planningCases.map((c) => <option key={c.id} value={c.id}>{c.name} · {c.kind === 'downtime' ? '停机' : c.kind === 'material_delay' ? '来料延期' : '急单'} · {c.status === 'open' ? '待验证' : c.status === 'closed' ? '已发布' : '已丢弃'}</option>)}
          </Select>
          <div className="context-hint">
            {activeCase ? (<><Badge tone={activeCase.status === 'closed' ? 'success' : activeCaseStale ? 'warn' : 'info'}>{activeCaseStale ? '已过期' : activeCase.status === 'closed' ? '已固化' : '只读假设'}</Badge><span className="mono">{activeCase.id}</span><span>基线计划 {activeCase.base_plan_id || '—'} · 创建于 {fmtDateTime(activeCase.created_at, tz)}</span></>) : (<><Badge tone="info">当前数据</Badge><span>共享快照版本 v{sched.current_version} · 不修改已发布计划</span></>)}
          </div>
        </div>
        {activeCase && activeCase.changes && (
          <div className="case-change-line">变更内容 {formatChanges(activeCase.changes, tz)}</div>
        )}
      </Card>

      <div className="schedule-grid">
        <div className="schedule-main">
          {baseData ? (
            <Card className="panel gantt-panel">
              <div className="gantt-panel-head">
                <div><div className="eyebrow">时间轴 · 已发布基线</div><h2>{baseData.title}</h2><p>{baseData.subtitle} · 产出 {sched.current_plan?.summary.metrics.scheduled_tasks}/{sched.current_plan?.summary.metrics.total_tasks} 任务 · 加权拖期 {fmtMinutes(sched.current_plan?.summary.metrics.weighted_tardiness)} · 最大完工 {fmtMinutes(sched.current_plan?.summary.metrics.makespan)}</p></div>
                <div className="gantt-controls"><Select aria-label="高亮订单" value={highlightOrder} onChange={(e) => chooseOrder(e.target.value)}><option value="">高亮全部订单</option>{visibleOrders.map((id) => <option key={id} value={id}>{id}</option>)}</Select></div>
              </div>
              <Gantt data={baseData} view={viewWindow} tz={tz} highlightOrder={highlightOrder} onTask={(t) => setSelectedTask({ data: baseData, task: t })} selectedTaskID={selectedTask?.task.task_id} />
              <GanttLegend snapshot={baseData.snapshot} />
              {diff && candData && <div className="compare-summary"><strong>对照结果</strong><span>改期/换机 {diff.changed}</span><span>新增 {diff.added}</span><span>移除 {diff.removed}</span><span>受影响订单 {diff.affectedOrders.length ? diff.affectedOrders.join('、') : '无'}</span><span>{diff.deltas.filter((d) => d.delta !== 0).slice(0, 3).map((d) => `${d.order_id} ${d.delta > 0 ? '+' : ''}${d.delta} 分`).join('；') || '订单完工时间不变'}</span></div>}
            </Card>
          ) : (
            <Card className="panel"><EmptyBlock title="尚无已发布计划"><p>当前没有可对照的基线。先运行四种方法并发布一版计划。</p><Button variant="primary" loading={batchBusy} disabled={!canRun} onClick={() => void runBatch(activeCaseID)}>运行四种方法</Button></EmptyBlock></Card>
          )}

          {compareDetail && candData && (
            <Card className="panel gantt-panel gantt-candidate-panel">
              <div className="gantt-panel-head">
                <div><div className="eyebrow">时间轴 · 候选方案（与上方共用时间刻度）</div><h2>{candData.title}</h2><p>{candData.subtitle} · {candidateStatusLabel(compareDetail.result)} · 加权拖期 {compareDetail.summary.weighted_tardiness === undefined ? '—' : fmtMinutes(compareDetail.summary.weighted_tardiness)} · 最大完工 {compareDetail.summary.makespan === undefined ? '—' : fmtMinutes(compareDetail.summary.makespan)}</p></div>
                <div className="gantt-controls"><Button size="sm" variant="ghost" onClick={() => { setCompareID(null); setCompareDetail(null) }} icon={<X size={14} />}>关闭对比</Button></div>
              </div>
              <Gantt data={candData} view={viewWindow} tz={tz} highlightOrder={highlightOrder} onTask={(t) => setSelectedTask({ data: candData, task: t })} selectedTaskID={selectedTask?.task.task_id} />
              <div className="chart-meta"><span>候选状态：{candidateStatusLabel(compareDetail.result)}</span><span>Go 独立校验：{compareDetail.result.metric_verified ? '通过（设备、前序、窗口、物料与指标）' : '未标记'}</span><span>求解器：{compareDetail.result.solver.name}{compareDetail.result.solver.version ? ` ${compareDetail.result.solver.version}` : ''}</span></div>
              {diff && (
                <div className="compare-table-wrap"><table className="data-table compact compare-table"><thead><tr><th>订单</th><th>基线完工</th><th>候选完工</th><th>变化</th><th>候选按期</th></tr></thead><tbody>{diff.deltas.map((d) => <tr key={d.order_id} className={highlightOrder === d.order_id ? 'row-highlight' : ''}><td className="mono">{d.order_id}</td><td>{d.base !== undefined ? fmtRelative(baseData!.snapshot.time_origin, d.base, tz) : '—'}</td><td>{d.cand !== undefined ? fmtRelative(candData.snapshot.time_origin, d.cand, tz) : '—'}</td><td className={d.delta > 0 ? 'text-danger' : d.delta < 0 ? 'text-success' : ''}>{d.delta > 0 ? '+' : ''}{d.delta} 分钟</td><td>{d.cand !== undefined && !d.late ? <Badge tone="success">按期</Badge> : <Badge tone="danger">拖期</Badge>}</td></tr>)}</tbody></table></div>
              )}
            </Card>
          )}

          <Card className="panel readiness-panel">
            <SectionHead title="待料与就绪时间" description="缺料未确认就是“待料”；已确认在途/未来产出是排程假设的时间来源，不是现场可领用。实际开工仍须收货、质检放行、备料预留并领料。" />
            {showContextSnapshot ? (
              waiting.length === 0 ? <div className="readiness-ok"><CheckCircle2 size={17} /><span>当前上下文快照没有待料工单。所有工单的组件就绪时间均不晚于业务时点。</span></div> : (
                <div className="table-wrap"><table className="data-table compact"><thead><tr><th>工单</th><th>订单</th><th>组件</th><th>尚需</th><th>就绪 / 待料</th><th>缺口说明</th></tr></thead><tbody>{waiting.map(({ wo, material }, i) => <tr key={`${wo.work_order_id}-${material.item_id}-${i}`}><td className="mono">{wo.work_order_id}</td><td className="mono">{wo.order_id}</td><td>{material.item_id} · {material.item_name}</td><td>{material.qty_short || Math.max(0, material.qty_required - material.qty_issued - material.qty_reserved)}</td><td>{material.blocked ? <Badge tone="danger">待料 · 无确认供给</Badge> : <><span className="mono">{fmtRelative(showContextSnapshot.time_origin, material.ready_min, tz)}</span><small className="block-sub">来自确认在途 / 未来工单产出</small></>}</td><td>{material.blocked_reason || (material.sources || []).slice(0, 2).map((s) => s.label).join(' / ')}</td></tr>)}</tbody></table></div>
              )
            ) : <EmptyBlock title="暂无快照">先运行试算。</EmptyBlock>}
          </Card>
        </div>

        <aside className="schedule-side">
          <Card className="panel jobs-panel">
            <SectionHead title="候选与求解任务" description={`${activeCase ? activeCase.name : '基线（当前现场）'} · 候选 ${contextCandidates.length} · 运行中 ${runningJobs.length}`} />
            {contextJobs.length > 0 && (
              <div className="job-list">
                {contextJobs.map((j) => (
                  <div className="job-row" key={j.id}>
                    <div><strong>{methodShort(j.method)}</strong><Badge tone={jobTone(j.status)}>{jobStatusLabel(j.status)}</Badge></div>
                    <div className="job-progress"><i style={{ width: `${j.progress}%` }} /></div>
                    <small>{j.error ? j.error.slice(0, 160) : j.status === 'succeeded' ? `候选 ${j.candidate_id}` : `进度 ${j.progress}%`}</small>
                    {selectedJob(j) && <button className="link-btn danger-link" onClick={() => void cancelJob(j)}><Ban size={13} /> 取消</button>}
                  </div>
                ))}
              </div>
            )}
            {contextCandidates.length === 0 ? <EmptyBlock title="还没有候选">点击“试算四种方法”，四个异步任务会共用同一份快照。</EmptyBlock> : contextCandidates.map((c) => (
              <div className={`candidate-card ${compareID === c.id ? 'comparing' : ''}`} key={c.id}>
                <div className="candidate-head">
                  <div><span className={`method-dot method-${c.method}`} /><strong>{methodLabel(c.method)}</strong><small>{fmtDateTime(c.created_at, tz)}</small></div>
                  <Badge tone={c.feasible ? c.optimal ? 'success' : 'info' : c.status === 'DISCARDED' ? 'neutral' : 'danger'}>{c.status === 'DISCARDED' ? '已撤销' : candidateStatusLabel(c)}</Badge>
                </div>
                <div className="candidate-metrics">
                  <div><span>加权总拖期</span><b>{c.feasible ? fmtNum(c.weighted_tardiness) : '—'}<small> 分钟</small></b></div>
                  <div><span>最大完工</span><b>{c.feasible ? fmtNum(c.makespan) : '—'}<small> 分钟</small></b></div>
                  <div><span>求解耗时</span><b>{c.solve_ms}<small> ms</small></b></div>
                </div>
                <div className="candidate-tags">
                  {c.optimal && <Badge tone="success">最优已证明</Badge>}
                  {c.stale && <Badge tone="warn">旧版本 · 只读</Badge>}
                  {c.published && <Badge tone="success">已发布来源</Badge>}
                  {c.status === 'FEASIBLE' && !c.optimal && <Badge tone="info">可行未证最优</Badge>}
                </div>
                {c.status_note && <p className="candidate-note">{c.status_note}</p>}
                <div className="candidate-actions">
                  <Button size="sm" onClick={() => void viewComparison(c)} icon={<Eye size={14} />} disabled={!c.feasible}>{compareID === c.id ? '收起' : '对比'}</Button>
                  <Button size="sm" variant="primary" onClick={() => void publishCandidate(c)} disabled={!canPublish || c.stale || !c.feasible || c.published || c.status === 'DISCARDED'} title={c.stale ? '候选依据旧版本，不能覆盖已发布计划' : c.published ? '已作为某个已发布版本的来源' : !c.feasible ? '未排全，不能发布' : !canPublish ? '当前身份无权发布' : '确认发布'} icon={<CheckCircle2 size={14} />}>发布</Button>
                  <Button size="sm" variant="ghost" onClick={() => void discardCandidate(c)} disabled={c.published || c.status === 'DISCARDED' || !canRun} title="撤销未发布方案，不影响现场">撤销</Button>
                </div>
              </div>
            ))}
            {contextCandidates.some((c) => c.stale) && <p className="side-note"><ShieldCheck size={14} /> 过期候选保留只读历史，但发布接口会再次检查状态版本并拒绝覆盖。</p>}
          </Card>

          <Card className="panel history-panel">
            <SectionHead title="已发布版本" description={`共 ${sched.plan_versions.length} 个固化版本；当前 V${String(sched.current_plan?.summary.version_no || 0).padStart(2, '0')}`} />
            <div className="version-list">
              {sched.plan_versions.map((p) => (
                <div className={`version-row ${p.is_current ? 'current' : ''}`} key={p.id}>
                  <div><strong>V{String(p.version_no).padStart(2, '0')}</strong><small>{p.id} · {methodShort(p.method)}</small></div>
                  <div className="version-metrics"><span>拖期 {fmtNum(p.metrics.weighted_tardiness)} 分</span><span>完工 {fmtNum(p.metrics.makespan)} 分</span></div>
                  <div className="version-meta">{p.is_current ? <Badge tone="success">当前</Badge> : <span>{fmtDateTime(p.published_at, tz)}</span>}{p.stale && <Badge tone="warn">落后现场</Badge>}</div>
                </div>
              ))}
            </div>
          </Card>

          <Card className="panel plan-policy">
            <SectionHead title="本页口径" />
            <ul className="policy-list">
              <li><b>目标：</b>先最小化订单加权总拖期，再最小化最大完工时间；同分不虚构提升。</li>
              <li><b>订单完成：</b>该订单所有必需末工序的最晚结束时间。</li>
              <li><b>时间：</b>分钟整数；班次 08–12 / 13–17（工作日），停机与锁定工序固定不可移动。</li>
              <li><b>发布：</b>仅在状态版本与现场一致且全部任务已排定时允许；旧候选只能查看。</li>
            </ul>
          </Card>
        </aside>
      </div>

      {selectedTask && (
        <TaskDrawer data={selectedTask.data} task={selectedTask.task} baseData={baseData} tz={tz} nowVersion={sched.current_version} canLock={can('plan:lock')} onClose={() => setSelectedTask(null)} onLock={() => void refresh()} currentView={selectedTask.data.key === 'base' && !currentPlanStale} />
      )}
      {caseModal && <CaseModal kind={caseModal} master={master} inventory={inventory} clock={bootstrap!.state.clock_at} tz={tz} onClose={() => setCaseModal(null)} onCreated={async (id) => { setCaseModal(null); setActiveCaseID(id); setCompareID(null); setCompareDetail(null); updateURL(id, highlightOrder); await runBatch(id) }} />}
      {urgentModal && <UrgentModal master={master} tz={tz} clock={bootstrap!.state.clock_at} onClose={() => setUrgentModal(false)} onCreated={async () => { setUrgentModal(false); setActiveCaseID(''); setCompareID(null); setCompareDetail(null); updateURL('', highlightOrder); await refresh(); await runBatch('') }} />}
    </div>
  )

  function openCaseModal(kind: 'downtime' | 'material_delay') {
    setCaseModal(kind)
  }
}

function candidateStatusLabel(c: CandidateSummary | ScheduleResult): string {
  const status = 'status' in c ? c.status : ''
  if (status === 'OPTIMAL') return '最优已证明'
  if (status === 'FEASIBLE') return '可行（未证最优）'
  if (status === 'INFEASIBLE') return '不可行'
  if (status === 'TIMEOUT_NO_SOLUTION') return '超时无解'
  if (status === 'HEURISTIC_FAILED') return '启发式未排全'
  if (status === 'DISCARDED') return '已撤销'
  if (status === 'ERROR') return '求解错误'
  return status || '—'
}
function jobStatusLabel(s: string): string {
  return ({ queued: '排队中', running: '求解中', succeeded: '已完成', failed: '失败', cancelled: '已取消', interrupted: '重启中断' } as Record<string, string>)[s] || s
}
function jobTone(s: string): 'neutral' | 'info' | 'success' | 'warn' | 'danger' {
  return s === 'succeeded' ? 'success' : s === 'failed' ? 'danger' : s === 'cancelled' || s === 'interrupted' ? 'warn' : 'info'
}

function formatChanges(ch: Record<string, unknown>, tz: string): string {
  const kind = String(ch.kind || '')
  if (kind === 'downtime') return `停机 · ${ch.machine_id} · ${fmtDateTime(String(ch.start_at || ''), tz)} → ${fmtDateTime(String(ch.end_at || ''), tz)}${ch.reason ? ` · ${ch.reason}` : ''}`
  if (kind === 'material_delay') return `来料延期 · 采购行 #${ch.po_line_id} · 新承诺 ${fmtDateTime(String(ch.new_promised_at || ''), tz)}${ch.reason ? ` · ${ch.reason}` : ''}`
  if (kind === 'urgent_order') return `急单插入 · 订单 ${ch.order_id || ''} · ${ch.item_id || ''} × ${ch.qty || ''}${ch.due_at ? ` · 交期 ${fmtDateTime(String(ch.due_at), tz)}` : ''}`
  return JSON.stringify(ch)
}

function GanttLegend({ snapshot }: { snapshot: ScheduleSnapshot }) {
  const centers = new Map<string, { id: string; name: string }>()
  snapshot.resources.forEach((r) => centers.set(r.work_center_id, { id: r.work_center_id, name: r.work_center_name }))
  return (
    <div className="gantt-legend">
      {[...centers.values()].map((wc) => <span key={wc.id}><i style={{ background: WC_COLORS[wc.id] || '#64748b' }} />{wc.name}</span>)}
      <span><i className="legend-lock"><Lock size={10} /></i>锁定时段</span>
      <span><i className="legend-late" />越过交期</span>
      <span><i className="legend-down" />停机 / 非工作时段</span>
    </div>
  )
}

function Gantt({ data, view, tz, highlightOrder, onTask, selectedTaskID }: {
  data: GanttData; view: { start: number; end: number; ticks: number[] }; tz: string; highlightOrder: string;
  onTask: (t: SnapshotTask) => void; selectedTaskID?: string
}) {
  const { snapshot, assignments } = data
  const byM = new Map<string, Assignment[]>()
  assignments.forEach((a) => { const arr = byM.get(a.machine_id) || []; arr.push(a); byM.set(a.machine_id, arr) })
  const byTask = new Map(assignments.map((a) => [a.task_id, a]))
  const span = Math.max(1, view.end - view.start)
  const left = (m: number) => ((m - view.start) / span) * 100
  const width = (s: number, e: number) => ((e - s) / span) * 100
  const origin = snapshot.time_origin
  return (
    <div className="gantt-scroll" role="region" aria-label="甘特图，可横向滚动">
      <div className="gantt-inner">
        <div className="gantt-head">
          <div className="gantt-corner">设备 / 班次日历</div>
          <div className="gantt-axis">
            {view.ticks.map((t) => <span className="axis-tick" key={t} style={{ left: `${Math.max(0, left(t))}%` }}>{fmtDateTime(fromMin(origin, t), tz)}</span>)}
          </div>
        </div>
        <div className="gantt-body">
          {snapshot.resources.map((r) => (
            <div className="gantt-row" key={r.id}>
              <div className="gantt-label"><strong>{r.name}</strong><span>{r.work_center_name}<em className="mono">{r.id}</em></span></div>
              <div className="gantt-track">
                {r.windows.map((w, i) => {
                  const a = Math.max(w[0], view.start), b = Math.min(w[1], view.end)
                  return b > a ? <span className="gantt-window" key={i} style={{ left: `${left(a)}%`, width: `${width(a, b)}%` }} /> : null
                })}
                {(snapshot.downtime || []).filter((d) => d.machine_id === r.id).map((d, i) => {
                  const a = Math.max(d.start_min, view.start), b = Math.min(d.end_min, view.end)
                  return b > a ? <span className="gantt-downtime" key={`d-${i}`} style={{ left: `${left(a)}%`, width: `${width(a, b)}%` }} title={`停机：${d.reason}`} /> : null
                })}
                {view.ticks.map((t) => <span className="gantt-gridline" key={`g-${t}`} style={{ left: `${left(t)}%` }} />)}
                {(byM.get(r.id) || []).map((a) => {
                  const t = snapshot.tasks.find((x) => x.task_id === a.task_id)
                  if (!t) return null
                  const dim = highlightOrder && t.order_id !== highlightOrder
                  const late = a.end_min > t.due_min
                  const selected = selectedTaskID === t.task_id
                  return (
                    <button type="button" key={a.task_id} className={`gantt-bar ${selected ? 'selected' : ''} ${late ? 'late' : ''} ${t.locked ? 'locked' : ''} ${dim ? 'dim' : ''}`}
                      style={{ left: `${left(a.start_min)}%`, width: `${width(a.start_min, a.end_min)}%`, background: WC_COLORS[t.work_center_id] || '#64748b' }}
                      onClick={() => onTask(t)} title={`${t.work_order_id} · ${t.name}\n${fmtRelative(origin, a.start_min, tz)} → ${fmtRelative(origin, a.end_min, tz)}\n订单 ${t.order_id}${t.locked ? ' · 锁定' : ''}${late ? ' · 越过订单交期' : ''}`}>
                      {t.locked && <Lock size={10} className="bar-lock" aria-hidden />}
                      {late && <AlertTriangle size={10} className="bar-late-icon" aria-hidden />}
                      <span>{t.name}</span>
                    </button>
                  )
                })}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

function TaskDrawer({ data, task, baseData, tz, nowVersion, canLock, onClose, onLock, currentView }: {
  data: GanttData; task: SnapshotTask; baseData: GanttData | null; tz: string; nowVersion: number; canLock: boolean; onClose: () => void; onLock: () => void; currentView: boolean
}) {
  const { bootstrap, can, refresh, toast } = useApp()
  const snap = data.snapshot
  const a = data.assignments.find((x) => x.task_id === task.task_id)
  const baseA = baseData?.assignments.find((x) => x.task_id === task.task_id)
  const order = snap.orders.find((o) => o.order_id === task.order_id)
  const wo = snap.work_orders.find((w) => w.work_order_id === task.work_order_id)
  const preds = task.predecessors.map((id) => snap.tasks.find((t) => t.task_id === id)).filter(Boolean) as SnapshotTask[]
  const [busy, setBusy] = useState(false)
  const canLockHere = currentView && canLock && task.status === 'pending' && data.key === 'base'
  const lock = async () => {
    setBusy(true)
    try {
      await post(`/api/work-orders/${task.work_order_id}/lock`, { seq: task.seq, locked: !task.locked })
      toast.success(task.locked ? '已解除该工序锁定；重新试算后可重排' : '已锁定该工序的计划时段；重新试算时其余任务重排、此任务保持')
      await refresh(); onLock(); onClose()
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }
  if (!a) return null
  const origin = snap.time_origin
  const matSources = wo?.materials.flatMap((m) => m.sources || []) || []
  return (
    <Drawer title={`${task.name} · ${task.work_order_id}`} eyebrow={`工序 ${task.seq} · ${task.work_center_name}`} onClose={onClose}>
      <div className="task-badges">
        <Badge tone={task.locked ? 'warn' : task.status === 'pending' ? 'info' : 'neutral'}>{task.locked ? '锁定 / 已固定' : opStatusLabel[task.status] || task.status}</Badge>
        <Badge tone="neutral">订单 {task.order_id}</Badge>
        {task.material_blocked && <Badge tone="danger">待料</Badge>}
      </div>
      <div className="drawer-grid">
        <div><span>计划开始</span><strong>{fmtRelative(origin, a.start_min, tz)}</strong></div>
        <div><span>计划结束</span><strong>{fmtRelative(origin, a.end_min, tz)}</strong></div>
        <div><span>设备</span><strong>{a.machine_id}</strong></div>
        <div><span>整批数量</span><strong>{task.qty} 件</strong></div>
        <div><span>时长</span><strong>{a.end_min - a.start_min} 分钟</strong></div>
        <div><span>订单交期 / 权重</span><strong>{order ? fmtRelative(origin, order.due_min, tz) : '—'} · {order?.weight ?? '—'}</strong></div>
      </div>
      {order && <div className={`order-impact-strip ${a.end_min > order.due_min ? 'impact-late' : ''}`}><strong>对订单的影响</strong><span>{order.order_id} · {order.customer}</span><span>若本工序完成于 {a.end_min > order.due_min ? '交期之后' : '交期之前'}，订单完工目标 {fmtRelative(origin, order.due_min, tz)}，{a.end_min > order.due_min ? `拖期 ${fmtMinutes(a.end_min - order.due_min)}` : '不拖期'}。</span></div>}
      {data.key === 'candidate' && baseA && (baseA.start_min !== a.start_min || baseA.machine_id !== a.machine_id) && (
        <InlineNotice tone="info" title="相对已发布计划的调整">原：{fmtRelative(origin, baseA.start_min, tz)} · {baseA.machine_id} → 新：{fmtRelative(origin, a.start_min, tz)} · {a.machine_id}（{a.start_min - baseA.start_min > 0 ? '+' : ''}{a.start_min - baseA.start_min} 分钟）</InlineNotice>
      )}
      {data.key === 'candidate' && !baseA && <InlineNotice tone="info">这是候选新增工序，上一已发布计划中没有对应任务。</InlineNotice>}
      <h3 className="drawer-subhead">作业顺序与前置工序（{preds.length}）</h3>
      {preds.length === 0 ? <p className="muted-line">无前置工序：可在物料就绪和日期可行窗口内开工。</p> : <div className="source-list">{preds.map((p) => <div key={p.task_id} className="source-row"><Badge tone="neutral">前置</Badge><div><strong>{p.name} · {p.work_order_id}</strong><small>工序 {p.seq} · {p.work_center_name}</small></div></div>)}</div>}
      <h3 className="drawer-subhead">候选设备与整批时长</h3>
      <div className="table-wrap"><table className="data-table compact"><thead><tr><th>设备</th><th>整批时长</th><th>是否计划设备</th></tr></thead><tbody>{task.candidates.map((m) => <tr key={m}><td className="mono">{m}</td><td>{task.durations[m]} 分钟</td><td>{m === a.machine_id ? <Badge tone="success">本方案选择</Badge> : '—'}</td></tr>)}</tbody></table></div>
      <h3 className="drawer-subhead">物料就绪依据</h3>
      {task.material_blocked ? <InlineNotice tone="danger" title="待料，快照不可行">缺料未确认，不能通过漏排该工单来改善指标；请先收货/确认供给或调整交期后重算。</InlineNotice> : (
        <p className="muted-line">本工序最早可开始时间受工单物料就绪约束：<strong>{fmtRelative(origin, task.material_ready_min, tz)}</strong>（以快照时点为基准）。这不是现场可领用凭据。</p>
      )}
      {wo && (
        <div className="source-list">
          {wo.materials.map((m) => <div key={m.item_id} className="source-row"><Badge tone={m.blocked ? 'danger' : m.ready_min > Number(snap.meta?.now_min || 0) ? 'warn' : 'neutral'}>{m.blocked ? '待料' : m.ready_min > Number(snap.meta?.now_min || 0) ? '预计就绪' : '就绪'}</Badge><div><strong>{m.item_id} · {m.item_name}</strong><small>需 {m.qty_required} · 已领 {m.qty_issued} · 预留 {m.qty_reserved} · {fmtRelative(origin, m.ready_min, tz)}</small></div></div>)}
        </div>
      )}
      {matSources.length > 0 && <details className="source-details"><summary>分配依据（{matSources.length} 条）</summary>{matSources.map((s, i) => <div className="source-row" key={i}><Badge tone="neutral">{s.source_type === 'purchase_order' ? '确认在途' : s.source_type === 'work_order_output' ? '工单产出' : s.source_type === 'reservation' ? '已预留' : '现有库存'}</Badge><div><strong>{s.label}</strong><small>{s.qty} 件 · 可用 {fmtRelative(origin, s.available_at_min, tz)}</small></div></div>)}</details>}
      {data.key === 'base' && task.status !== 'pending' && <InlineNotice tone="info">该工序已开工/已完工：时间由实际流水固定，任何重排都不得把它排回过去。</InlineNotice>}
      {data.key === 'base' && task.status === 'pending' && task.locked && <InlineNotice tone="warn">该工序已锁定时段；重新试算会保留其设备与开始时间。</InlineNotice>}
      <div className="drawer-actions">
        {data.key === 'base' && task.status === 'pending' && (
          <Button variant={task.locked ? 'secondary' : 'primary'} loading={busy} onClick={() => void lock()} disabled={!canLockHere} icon={task.locked ? <LockOpen size={15} /> : <Lock size={15} />} title={!canLock ? '当前身份无权锁定工序' : !currentView ? '已发布计划落后于现场；请重新试算并发布后再锁定' : !task.locked ? '锁定未开工工序的计划时段' : '解除锁定'}>
            {task.locked ? '解除锁定' : '锁定未开工工序'}
          </Button>
        )}
        <Link to={`/execution?wo=${task.work_order_id}`} className="btn btn-secondary btn-md">去工位执行 <ArrowRight size={14} /></Link>
      </div>
    </Drawer>
  )
}

function CaseModal({ kind, master, inventory, clock, tz, onClose, onCreated }: {
  kind: 'downtime' | 'material_delay'; master: MasterData | null; inventory: InventoryOverview | null; clock: string; tz: string; onClose: () => void; onCreated: (id: string) => Promise<void>
}) {
  const { toast } = useApp()
  const machines = master?.machines.filter((m) => m.active) || []
  const openLines = (inventory?.purchase_orders || []).flatMap((po) => po.lines.filter((l) => l.qty_open > 0 && ['confirmed', 'partially_received'].includes(po.status)).map((l) => ({ ...l, supplier: po.supplier_name })))
  const [machine, setMachine] = useState(machines[0]?.id || '')
  const [start, setStart] = useState(toLocalInput(new Date(new Date(clock).getTime() + 24 * 3600 * 1000).toISOString(), tz))
  const [end, setEnd] = useState(toLocalInput(new Date(new Date(clock).getTime() + 26 * 3600 * 1000).toISOString(), tz))
  const [reason, setReason] = useState('设备计划检修')
  const [lineID, setLineID] = useState(openLines[0] ? String(openLines[0].id) : '')
  const line = openLines.find((l) => String(l.id) === lineID)
  const [newAt, setNewAt] = useState(line ? toLocalInput(new Date(new Date(line.promised_at).getTime() + 24 * 3600 * 1000).toISOString(), tz) : '')
  const [busy, setBusy] = useState(false)
  if (kind === 'downtime' && machines.length === 0) {
    return <Modal title="设备停机假设" onClose={onClose}><EmptyBlock title="没有可用设备">先完成主数据设备与班次配置。</EmptyBlock></Modal>
  }
  if (kind === 'material_delay' && openLines.length === 0) {
    return <Modal title="来料延期假设" onClose={onClose}><EmptyBlock title="没有未收采购行">先运行 MRP 并人工确认采购建议，生成已确认在途。</EmptyBlock></Modal>
  }
  const submit = async () => {
    setBusy(true)
    try {
      const payload: Record<string, unknown> = kind === 'downtime'
        ? { name: `停机 · ${machine}`, kind: 'downtime', machine_id: machine, start_at: zonedInputToIso(start, tz), end_at: zonedInputToIso(end, tz), reason: reason.trim() || '设备检修' }
        : { name: `来料延期 · ${line?.item_id || ''}`, kind: 'material_delay', po_line_id: Number(lineID), new_promised_at: zonedInputToIso(newAt, tz), reason: reason.trim() || '供应商延误假设' }
      const c = await post<PlanningCaseSummary>('/api/planning-cases', payload)
      toast.success('已保存变化前基线并创建只读假设；正在启动四种方法试算')
      await onCreated(c.id)
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }
  return (
    <Modal title={kind === 'downtime' ? '设备停机假设' : '来料延期假设'} subtitle="只复制当前现场为只读快照并叠加假设，不改已发布计划。试算后可选择是否发布固化。" onClose={onClose}
      footer={<><Button onClick={onClose} disabled={busy}>取消</Button><Button variant="primary" loading={busy} onClick={() => void submit()}>创建并试算四种方法</Button></>}>
      {kind === 'downtime' ? (
        <>
          <Field label="停机设备"><Select value={machine} onChange={(e) => setMachine(e.target.value)}>{machines.map((m) => <option key={m.id} value={m.id}>{m.id} · {m.name}（{m.work_center}）</option>)}</Select></Field>
          <div className="form-row"><Field label="开始（场景时区）"><Input type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} /></Field><Field label="结束（场景时区）"><Input type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} /></Field></div>
          <Field label="原因"><Input value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
          <InlineNotice tone="warn">若新停机与执行中/已锁定的固定工序重叠，后端会明确拒绝，不会自动打断现场。</InlineNotice>
        </>
      ) : (
        <>
          <Field label="延期采购行"><Select value={lineID} onChange={(e) => { setLineID(e.target.value); const picked = openLines.find((l) => String(l.id) === e.target.value); if (picked) setNewAt(toLocalInput(new Date(new Date(picked.promised_at).getTime() + 24 * 3600 * 1000).toISOString(), tz)) }}>{openLines.map((l) => <option key={l.id} value={l.id}>{l.po_id} / 行 {l.line_no} · {l.item_name} · 未收 {l.qty_open} · 原承诺 {fmtDateTime(l.promised_at, tz)}</option>)}</Select></Field>
          <Field label="新的到货承诺时间（场景时区）" hint="必须晚于当前承诺；基线会保存延期前的物料分配与就绪时间。"><Input type="datetime-local" value={newAt} onChange={(e) => setNewAt(e.target.value)} /></Field>
          <Field label="原因（可选）"><Input value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
          <InlineNotice tone="info">这里创建排程对照假设；新增的缺口与订单影响会在对照中显示。若要真实拆分/催料/改期，请到“物料与采购 → 供应商延误”。</InlineNotice>
        </>
      )}
    </Modal>
  )
}

function UrgentModal({ master, tz, clock, onClose, onCreated }: { master: MasterData | null; tz: string; clock: string; onClose: () => void; onCreated: () => Promise<void> }) {
  const { toast } = useApp()
  const items = master?.items.filter((i) => i.active && i.kind === 'make') || []
  const [itemID, setItemID] = useState(items[0]?.id || '')
  const [qty, setQty] = useState('2')
  const [due, setDue] = useState(toLocalInput(new Date(new Date(clock).getTime() + 4 * 24 * 3600 * 1000).toISOString(), tz))
  const [weight, setWeight] = useState('5')
  const [customer, setCustomer] = useState('急单客户（虚构）')
  const [id, setId] = useState('')
  const [busy, setBusy] = useState(false)
  const submit = async () => {
    if (!itemID || !Number.isInteger(Number(qty)) || Number(qty) <= 0 || !due) { toast.error(new Error('请填写物料、正整数数量与交期')); return }
    setBusy(true)
    try {
      const res = await post<{ message: string; order: { id: string }; mrp_run_id: string; converted: unknown[] }>('/api/urgent-orders', { id: id.trim(), customer, item_id: itemID, qty: Number(qty), due_at: zonedInputToIso(due, tz), priority_weight: Number(weight), confirm_material: true })
      toast.success(res.message)
      await onCreated()
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }
  if (items.length === 0) return <Modal title="急单插入" onClose={onClose}><EmptyBlock title="没有可用的自制成品">请先配置物料与工艺路线。</EmptyBlock></Modal>
  return (
    <Modal title="急单插入" subtitle="真实新增已确认需求，不是只读假设；会重算 MRP、人工确认本次开放建议并生成工单/采购单，原已发布计划不自动改变。" onClose={onClose}
      footer={<><Button onClick={onClose} disabled={busy}>取消</Button><Button variant="primary" loading={busy} onClick={() => void submit()}>确认急单并试算</Button></>}>
      <div className="form-row">
        <Field label="急单成品"><Select value={itemID} onChange={(e) => setItemID(e.target.value)}>{items.map((i) => <option key={i.id} value={i.id}>{i.id} · {i.name}</option>)}</Select></Field>
        <Field label="数量"><Input type="number" min={1} value={qty} onChange={(e) => setQty(e.target.value)} /></Field>
      </div>
      <div className="form-row">
        <Field label="交期（场景时区）"><Input type="datetime-local" value={due} onChange={(e) => setDue(e.target.value)} /></Field>
        <Field label="优先级权重"><Input type="number" min={1} value={weight} onChange={(e) => setWeight(e.target.value)} /></Field>
      </div>
      <div className="form-row">
        <Field label="客户（虚构）"><Input value={customer} onChange={(e) => setCustomer(e.target.value)} /></Field>
        <Field label="订单号（留空自动生成）"><Input value={id} onChange={(e) => setId(e.target.value)} placeholder="SO-URG-…" /></Field>
      </div>
      <InlineNotice tone="warn" title="这不是无害试算">点击确认会立即增加一张已确认订单，重跑 MRP 并确认所有新产生的开放建议（可能新增自制工单与采购单）；这会增加数据版本。旧排程候选只能查看，必须重新试算后才能发布。</InlineNotice>
    </Modal>
  )
}
