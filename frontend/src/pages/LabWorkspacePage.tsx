import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { ArrowLeft, Download, GitBranch, Play, RefreshCw, Undo2, FlaskConical, ShieldCheck, CircleSlash } from 'lucide-react'
import { api, errorText, post } from '../api'
import { useApp } from '../app-context'
import { Badge, Button, Card, InlineNotice, Field, Input, LoadingBlock, PageIntro, SectionHead, Select } from '../ui'

interface Capability { key: string; label: string; ready: boolean; missing?: string[]; reason?: string; can_run?: boolean }
interface Version {
  id: string; workspace_id: string; parent_id: string; label: string; note: string; kind: string; domain: string
  content_hash: string; change_summary: string; status: string; created_at: string; created_by: string
  is_head: boolean; counts?: Record<string, number>; changes?: {scope: string; id?: string; field?: string; from?: unknown; to?: unknown; change?: string}[]
}
interface Workspace { id: string; name: string; description: string; template: string; created_at: string; created_by: string; archived: boolean; head_version_id: string; version_count: number; domain?: string; capabilities?: Capability[] }
interface Job { id: string; workspace_id: string; version_id: string; kind: string; state: string; progress: number; attempt: number; generation: number; created_at: string; started_at?: string; finished_at?: string; error_code?: string; error_message?: string; result?: any; params?: any; timeout_sec?: number; queue_wait_ms?: number }
interface VersionDetail { version: Version; data: any; capabilities: Capability[] }

function terminal(s: string) { return ['succeeded', 'failed', 'cancelled', 'interrupted'].includes(s) }
function jsonDownload(name: string, value: unknown) {
  const blob = new Blob([JSON.stringify(value, null, 2)], { type: 'application/json' }); const url = URL.createObjectURL(blob)
  const a = document.createElement('a'); a.href = url; a.download = name; a.click(); URL.revokeObjectURL(url)
}
function fmt(v: unknown, digits = 2): string { if (v === null || v === undefined) return '—'; if (typeof v === 'number') return Number.isInteger(v) ? String(v) : v.toFixed(digits); return String(v) }
function downloadText(name: string, text: string) { const blob = new Blob([text], { type: 'text/markdown;charset=utf-8' }); const url = URL.createObjectURL(blob); const a = document.createElement('a'); a.href = url; a.download = name; a.click(); URL.revokeObjectURL(url) }
function mfgCompareMarkdown(jobId: string, r: any): string {
  const os = r.order_summary || {}
  const lines = ['# LinePilot 制造方案对比报告', '', `job: ${jobId}`,
    `求解可行性(solver_feasible): ${r.solver_feasible}`, `订单可执行性(order_executability): ${r.order_executability}`, `成本可比(cost_comparable): ${r.cost_comparable}`, '',
    '## 订单可执行汇总', String(os.text || ''), '',
    '## 各情景：求解 vs 订单可执行 vs 成本可比',
    '|情景|求解可行|订单可执行|已排/受阻|晚交|成本可比|受阻原因|', '|---|---|---|---|---|---|---|']
  for (const [, x] of Object.entries(os.scenarios || {}) as any[]) {
    lines.push(`|${x.label}|${x.solver_feasible ? '是' : '否'}|${x.order_executability === 'all' ? '全部订单可执行' : x.order_executability === 'partial' ? '部分订单可执行' : '均不可执行'}（${x.order_executability}）|${x.scheduled_orders}/${x.blocked_orders_count}|${(x.late_orders || []).join('、') || '无'}|${x.cost_comparable ? '是' : '否（不可比较）'}|${x.blocked_reason_summary || '无'}|`)
  }
  lines.push('', '## 每单完工/延期（受阻订单为空，不能当 0 或按时）',
    '|订单|基准完工|延迟完工|催料完工|加班完工|基准延期|延迟延期|催料延期|加班延期|', '|---|---|---|---|---|---|---|---|---|')
  for (const o of (r.comparison?.orders || [])) lines.push(`|${o.order_id}|${fmt(o.baseline_completion_min)}|${fmt(o.delayed_completion_min)}|${fmt(o.expedite_completion_min)}|${fmt(o.overtime_completion_min)}|${fmt(o.baseline_tardiness_min)}|${fmt(o.delayed_tardiness_min)}|${fmt(o.expedite_tardiness_min)}|${fmt(o.overtime_tardiness_min)}|`)
  lines.push('', '## 成本模型（被阻断订单存在时金额不可比较）', '|情景|可比较|估计成本|延期成本|加班分钟|加班成本|催料费|', '|---|---|---|---|---|---|---|')
  for (const [k, x] of Object.entries(r.scenarios || {}) as any[]) { const c = (x as any).cost_model || {}; lines.push(`|${(x as any).label || k}|${c.comparable ? '是' : '否（不可比较）'}|${fmt(c.estimated_cost)}|${fmt(c.tardiness_cost)}|${fmt(c.overtime_used_min)}|${fmt(c.overtime_cost)}|${fmt(c.expedite_cost)}|`) }
  lines.push('', '成本假设：' + JSON.stringify(r.cost_assumptions), '', '图候选（非排程结论）：' + JSON.stringify(r.graph_candidates?.order_ids || []), '', r.note || '')
  return lines.join('\n')
}
export default function LabWorkspacePage() {
  const { id = '' } = useParams()
  const [params] = useSearchParams()
  const { toast, can, bootstrap } = useApp()
  const [detail, setDetail] = useState<{ workspace: Workspace; versions: Version[]; jobs: Job[] } | null>(null)
  const [versionId, setVersionId] = useState('')
  const [vd, setVd] = useState<VersionDetail | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [job, setJob] = useState<Job | null>(null)
  const [runKind, setRunKind] = useState('')
  const [branchLabel, setBranchLabel] = useState('')
  const [uplift, setUplift] = useState('')
  const [budget, setBudget] = useState('')
  const [inboundId, setInboundId] = useState('')
  const [delayDays, setDelayDays] = useState('2')
  const [openPoId, setOpenPoId] = useState('')
  const [arrivalPolicy, setArrivalPolicy] = useState('version')
  const [mfgDelayLine, setMfgDelayLine] = useState('')
  const [mfgDelayDays, setMfgDelayDays] = useState('2')
  const [mfgOvertime, setMfgOvertime] = useState('120')
  const [busyBranch, setBusyBranch] = useState(false)
  const userId = bootstrap?.user?.id || ''
  const contextKey = `${id}|${versionId}|${userId}`
  const contextRef = useRef(contextKey); contextRef.current = contextKey
  const prevContextRef = useRef('')
  const activeRunRef = useRef(0)
  const idRef = useRef(id); idRef.current = id

  // Workspace/version/identity context is the only owner of a result card.
  // Any context change immediately removes the card + its export entry points
  // and invalidates in-flight polling; an old response can never write back.
  useEffect(() => {
    if (prevContextRef.current && prevContextRef.current !== contextKey) {
      activeRunRef.current += 1
      setJob(null); setBusy(''); setRunKind(''); setError('')
    }
    prevContextRef.current = contextKey
  }, [contextKey])

  const loadWorkspace = useCallback(async (preferredVersion?: string) => {
    try {
      const d = await api<{ workspace: Workspace; versions: Version[]; jobs: Job[] }>(`/api/v2/workspaces/${id}`)
      if (idRef.current !== id) return   // stale workspace response: never overwrite the active workspace
      setDetail(d); setError('')
      setVersionId((old) => preferredVersion || (old && d.versions.some((v) => v.id === old) ? old : d.workspace.head_version_id))
    } catch (e) { if (idRef.current === id) setError(errorText(e)) }
  }, [id])
  useEffect(() => { void loadWorkspace(params.get('version') || '') }, [loadWorkspace])

  useEffect(() => {
    if (!versionId) { setVd(null); return }
    let alive = true
    api<VersionDetail>(`/api/v2/versions/${versionId}`).then((d) => { if (alive) setVd(d) }).catch((e) => { if (alive) setError(errorText(e)) })
    return () => { alive = false }
  }, [versionId])

  useEffect(() => {
    if (!vd?.data) return
    const ib = vd.data.inbound?.[0]?.id || ''; if (inboundId === '') setInboundId(ib)
    const po = vd.data.open_pos?.[0]?.line_id || ''; if (openPoId === '') setOpenPoId(po); if (mfgDelayLine === '') setMfgDelayLine(po)
  }, [vd?.version?.id])

  const salesReady = vd?.capabilities?.find((c) => c.key === 'sales')?.can_run ?? false
  const mfgReady = vd?.capabilities?.find((c) => c.key === 'manufacturing')?.ready ?? false
  const salesCap = vd?.capabilities?.find((c) => c.key === 'sales')
  const mfgCap = vd?.capabilities?.find((c) => c.key === 'manufacturing')
  const counts = vd?.version?.counts || {}
  const v = vd?.version
  const inboundRows: any[] = vd?.data?.inbound || []
  const openPoRows: any[] = vd?.data?.open_pos || []

  async function waitForJob(jid: string): Promise<Job> {
    for (let i = 0; i < 300; i++) {
      const j = await api<Job>(`/api/v2/jobs/${jid}`)
      if (terminal(j.state)) return j
      await new Promise((r) => setTimeout(r, 300))
    }
    throw new Error('任务超过本地轮询窗口，仍在运行；可稍后刷新查看任务状态')
  }

  async function run(kind: string) {
    if (!versionId) return
    const gen = contextRef.current
    const seq = ++activeRunRef.current
    const wsId = id; const vid = versionId
    setBusy('run'); setRunKind(kind); setJob(null); setError('')
    try {
      const p: Record<string, unknown> = { method: 'moving_average', window: 7 }
      if (kind === 'forecast') p.horizon_days = 3
      if (kind === 'simulate_sales' || kind === 'risk_sales') p.arrival_policy = arrivalPolicy
      if (kind === 'risk_sales') { p.samples = 100; p.seed = 42 }
      if (kind === 'simulate_manufacturing') { p.delay_days = Number(mfgDelayDays) || 0; p.overtime_minutes = Number(mfgOvertime) || 0; p.solve_seconds = 5; if (mfgDelayLine) p.delay_line_id = mfgDelayLine }
      if (kind === 'compare_manufacturing') { p.delay_days = Number(mfgDelayDays) || 2; p.overtime_minutes = Number(mfgOvertime) || 120; p.solve_seconds = 5; if (mfgDelayLine) p.delay_line_id = mfgDelayLine }
      const r = await post<{ job: Job }>(`/api/v2/workspaces/${wsId}/versions/${vid}/runs`, { kind, params: p, idempotency_key: `ui-${kind}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}` })
      if (contextRef.current !== gen || activeRunRef.current !== seq) return
      const j = await waitForJob(r.job.id)
      if (contextRef.current !== gen || activeRunRef.current !== seq) return
      setJob(j)
      if (j.state === 'succeeded') toast.success(`${kind} 已完成（真实 Go 任务 / ${j.attempt} 次尝试）`)
      else toast.error(new Error(`${j.state}：${j.error_code || ''} ${j.error_message || ''}`))
    } catch (e) {
      if (contextRef.current === gen && activeRunRef.current === seq) { setError(errorText(e)); toast.error(e) }
    } finally {
      if (activeRunRef.current === seq) { setBusy(''); setRunKind('') }
    }
  }
  function changeVersion(v: string) {
    activeRunRef.current += 1
    setJob(null); setBusy(''); setRunKind(''); setError('')
    setVersionId(v)
  }

  async function createBranch() {
    if (!versionId) return
    setBusyBranch(true)
    try {
      const ops: Record<string, unknown>[] = []
      if (uplift.trim() !== '') ops.push({ op: 'set_demand_uplift', pct: Number(uplift) })
      if (budget.trim() !== '') ops.push({ op: 'set_budget_limit', amount: Number(budget) })
      if (inboundId && Number(delayDays) > 0) ops.push({ op: 'delay_inbound_days', id: inboundId, days: Number(delayDays) })
      if (openPoId && Number(delayDays) > 0) ops.push({ op: 'delay_open_po_days', line_id: openPoId, days: Number(delayDays) })
      const r = await post<{ version: Version }>(`/api/v2/workspaces/${id}/versions`, { parent_id: versionId, label: branchLabel.trim() || '未命名分支', note: '由工作台创建，可撤销', ops })
      toast.success(`已创建分支 ${r.version.label}：${r.version.change_summary || '无字段变化'}`)
      setBranchLabel(''); setUplift(''); setBudget(''); setDelayDays('2')
      await loadWorkspace(r.version.id); setVersionId(r.version.id)
    } catch (e) { toast.error(e) } finally { setBusyBranch(false) }
  }
  async function discardCurrent() {
    if (!v) return
    if (!window.confirm(`撤销未发布分支「${v.label}」？旧版本数据仍只读保留。`)) return
    try { await post(`/api/v2/versions/${v.id}/discard`); toast.success('已撤销当前分支（仍有子分支时会被拒绝）'); await loadWorkspace(); } catch (e) { toast.error(e) }
  }
  async function replayCurrent() {
    if (!v) return
    try { const r = await post<{ version: Version }>(`/api/v2/versions/${v.id}/replay`); toast.success('已生成不可变的重放副本'); await loadWorkspace(r.version.id); setVersionId(r.version.id) } catch (e) { toast.error(e) }
  }

  if (error && !detail) return <div className="page"><Link to="/" className="link-btn"><ArrowLeft size={14} /> 返回</Link><div className="inline-error">{error}</div></div>
  if (!detail) return <div className="page"><LoadingBlock label="正在读取工作区与版本…" /></div>
  const allCapabilities = [...(vd?.capabilities || detail.workspace.capabilities || [])]
  const latestJobs = detail.jobs || []

  return (
    <div className="page lab-workspace">
      <PageIntro eyebrow={`决策实验室 · ${detail.workspace.template === 'blank' ? '我的数据' : detail.workspace.template === 'demo_sales' ? '销售示例' : '工厂示例'}`} title={detail.workspace.name}
        description="左侧选择不可变版本并构造假设分支；右侧用真实 Go 任务运行预测、补货、净需求与 SimPy 仿真。任何分支/仿真都不会修改 V1 执行账或正式库存。"
        actions={<Link to="/" className="link-btn"><ArrowLeft size={14} /> 决策工作台</Link>} />
      {error && <div className="inline-error">{error}</div>}
      <div className="lab-workspace-grid">
        <div className="lab-side-stack">
          <Card className="panel">
            <SectionHead title="数据版本" description={`head：${detail.workspace.head_version_id || '—'}`} />
            <Field label="当前查看版本"><Select aria-label="选择数据版本" value={versionId} onChange={(e) => changeVersion(e.target.value)}>{detail.versions.map((x) => <option key={x.id} value={x.id}>{x.label} · {x.id.slice(-8)}{x.is_head ? ' · head' : ''}{x.status === 'archived' ? ' · 已归档' : ''}</option>)}</Select></Field>
            {v && <div className="lab-version-meta"><div><Badge tone={v.status === 'active' ? 'success' : 'neutral'}>{v.kind}</Badge>{v.is_head && <Badge tone="info">当前 head</Badge>} <span className="mono">{v.id}</span></div><p>{v.change_summary || '初始版本 / 无字段变更说明'}</p><small>父版本 {v.parent_id || '—'} · 创建人 {v.created_by} · {v.created_at}</small><div className="lab-version-actions">{v.parent_id && <Button size="sm" variant="danger" icon={<Undo2 size={13} />} onClick={() => void discardCurrent()}>撤销未发布分支</Button>}<Button size="sm" icon={<GitBranch size={13} />} onClick={() => void replayCurrent()}>生成重放副本</Button></div></div>}
          </Card>
          <Card className="panel">
            <SectionHead title="能力与缺口" description="资料不足时只显示原因，不强行给“精排”数字。" />
            {allCapabilities.map((c) => <div key={c.key} className="lab-cap-row"><div><Badge tone={c.ready ? 'success' : c.can_run ? 'warn' : 'neutral'}>{c.ready ? '可精算' : c.can_run ? '可降级计算' : '缺资料'}</Badge><strong>{c.label}</strong></div>{c.missing && c.missing.length > 0 && <div className="lab-cap-missing">缺：{c.missing.join(' · ')}</div>}{c.reason && <p>{c.reason}</p>}</div>)}
            {(!allCapabilities || allCapabilities.length === 0) && <p className="muted-line">还没有数据。请从「导入我的数据」开始或让示例导入。</p>}
            <div className="lab-count-grid">{Object.entries(counts).map(([k, n]) => <div key={k}><span>{k}</span><strong>{n}</strong></div>)}</div>
          </Card>
          <Card className="panel">
            <SectionHead title="从当前版本建分支" description="更改只预览为独立版本；不发布、可撤销。只改显式填写的字段。" />
            <Field label="分支标题"><Input placeholder="例如：需求+30% · IC晚2天 · 预算100" value={branchLabel} onChange={(e) => setBranchLabel(e.target.value)} /></Field>
            <div className="lab-form-grid compact">
              <Field label="需求增幅 %"><Input aria-label="需求增幅" type="number" placeholder="30" value={uplift} onChange={(e) => setUplift(e.target.value)} /></Field>
              <Field label="采购预算上限"><Input aria-label="采购预算" type="number" placeholder="100" value={budget} onChange={(e) => setBudget(e.target.value)} /></Field>
            </div>
            {inboundRows.length > 0 && <div className="lab-form-grid compact"><Field label="在途单"><Select aria-label="选择在途单" value={inboundId} onChange={(e) => setInboundId(e.target.value)}>{inboundRows.map((x: any) => <option key={x.id} value={x.id}>{x.id} · {x.sku} × {x.qty_open} · {x.promised_date}</option>)}</Select></Field><Field label="延期天数"><Input type="number" value={delayDays} onChange={(e) => setDelayDays(e.target.value)} /></Field></div>}
            {openPoRows.length > 0 && <div className="lab-form-grid compact"><Field label="制造采购行"><Select aria-label="选择采购行" value={openPoId} onChange={(e) => setOpenPoId(e.target.value)}>{openPoRows.map((x: any) => <option key={x.line_id} value={x.line_id}>{x.line_id} · {x.item_id} × {x.qty - x.received_qty} · {x.promised_at}</option>)}</Select></Field><Field label="延期天数"><Input type="number" value={delayDays} onChange={(e) => setDelayDays(e.target.value)} /></Field></div>}
            <div className="lab-form-actions"><Button variant="primary" icon={<GitBranch size={14} />} loading={busyBranch} onClick={() => void createBranch()}>创建分支（不修改当前版本）</Button></div>
            <p className="muted-line">提示：输入需求增幅、预算与延期后点创建；也可只改一个字段。创建会留下 change summary。</p>
          </Card>
          <Card className="panel">
            <SectionHead title="最近任务" description="真实任务状态（排队/运行/成功/失败/取消）。" />
            <div className="lab-job-list">{latestJobs.slice(0, 6).map((j) => <div key={j.id} className="lab-job-row"><span className={`lab-job-dot state-${j.state}`} /><div><strong>{j.kind}</strong><small>{j.id.slice(-10)} · {j.state}</small></div></div>)}</div>
            {latestJobs.length === 0 && <p className="muted-line">尚未运行。</p>}
          </Card>
        </div>
        <div className="lab-main-stack">
          <Card className="panel lab-runner-card">
            <SectionHead title="计算与仿真" description={vd ? `当前版本：${vd.version.label} · ${vd.version.content_hash.slice(0, 12)} · ${vd.version.domain}` : '请选择版本'} actions={<Button size="sm" icon={<RefreshCw size={13} />} onClick={() => void loadWorkspace(versionId)}>刷新</Button>} />
            {!vd && <LoadingBlock label="读取版本数据…" />}
            {vd && <>
              <div className="lab-assump-strip"><span>as_of <strong>{vd.data.as_of_date || '—'}</strong></span><span>时区 <strong>{vd.data.timezone}</strong></span><span>需求增幅 <strong>{vd.data.assumptions?.demand_uplift_pct || 0}%</strong></span><span>预算 <strong>{vd.data.assumptions?.budget_limit ?? '未设'}</strong></span><span>共享备料 <strong>{vd.data.assumptions?.shared_material_ready_at || '—'}</strong></span></div>
              {salesReady && <div className="lab-runbar"><Button variant="primary" icon={<Play size={14} />} loading={busy === 'run' && runKind === 'replenish'} onClick={() => void run('replenish')}>补货计算</Button><Button loading={busy === 'run' && runKind === 'forecast'} onClick={() => void run('forecast')}>预测明细</Button><Field label="到货政策"><Select aria-label="到货政策" value={arrivalPolicy} onChange={(e) => setArrivalPolicy(e.target.value)}><option value="version">不新增采购（仅现有在途）</option><option value="budget_order">按预算新增采购</option></Select></Field><Button loading={busy === 'run' && runKind === 'simulate_sales'} onClick={() => void run('simulate_sales')}>SimPy 逐日仿真</Button><Button loading={busy === 'run' && runKind === 'risk_sales'} onClick={() => void run('risk_sales')}>风险（100 配对样本）</Button></div>}
              {!salesReady && salesCap?.can_run && <InlineNotice tone="warn" title="销售补货还差资料">{salesCap.reason || '补齐库存与采购提前期。'}</InlineNotice>}
              {mfgReady && <div className="lab-runbar"><Button variant="primary" icon={<FlaskConical size={14} />} loading={busy === 'run' && runKind === 'manufacturing_plan'} onClick={() => void run('manufacturing_plan')}>物料净需求（BOM 展开）</Button><Button icon={<Play size={14} />} loading={busy === 'run' && runKind === 'simulate_manufacturing'} onClick={() => void run('simulate_manufacturing')}>有限产能求解 + SimPy 推演</Button><Button icon={<Play size={14} />} loading={busy === 'run' && runKind === 'compare_manufacturing'} onClick={() => void run('compare_manufacturing')}>方案对比：基准 / 延迟 / 催料 / 加班</Button><Field label="延迟采购行"><Select aria-label="制造延迟采购行" value={mfgDelayLine} onChange={(e) => setMfgDelayLine(e.target.value)}>{openPoRows.map((x: any) => <option key={x.line_id} value={x.line_id}>{x.line_id} · {x.item_id} × {Math.max(0, (x.qty || 0) - (x.received_qty || 0))}</option>)}</Select></Field><Field label="延迟天数"><Input aria-label="制造延迟天数" type="number" min={0} max={30} value={mfgDelayDays} onChange={(e) => setMfgDelayDays(e.target.value)} /></Field><Field label="加班分钟/工作日"><Input aria-label="加班分钟" type="number" min={0} max={480} value={mfgOvertime} onChange={(e) => setMfgOvertime(e.target.value)} /></Field></div>}
              {!mfgReady && mfgCap && <InlineNotice tone="info" title="制造精细排程尚未解锁">{mfgCap.reason || '补充工艺、班次、机器后可用；当前可先做需求/物料分析。'}</InlineNotice>}
              {!salesReady && !mfgCap?.can_run && <InlineNotice tone="info" title="从导入开始">上传销售历史/库存/在途或制造订单/BOM，系统会按资料解锁能力；可上传 Markdown 制度文件。</InlineNotice>}
              {busy === 'run' && <p className="muted-line"><Play size={13} /> 任务已提交，正在通过 Go 任务账轮询（预测/补货异步；风险 100 样本可能几秒）。可刷新页面恢复结果。</p>}
            </>}
          </Card>
          {job && <JobResult job={job} onCancelFailed={() => void 0} />}
          {v && <details className="lab-data-details"><summary>查看当前版本数据摘要（不把内部表当主界面）</summary><pre>{JSON.stringify({ counts: v.counts, changes: v.changes, note: v.note }, null, 2)}</pre></details>}
        </div>
      </div>
    </div>
  )
}

function JobResult({ job, onCancelFailed }: { job: Job; onCancelFailed: () => void }) {
  const r = job.result
  if (job.state !== 'succeeded') return <Card className="panel"><SectionHead title={`任务 ${job.kind}`} /><InlineNotice tone="warn" title={job.state}>{job.error_code} {job.error_message} <span className="mono">job {job.id}</span></InlineNotice><Button size="sm" onClick={onCancelFailed}>关闭提示</Button></Card>
  const base = (<Card className="panel lab-result-card"><div className="lab-result-head"><div><Badge tone="success">已完成</Badge><strong>{job.kind}</strong><span className="mono">{job.id.slice(-12)} · attempt {job.attempt}</span></div><div className="lab-form-actions"><Button size="sm" icon={<Download size={13} />} onClick={() => jsonDownload(`linepilot-${job.kind}-${job.id}.json`, { job_id: job.id, kind: job.kind, params: job.params, result: r })}>导出结果 JSON</Button>{job.kind === 'compare_manufacturing' && <Button size="sm" icon={<Download size={13} />} onClick={() => downloadText(`linepilot-compare-${job.id}.md`, mfgCompareMarkdown(job.id, r))}>导出 Markdown 报告</Button>}</div></div>
    <p className="lab-result-note">以下数字来自 Go/Python 引擎结果。计划值不是实际值；仿真不是实际发生。</p>
    {job.kind === 'replenish' && <ReplenishView r={r} />}
    {job.kind === 'forecast' && <ForecastView r={r} />}
    {job.kind === 'simulate_sales' && <SalesSimView r={r} />}
    {job.kind === 'risk_sales' && <RiskView r={r} />}
    {job.kind === 'manufacturing_plan' && <MaterialPlanView r={r} />}
    {job.kind === 'simulate_manufacturing' && <MfgSimView r={r} />}
    {job.kind === 'compare_manufacturing' && <MfgCompareView r={r} />}
    {!['replenish','forecast','simulate_sales','risk_sales','manufacturing_plan','simulate_manufacturing','compare_manufacturing'].includes(job.kind) && <pre className="lab-json-pre">{JSON.stringify(r, null, 2)}</pre>}
  </Card>)
  return base
}

function ForecastView({ r }: { r: any }) {
  return <div><p><strong>{r.method}</strong> · horizon {r.horizon_days} 天 · 窗口 {r.window} · {r.method_note}</p><div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>门店</th><th>SKU</th><th>均值/天</th><th>未舍入总量</th><th>取整需求</th><th>历史售罄</th><th>说明</th></tr></thead><tbody>{(r.series || []).map((s: any, i: number) => <tr key={i}><td>{s.store_id}</td><td className="mono">{s.sku}</td><td>{fmt(s.average_daily, 4)}</td><td>{fmt(s.total_raw, 4)}</td><td><strong>{s.total_rounded}</strong></td><td>{s.history_soldout_days}</td><td>{s.warnings?.join('；') || '—'}</td></tr>)}</tbody></table></div></div>
}
function ReplenishView({ r }: { r: any }) {
  return <div><p>{r.method_note}</p>{r.budget_scope ? <div className="lab-warn">预算范围：{r.budget_scope_note} 总预算 {fmt(r.budget_limit)}，已分配 {fmt(r.budget_spent)}，剩余 {fmt(r.budget_remaining)}；分配顺序 {r.budget_allocation_order}。不是每行独立预算。</div> : null}<div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>门店 / SKU</th><th>需求(取整)</th><th>＋安全</th><th>−可用</th><th>−按期在途</th><th>净需求</th><th>整箱</th><th>建议量</th><th>采购额</th></tr></thead><tbody>{(r.rows || []).map((x: any, i: number) => <tr key={i}><td>{x.store_id} / <span className="mono">{x.sku}</span></td><td>{x.forecast_rounded}</td><td>{x.safety_stock}</td><td>{x.available}</td><td>{x.inbound_on_time}{x.inbound_late ? <small className="lab-late"> 晚 {x.inbound_late}</small> : null}</td><td><strong>{x.net_need}</strong></td><td>{x.pack_multiple}</td><td><strong>{x.suggested_units}</strong></td><td>{fmt(x.purchase_cost)}</td></tr>)}</tbody></table></div>
    {(r.rows || []).map((x: any, i: number) => <div key={i} className="lab-formula"><code>{x.sku}</code> {x.formula}{x.budget_limited ? <>；<strong>总预算内可买 {x.budget_applied_units}，未满足目标 {x.budget_shortfall} 件（计划口径，不是实际缺货）</strong></> : null}{x.budget_status === 'cost_unknown' ? <div className="lab-warn">{x.budget_note}</div> : null}{x.warnings?.length ? <div className="lab-warn">{x.warnings.join('；')}</div> : null}</div>)}
    <p className="lab-result-note">{r.important_note}</p></div>
}
function SalesSimView({ r }: { r: any }) {
  return <div><p><Badge tone="info">{r.engine} {r.simpy_version}</Badge> 到货政策 <strong>{r.arrival_policy === 'budget_order' ? '按预算新增采购' : '不新增采购（仅现有在途）'}</strong> · 未满足处理 <strong>{r.lost_sales_policy ? '流失销售' : '积压补发（累计满足含补发）'}</strong> · 事件顺序：{r.event_order} · days {r.days} · 总需求 {r.totals.demand} → 累计满足 {r.totals.fulfilled} → 流失 {r.totals.lost_sales}，积压 {r.totals.backlog ?? 0}，期末库存 {r.totals.ending_inventory}。</p>{(r.series || []).map((s: any, si: number) => <div key={si}><h3>{s.sku} · {s.store_id} <small>初始可用 {s.initial_available} · 累计缺货 {s.lost_sales_total}</small></h3><div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>日期</th><th>期初</th><th>到货</th><th>需求</th><th>满足</th><th>流失销售</th><th>日末</th></tr></thead><tbody>{s.daily.map((d: any) => <tr key={d.day_index}><td>{d.date}</td><td>{d.opening}</td><td>{d.arrival}</td><td>{d.demand}</td><td>{d.fulfilled}</td><td>{d.lost_sales ? <strong>{d.lost_sales}</strong> : 0}</td><td><strong>{d.ending_inventory}</strong></td></tr>)}</tbody></table></div></div>)}</div>
}
function RiskView({ r }: { r: any }) {
  return <div><p><Badge tone="info">{r.engine} {r.simpy_version}</Badge> 到货政策 <strong>{r.arrival_policy === 'budget_order' ? '按预算新增采购' : '不新增采购（仅现有在途）'}</strong> · 配对样本 {r.samples} · 种子 {r.seed} · 商品数 {r.series_count ?? 1} · 缺货概率分母 valid_samples · demand CV {r.demand_cv} · 延期概率 {r.delay_prob} · {r.demand_distribution}</p><div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>策略</th><th>有效样本</th><th>缺货概率</th><th>期望缺货</th><th>P50 缺货</th><th>P90 缺货</th><th>期望总成本</th><th>P90 总成本</th></tr></thead><tbody>{(r.strategies || []).map((s: any) => <tr key={s.id}><td><strong>{s.label}</strong><small> {s.id}</small></td><td>{s.valid_samples}</td><td>{s.prob_stockout === null ? '—' : (s.prob_stockout * 100).toFixed(1) + '%'}</td><td>{fmt(s.expected_lost_sales)}</td><td>{fmt(s.p50_lost_sales)}</td><td>{fmt(s.p90_lost_sales)}</td><td>{fmt(s.expected_total_cost)}</td><td>{fmt(s.p90_total_cost)}</td></tr>)}</tbody></table></div><p className="lab-result-note">{r.note}</p></div>
}
function MaterialPlanView({ r }: { r: any }) {
  return <div><p>共享备料时点 <strong>{r.need_at}</strong>（{r.need_at_source}） · {r.note}</p><div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>物料</th><th>类型</th><th>毛需求</th><th>现有</th><th>+安全</th><th>−按期供给</th><th>净需求</th><th>动作</th><th>晚到供给</th></tr></thead><tbody>{(r.rows || []).map((x: any) => <tr key={x.item_id}><td className="mono"><strong>{x.item_id}</strong></td><td>{x.kind === 'make' ? '自制' : '外购'}</td><td>{x.gross_req}</td><td>{x.on_hand}</td><td>{x.safety_stock}</td><td>{x.on_time_supply}</td><td><strong>{x.net_need}</strong></td><td>{x.kind === 'make' ? `计划制造 ${x.planned_make || 0}` : `建议采购 ${x.suggested_buy || 0}`}</td><td>{x.late_supply || 0}{x.late_pos && x.late_pos.length ? ' · ' + x.late_pos.join(', ') : ''}</td></tr>)}</tbody></table></div>{r.warnings?.length ? <div className="lab-warn">{r.warnings.join('；')}</div> : null}</div>
}

function MfgSimView({ r }: { r: any }) {
  const ex = r.order_executability || 'none'
  return <div>
    <p><Badge tone={r.solver_feasible === false ? 'danger' : 'success'}>求解{r.solver_feasible === false ? '不可行/超时' : '可行'}</Badge> · <Badge tone={ex === 'all' ? 'success' : 'warn'}>订单{ex === 'all' ? '全部可执行' : ex === 'partial' ? '部分可执行' : '均不可执行'}</Badge> · {r.label || '有限产能仿真'} · horizon {r.horizon_min} 分钟 · 求解 {r.solver_wall_time_sec ?? '—'}s · 加班 {r.overtime_minutes || 0} 分钟/工作日</p>
    <div className="lab-warn">CP-SAT 有限产能求解 + SimPy 确定性执行回放；图可达只作候选，不是这里的排程结果。solver_feasible 只表示求解器找到计划；order_executability 才表示每一单有没有排上（晚交≠不可排）。</div>
    {(r.blocked_orders_count || 0) > 0 && <p className="lab-warn">受阻订单无任务：{r.blocked_reason_summary || '见 blocked_orders'}</p>}
    <div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>订单</th><th>状态</th><th>交期</th><th>完工时间</th><th>完工分钟</th><th>延期末完工</th><th>模拟延期分钟</th><th>阻断原因</th></tr></thead><tbody>{(r.orders || []).map((o: any) => <tr key={o.order_id}><td><strong>{o.order_id}</strong></td><td><Badge tone={o.status === 'scheduled' ? 'success' : o.status === 'blocked_material' ? 'danger' : 'neutral'}>{o.status}</Badge></td><td>{o.due_at_local || o.due_min}</td><td>{o.completion_at || '—'}</td><td>{fmt(o.completion_min)}</td><td>{fmt(o.tardiness_min)}</td><td><strong>{fmt(o.simulated_tardiness_min)}</strong></td><td>{(o.shortages || []).map((x: any) => `${x.item_id} 缺 ${x.qty_short}`).join('；')}{(o.blocked_reasons || []).join('；') || '—'}</td></tr>)}</tbody></table></div>
    {(r.blocked_orders || []).length > 0 && <p className="lab-warn">缺料/未就绪订单不排任务：{JSON.stringify(r.blocked_orders)}</p>}
    <details><summary>任务级 CP-SAT 计划与 SimPy 回放（{(r.tasks || []).length} 项；{(r.execution_simulation?.events || []).length} 个事件）</summary>
      <div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>任务</th><th>订单</th><th>工序</th><th>设备</th><th>开始</th><th>结束</th><th>时长</th><th>ready_min</th></tr></thead><tbody>{(r.tasks || []).map((t: any) => <tr key={t.task_id}><td className="mono">{t.task_id}</td><td>{t.order_id}</td><td>{t.item_id} / {t.seq} {t.name}</td><td>{t.machine_id}</td><td>{t.start_min}</td><td>{t.end_min}</td><td>{t.duration_min}</td><td>{t.ready_min}</td></tr>)}</tbody></table></div>
    </details>
    <p className="lab-result-note">成本假设：{JSON.stringify(r.cost_model?.assumptions || {})}；成本可比 {r.cost_model?.comparable ? '是' : '否（受阻订单存在，估计成本不显示）'}；估计成本 {fmt(r.cost_model?.estimated_cost)}，加权延期分钟 {fmt(r.cost_model?.tardiness_weighted_min)}，加班使用 {fmt(r.cost_model?.overtime_used_min)} 分钟（按与新增加班窗口的重叠分钟计费）。</p>
  </div>
}
function MfgCompareView({ r }: { r: any }) {
  const sc = r.scenarios || {}
  const comp = r.comparison || {}
  const os = r.order_summary || {}
  const exLabel = r.order_executability === 'all' ? '订单全部可执行' : r.order_executability === 'partial' ? '部分订单可执行' : '订单均不可执行'
  return <div>
    <p><Badge tone={r.solver_feasible ? 'success' : 'danger'}>求解{r.solver_feasible ? '可行' : '不可行/超时'}</Badge> · <Badge tone={r.order_executability === 'all' ? 'success' : 'warn'}>{exLabel}</Badge> · <Badge tone={r.cost_comparable ? 'success' : 'warn'}>成本{r.cost_comparable ? '可比' : '不可比较'}</Badge> · {r.engine} {r.engine_version} · 延迟采购行 {r.selected_delay_line_id || '—'} · 加班 {r.overtime_minutes_per_working_day || 0} 分钟/工作日</p>
    <div className="lab-warn" data-testid="order-summary"><strong>汇总：</strong>{os.text || '—'}</div>
    <p className="lab-result-note">{r.note}</p>
    <div className="lab-warn">成本假设（仅合成比较，不是财务承诺）：{JSON.stringify(r.cost_assumptions || {})}</div>
    <div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>情景</th><th>求解可行</th><th>订单可执行</th><th>已排/受阻</th><th>晚交</th><th>成本可比</th><th>受阻原因</th></tr></thead><tbody>{Object.entries(os.scenarios || {}).map(([k, x]: [string, any]) => <tr key={k}><td>{x.label}</td><td>{x.solver_feasible ? '是' : '否'}</td><td>{x.order_executability === 'all' ? '全部订单可执行' : x.order_executability === 'partial' ? '部分订单可执行' : '均不可执行'}</td><td>{x.scheduled_orders}/{x.blocked_orders_count}</td><td>{(x.late_orders || []).join('、') || '无'}</td><td>{x.cost_comparable ? '是' : '否（不可比较）'}</td><td>{x.blocked_reason_summary || '—'}</td></tr>)}</tbody></table></div>
    <div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>订单</th><th>基准完工</th><th>延迟完工</th><th>催料完工</th><th>加班完工</th><th>基准延期</th><th>延迟延期</th><th>催料延期</th><th>加班延期</th><th>延迟变化</th><th>催料改善</th></tr></thead><tbody>{(comp.orders || []).map((o: any) => <tr key={o.order_id}><td><strong>{o.order_id}</strong></td><td>{fmt(o.baseline_completion_min)}</td><td>{fmt(o.delayed_completion_min)}</td><td>{fmt(o.expedite_completion_min)}</td><td>{fmt(o.overtime_completion_min)}</td><td>{fmt(o.baseline_tardiness_min)}</td><td>{fmt(o.delayed_tardiness_min)}</td><td>{fmt(o.expedite_tardiness_min)}</td><td>{fmt(o.overtime_tardiness_min)}</td><td>{fmt(o.completion_delay_min)}</td><td>{fmt(o.improvement_vs_delayed_min)}</td></tr>)}</tbody></table></div>
    <div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>情景</th><th>成本可比</th><th>估计成本</th><th>加权延期分钟</th><th>总延期分钟</th><th>加班分钟</th><th>加班成本</th><th>加急成本</th></tr></thead><tbody>{Object.entries(sc).map(([k, x]: [string, any]) => <tr key={k}><td>{x.label}</td><td>{x.cost_model?.comparable ? '是' : '否（不可比较）'}</td><td>{fmt(x.cost_model?.estimated_cost)}</td><td>{fmt(x.cost_model?.tardiness_weighted_min)}</td><td>{fmt(x.cost_model?.total_tardiness_min)}</td><td>{fmt(x.cost_model?.overtime_used_min)}</td><td>{fmt(x.cost_model?.overtime_cost)}</td><td>{fmt(x.cost_model?.expedite_cost)}</td></tr>)}</tbody></table></div>
    <div className="lab-formula"><strong>图候选与排程结论分开：</strong>图可达（仅候选） {(r.graph_candidates?.order_ids || []).join('、') || '—'}；图中的候选不是实际晚交。求解可行 ≠ 订单可执行；晚交但已排的订单不算不可排。</div>
    <details><summary>各情景订单明细、受阻原因与成本可比性</summary>{Object.entries(sc).map(([k, x]: [string, any]) => <div key={k}><h3>{x.label} · 求解{x.solver_feasible ? '可行' : '不可行'} · {x.order_executability === 'all' ? '订单全部可执行' : x.order_executability === 'partial' ? '部分订单可执行' : '订单均不可执行'} · 成本{x.cost_model?.comparable ? '可比' : '不可比较'}</h3>{x.blocked_reason_summary && <p className="lab-warn">受阻原因：{x.blocked_reason_summary}</p>}<div className="table-wrap"><table className="data-table lab-table"><thead><tr><th>订单</th><th>状态</th><th>完工分钟</th><th>延期分钟</th><th>模拟延期</th><th>缺料/原因</th></tr></thead><tbody>{(x.orders || []).map((o: any) => <tr key={o.order_id}><td>{o.order_id}</td><td>{o.status}</td><td>{fmt(o.completion_min)}</td><td>{fmt(o.tardiness_min)}</td><td>{fmt(o.simulated_tardiness_min)}</td><td>{(o.shortages || []).map((s: any) => `${s.item_id}缺${s.qty_short}`).join('；')}{(o.blocked_reasons || []).join('；') || '—'}</td></tr>)}</tbody></table></div></div>)}</details>
  </div>
}
