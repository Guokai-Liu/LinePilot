import { useEffect, useMemo, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  AlertTriangle, ArrowRight, Barcode, Check, CheckCircle2, ChevronRight, CirclePause, CirclePlay, ClipboardCheck,
  Clock3, Factory, Info, ListRestart, PackageCheck, Pause, Play, RefreshCw, ScanLine, Send, Undo2, Warehouse, X,
} from 'lucide-react'
import { api, errorText, idemKey, post } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { fmtDateTime, fmtNum, fmtRelative, opStatusLabel, woStatusLabel } from '../format'
import type { InventoryOverview, ReworkRecord, SnapshotTask, WorkOrder, WorkOrderOperationView } from '../types'
import { Badge, Button, Card, EmptyBlock, ErrorBlock, Field, InlineNotice, Input, LoadingBlock, Modal, SectionHead, Select, Textarea } from '../ui'

const FLOW = ['released', 'in_progress', 'paused', 'awaiting_qc', 'rework', 'awaiting_receipt', 'closed']

function statusTone(status: string): 'neutral' | 'info' | 'success' | 'warn' | 'danger' {
  switch (status) {
    case 'released': case 'planned': return 'info'
    case 'in_progress': return 'warn'
    case 'paused': return 'warn'
    case 'awaiting_qc': case 'rework': return 'danger'
    case 'awaiting_receipt': return 'success'
    case 'closed': return 'success'
    default: return 'neutral'
  }
}

function opTone(status: string): 'neutral' | 'info' | 'success' | 'warn' | 'danger' {
  return status === 'done' ? 'success' : status === 'in_progress' ? 'warn' : status === 'paused' ? 'warn' : 'neutral'
}

export default function ExecutionPage() {
  const { bootstrap, refresh, can, toast } = useApp()
  const tz = bootstrap!.state.timezone
  const [params, setParams] = useSearchParams()
  const { data: wos, loading, error, reload } = useLoad<WorkOrder[]>(() => api('/api/work-orders'), [])
  const { data: inventory, reload: reloadInv } = useLoad<InventoryOverview>(() => api('/api/inventory'), [])
  const [search, setSearch] = useState('')
  const [reportOp, setReportOp] = useState<WorkOrderOperationView | null>(null)
  const [reportGood, setReportGood] = useState('')
  const [reportScrap, setReportScrap] = useState('0')
  const [reportNote, setReportNote] = useState('')
  const [reportKey, setReportKey] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const [lastError, setLastError] = useState<string | null>(null)
  const [lastReceipt, setLastReceipt] = useState<string | null>(null)
  const [hideClosed, setHideClosed] = useState(true)

  const allWos = wos || []
  const selectedParam = params.get('wo') || ''
  const activeWos = allWos.filter((w) => !hideClosed || !['closed', 'cancelled'].includes(w.status))
  const visibleWos = activeWos.filter((w) => {
    const q = search.trim().toLowerCase()
    if (!q) return true
    return w.id.toLowerCase().includes(q) || w.order_id.toLowerCase().includes(q) || w.item_id.toLowerCase().includes(q) || w.item_name.toLowerCase().includes(q)
  })
  const selected = allWos.find((w) => w.id === selectedParam) || visibleWos[0] || activeWos[0] || allWos[0]
  const selectWO = (id: string) => {
    const next = new URLSearchParams(params)
    next.set('wo', id)
    setParams(next, { replace: true })
    setLastError(null); setLastReceipt(null)
  }
  useEffect(() => {
    if (selectedParam && selected && selected.id !== selectedParam) return
    if (!selectedParam && selected) {
      const next = new URLSearchParams(params)
      next.set('wo', selected.id)
      setParams(next, { replace: true })
    }
  }, [selectedParam, selected?.id])

  const call = async (label: string, path: string, body?: unknown, headers?: Record<string, string>): Promise<unknown> => {
    setBusy(label); setLastError(null)
    try {
      const res = await post<unknown>(path, body, headers)
      await Promise.all([refresh(), reloadInv()].filter(Boolean))
      return res
    } catch (e) {
      setLastError(errorText(e)); toast.error(e)
      throw e
    } finally { setBusy(null) }
  }

  const start = async (w: WorkOrder, op: WorkOrderOperationView) => {
    try {
      await call('start', `/api/work-orders/${w.id}/operations/${op.seq}/start`, {})
      toast.success(`已开工 ${w.id} · 工序 ${op.seq} ${op.name}；实际开工时刻写入流水`)
      setLastReceipt(`开工回执：${w.id} / 工序 ${op.seq} · ${op.name}（${op.planned_machine_id || '计划设备'}）`)
    } catch { /* shown */ }
  }
  const pause = async (w: WorkOrder, op: WorkOrderOperationView) => {
    try { await call('pause', `/api/work-orders/${w.id}/operations/${op.seq}/pause`, {}); toast.success('已暂停，状态写入工单与工序'); setLastReceipt(`暂停回执：${w.id} / 工序 ${op.seq}`) } catch { /* shown */ }
  }
  const resume = async (w: WorkOrder, op: WorkOrderOperationView) => {
    try { await call('resume', `/api/work-orders/${w.id}/operations/${op.seq}/resume`, {}); toast.success('已续工'); setLastReceipt(`续工回执：${w.id} / 工序 ${op.seq}`) } catch { /* shown */ }
  }
  const reserve = async (w: WorkOrder) => {
    try {
      const res = await call('reserve', `/api/work-orders/${w.id}/reserve`, {}) as { created_qty: number; shortage: { item_name: string; qty: number }[] }
      if (res.created_qty > 0) { toast.success(`已为 ${w.id} 预留 ${res.created_qty} 件；缺口不自动补写`); setLastReceipt(`备料预留回执：${w.id} 新增预留 ${res.created_qty} 件`) }
      if (res.shortage?.length) setLastError(`仍有组件缺口：${res.shortage.map((s) => `${s.item_name} × ${s.qty}`).join('、')}。待检/冻结库存不能用于预留。`)
    } catch { /* shown */ }
  }
  const issue = async (w: WorkOrder) => {
    try {
      const res = await call('issue', `/api/work-orders/${w.id}/issue`, {}) as { issued_qty: number; components: { item_name: string; qty: number }[] }
      toast.success(`已领料 ${res.issued_qty} 件：${res.components.map((c) => `${c.item_name} × ${c.qty}`).join('、')}`)
      setLastReceipt(`领料回执：${w.id} 发出 ${res.issued_qty} 件，库存同步扣减，消耗的批次已记入追溯链`)
    } catch { /* shown */ }
  }
  const receiveFinished = async (w: WorkOrder) => {
    try {
      const res = await call('receive', `/api/work-orders/${w.id}/receive-finished`, {}, { 'Idempotency-Key': idemKey('receive-finished') }) as { qty: number; lot_code: string; receipt_id: string; work_order_status: string }
      toast.success(`完工入库 ${res.qty} 件 → 成品批次 ${res.lot_code}（${res.receipt_id}）；已进入可用库存`)
      setLastReceipt(`完工入库回执：${res.receipt_id} · 批次 ${res.lot_code} · ${res.qty} 件 · 工单 ${woStatusLabel[res.work_order_status] || res.work_order_status}`)
    } catch { /* shown */ }
  }
  const completeRework = async (r: ReworkRecord) => {
    try {
      const res = await call('rework', `/api/rework-records/${r.id}/complete`, {}) as { id: number; kind: string }
      toast.success(`返工完成并创建复检单 #${res.id}；请切换质检员判定`)
      setLastReceipt(`返工完成回执：记录 #${r.id} → 复检检验单 #${res.id}`)
    } catch { /* shown */ }
  }

  const openReport = (op: WorkOrderOperationView, w: WorkOrder) => {
    setReportOp(op); setReportGood(String(Math.max(0, w.qty - op.completed_good))); setReportScrap('0'); setReportNote(''); setReportKey(idemKey('report'))
  }
  const submitReport = async () => {
    if (!selected || !reportOp) return
    const good = Number(reportGood), scrap = Number(reportScrap)
    if (!Number.isInteger(good) || !Number.isInteger(scrap) || good < 0 || scrap < 0 || good + scrap <= 0) { setLastError('报工数量必须为非负整数，且本批合格 + 报废 > 0'); return }
    try {
      const res = await call('report', `/api/work-orders/${selected.id}/operations/${reportOp.seq}/report`, { qty_good: good, qty_scrap: scrap, note: reportNote.trim() }, { 'Idempotency-Key': reportKey }) as { status: string; completed_good: number; work_order_status: string; inspection_id?: number; report_id: number }
      toast.success(res.inspection_id ? `报工完成，工单转入待检，已创建完工检验 #${res.inspection_id}` : `报工回执 ${res.report_id}：合格 ${good} 件${scrap ? `、报废 ${scrap} 件` : ''}`)
      setLastReceipt(`报工回执 #${res.report_id}：${selected.id} / 工序 ${reportOp.seq} · 合格 ${good} 件${scrap ? `，报废 ${scrap} 件` : ''} · 工序 ${opStatusLabel[res.status] || res.status}${res.inspection_id ? ` · 检验 #${res.inspection_id}` : ''}`)
      setReportOp(null)
      await refresh()
    } catch { /* shown */ }
  }

  if (loading && !wos) return <div className="page"><LoadingBlock label="正在读取工位待办与工单物料…" /></div>
  if (error && !wos) return <div className="page"><ErrorBlock message={error} onRetry={() => void reload()} /></div>
  if (!wos) return null

  const reworkRows = (inventory?.rework_records || []).filter((r) => r.work_order_id === selected?.id)
  const woIndex = allWos.findIndex((w) => w.id === selected?.id)
  const doneCount = selected ? selected.operations.filter((o) => o.status === 'done').length : 0
  const allIssued = selected ? selected.materials.every((m) => m.qty_issued >= m.qty_required) : false
  const firstOpenOp = selected?.operations.find((o) => o.status !== 'done')

  return (
    <div className="page execution-page">
      <header className="page-intro">
        <div>
          <div className="eyebrow">MES 现场执行 · 班次待办</div>
          <h1>工位只做下一步，状态由服务端说了算。</h1>
          <p className="page-description">按工单号或条码定位待办；备料、领料、开工、暂停、续工、报工、返修和入库都走真实 API。切换右上角演示身份验证权限边界。</p>
        </div>
        <div className="page-actions">
          <div className="scan-box"><Barcode size={16} /><Input aria-label="工单号或条码" placeholder="输入工单号 / 模拟扫码" value={search} onChange={(e) => setSearch(e.target.value)} /><button className="scan-btn" onClick={() => setSearch(selected?.id || activeWos[0]?.id || '')} title="把当前选中的工单填入搜索框，模拟扫码"><ScanLine size={16} /></button></div>
          <label className="check-label"><input type="checkbox" checked={hideClosed} onChange={(e) => setHideClosed(e.target.checked)} /><span>只看未关闭</span></label>
        </div>
      </header>

      {lastError && <div className="inline-error"><AlertTriangle size={16} /><span>{lastError}</span><button onClick={() => setLastError(null)} aria-label="关闭错误提示"><X size={14} /></button></div>}
      {lastReceipt && <div className="receipt-banner"><CheckCircle2 size={16} /><span>{lastReceipt}</span><button onClick={() => setLastReceipt(null)} aria-label="关闭成功回执"><X size={14} /></button></div>}

      <div className="execution-layout">
        <Card className="panel queue-panel">
          <SectionHead title={`工位队列 · ${visibleWos.length} 张`} description="优先显示执行中、待检、待入库；同一工单按工序顺序。" actions={<Button size="sm" variant="ghost" onClick={() => void reload()} icon={<RefreshCw size={14} />}>刷新</Button>} />
          {visibleWos.length === 0 ? <EmptyBlock title="没有匹配的工单">清除搜索，或到排程页发布计划释放工单。</EmptyBlock> : (
            <div className="wo-queue">
              {visibleWos.map((w) => {
                const done = w.operations.filter((o) => o.status === 'done').length
                return (
                  <button type="button" key={w.id} className={`wo-card ${selected?.id === w.id ? 'selected' : ''}`} onClick={() => selectWO(w.id)}>
                    <div className="wo-card-top"><strong className="mono">{w.id}</strong><Badge tone={statusTone(w.status)}>{woStatusLabel[w.status] || w.status}</Badge></div>
                    <div className="wo-card-item"><span>{w.item_id} · {w.item_name}</span><b>× {w.qty}</b></div>
                    <div className="wo-card-meta"><span>订单 <span className="mono">{w.order_id}</span></span><span>交期 {fmtDateTime(w.due_at, tz)}</span></div>
                    <div className="wo-card-progress"><div className="op-dots">{w.operations.map((o) => <i key={o.id} className={`op-dot op-${o.status}`} title={`${o.seq} ${o.name} · ${opStatusLabel[o.status]}`} />)}</div><span>{done}/{w.operations.length} 工序 · 已入库 {w.received_qty}/{w.qty}</span></div>
                    {w.next_action && <div className="wo-next"><ArrowRight size={13} /> {w.next_action}</div>}
                  </button>
                )
              })}
            </div>
          )}
          <div className="queue-foot"><Info size={14} /><span>工单 {woIndex + 1} / {allWos.length} · 变更由 SSE 推送，断线自动以权威状态重取。</span></div>
        </Card>

        {selected && (
          <div className="execution-detail">
            <Card className="panel wo-detail-head">
              <div className="wo-detail-title">
                <div>
                  <div className="eyebrow">当前工单 · {selected.source === 'mrp' ? 'MRP 建议人工转单' : '手工 / 导入'}</div>
                  <h2><span className="mono">{selected.id}</span> · {selected.item_name} <Badge tone={statusTone(selected.status)}>{woStatusLabel[selected.status] || selected.status}</Badge></h2>
                  <p>订单 <span className="mono">{selected.order_id}</span> · 需求 {selected.qty} 件 · 交期 {fmtDateTime(selected.due_at, tz)} · BOM {selected.bom_revision} / 工艺 {selected.routing_revision}</p>
                </div>
                <div className="wo-flow">
                  {['released', 'in_progress', 'awaiting_qc', 'awaiting_receipt', 'closed'].map((s, i) => <span key={s} className={`flow-step ${FLOW.indexOf(s) <= FLOW.indexOf(selected.status) ? 'passed' : ''}`}><i>{i + 1}</i>{woStatusLabel[s]}</span>)}
                </div>
              </div>
              <div className="wo-progress-line"><div className="wide-progress"><i style={{ width: `${selected.qty ? Math.min(100, selected.qualified_qty / selected.qty * 100) : 0}%` }} /></div><span>首检合格 {selected.qualified_qty} / 已入库 {selected.received_qty} / 工单 {selected.qty}</span></div>
              {selected.status === 'planned' && <InlineNotice tone="warn">工单尚未释放到执行：先在排程页发布一版计划，或由计划员释放。当前不可开工。</InlineNotice>}
            </Card>

            <Card className="panel materials-exec-panel">
              <SectionHead title="物料准备" description="先备料预留（占用 ATP，不改账面），再领料（扣可用库存，记批次）；待检、冻结库存不能领。"
                actions={<><Button size="sm" variant="secondary" loading={busy === 'reserve'} onClick={() => void reserve(selected)} disabled={!can('wo:reserve')} title={!can('wo:reserve') ? '当前身份（仓管员）才能备料' : '按 FIFO 从可用非冻结库存预留'}>备料预留</Button><Button size="sm" variant="primary" loading={busy === 'issue'} onClick={() => void issue(selected)} disabled={!can('wo:issue') || selected.materials.every((m) => m.qty_issued >= m.qty_required)} title={!can('wo:issue') ? '当前身份（仓管员）才能领料' : '把有效预留转为实际发料'}>领料</Button></>} />
              {selected.materials.length === 0 ? <p className="muted-line">此工单没有组件需求。</p> : (
                <div className="materials-exec-grid">
                  {selected.materials.map((m) => {
                    const covered = Math.min(100, m.qty_required ? (m.qty_issued + m.qty_reserved) / m.qty_required * 100 : 100)
                    return <div className="material-exec-row" key={m.item_id}>
                      <div className="material-exec-name"><strong>{m.item_id}</strong><span>{m.item_name}</span></div>
                      <div className="material-exec-nums"><span>需求 <b>{m.qty_required}</b></span><span>已领 <b>{m.qty_issued}</b></span><span>预留 <b>{m.qty_reserved}</b></span><span className={m.gap > 0 ? 'text-danger' : 'text-success'}>缺口 <b>{m.gap}</b></span></div>
                      <div className="thin-progress"><i style={{ width: `${covered}%` }} /></div>
                    </div>
                  })}
                </div>
              )}
              {selected.materials.some((m) => m.qty_required > 0 && m.qty_issued < m.qty_required) && <div className="exec-attention"><AlertTriangle size={14} /> 仍有组件未完全领料；即便已确认在途或待检，也不能开工。</div>}
            </Card>

            <Card className="panel operations-panel">
              <SectionHead title="工序路线与报工" description="工序只能顺序执行；报工提交重复会按幂等键回执，超报/前序未完工/缺料会明确拒绝。" />
              <div className="operation-list">
                {selected.operations.map((op) => {
                  const isNext = firstOpenOp?.id === op.id
                  const materialReady = allIssued
                  const previousOpen = selected.operations.some((x) => x.seq < op.seq && x.status !== 'done')
                  const startStatusAllowed = selected.status === 'released' || selected.status === 'in_progress'
                  return (
                    <div className={`operation-card op-card-${op.status}`} key={op.id}>
                      <div className="op-number">{op.seq}</div>
                      <div className="op-main">
                        <div className="op-title"><strong>{op.name}</strong><Badge tone={opTone(op.status)}>{opStatusLabel[op.status] || op.status}</Badge>{op.locked && <Badge tone="warn">已锁定</Badge>}</div>
                        <div className="op-meta"><span>{op.work_center_name}</span><span className="mono">{op.planned_machine_id || '未排设备'}</span>{op.planned_start && <span>计划 {fmtDateTime(op.planned_start, tz)} → {fmtDateTime(op.planned_end, tz).split(' ')[1]}</span>}{op.actual_start && <span>实际开始 {fmtDateTime(op.actual_start, tz)}</span>}{op.actual_end && <span>实际结束 {fmtDateTime(op.actual_end, tz)}</span>}</div>
                        <div className="op-qty"><span>合格 <b>{op.completed_good}</b> / {selected.qty}</span><span>剩余 <b>{op.status === 'done' ? 0 : Math.max(0, selected.qty - op.completed_good)}</b></span>{op.scrap_qty > 0 && <span>报废 <b>{op.scrap_qty}</b></span>}</div>
                        <div className="thin-progress"><i style={{ width: `${selected.qty ? Math.min(100, op.completed_good / selected.qty * 100) : 0}%` }} /></div>
                      </div>
                      <div className="op-actions">
                        {op.status === 'pending' && (
                          <Button size="sm" variant="primary" loading={busy === 'start'} onClick={() => void start(selected, op)} disabled={!can('op:start') || !materialReady || previousOpen || !startStatusAllowed} icon={<Play size={14} />} title={!can('op:start') ? '当前身份（操作员）才能开工' : !materialReady ? '组件尚未完全领料' : previousOpen ? '前序工序未完工' : !startStatusAllowed ? '工单尚未释放，或处于暂停/待检状态' : '开始本工序'}>开始</Button>
                        )}
                        {op.status === 'in_progress' && (
                          <>
                            <Button size="sm" variant="secondary" loading={busy === 'pause'} onClick={() => void pause(selected, op)} disabled={!can('op:pause')} icon={<Pause size={14} />}>暂停</Button>
                            <Button size="sm" variant="primary" onClick={() => openReport(op, selected)} disabled={!can('op:report')} icon={<ClipboardCheck size={14} />}>报工</Button>
                          </>
                        )}
                        {op.status === 'paused' && <Button size="sm" variant="primary" loading={busy === 'resume'} onClick={() => void resume(selected, op)} disabled={!can('op:resume')} icon={<CirclePlay size={14} />}>续工</Button>}
                        {op.status === 'done' && <span className="op-done-mark"><Check size={15} /> 完工</span>}
                      </div>
                    </div>
                  )
                })}
              </div>
              <div className="op-foot"><span>已完成 {doneCount}/{selected.operations.length} 工序 · 当前下一道：{firstOpenOp ? `${firstOpenOp.seq} ${firstOpenOp.name}` : '无'}</span><Link to="/quality" className="link-btn">去质量与追溯 <ArrowRight size={14} /></Link></div>
            </Card>

            {(reworkRows.length > 0 || selected.qualified_qty > selected.received_qty || selected.status === 'awaiting_qc') && (
              <Card className="panel output-panel">
                <SectionHead title="完工、返工与入库" description="合格数量可先入成品可用库；返工复检仅补足剩余合格数，不重复算产量，不把首检合格率抬到 100%。" />
                <div className="output-summary">
                  <div><span>工单数量</span><strong>{selected.qty}</strong></div><div><span>首检合格</span><strong>{selected.qualified_qty}</strong></div><div><span>已入库</span><strong>{selected.received_qty}</strong></div><div><span>待入库</span><strong className={selected.qualified_qty - selected.received_qty > 0 ? 'text-warn' : ''}>{Math.max(0, selected.qualified_qty - selected.received_qty)}</strong></div>
                </div>
                {selected.status === 'awaiting_qc' && <InlineNotice tone="warn">最后一道工序已完工，等待质检员做完工检验；目前不能入库。</InlineNotice>}
                {reworkRows.map((r) => (
                  <div className={`rework-row ${r.status}`} key={r.id}><div><strong>返工记录 #{r.id} · {r.qty} 件</strong><small>{r.status === 'open' ? '返工处理中' : `已完成 ${fmtDateTime(r.completed_at, tz)} · 复检单在质量页`}</small></div>{r.status === 'open' && <Button size="sm" variant="primary" loading={busy === 'rework'} onClick={() => void completeRework(r)} disabled={!can('rework:complete')} title={!can('rework:complete') ? '当前身份（操作员）才能完成返修' : '完成返修并创建复检单'}>返修完成并送复检</Button>}</div>
                ))}
                {selected.qualified_qty > selected.received_qty && <div className="output-actions"><Button variant="primary" loading={busy === 'receive'} onClick={() => void receiveFinished(selected)} disabled={!can('wo:receive')} icon={<Warehouse size={15} />} title={!can('wo:receive') ? '当前身份（仓管员）才能完工入库' : '将已检验合格待入库数量登记为成品可用批次'}>登记完工入库 {selected.qualified_qty - selected.received_qty} 件</Button><span>入库生成成品批次并追加追溯链；可先入合格部分，不必等返工全部完成。</span></div>}
              </Card>
            )}
          </div>
        )}
      </div>

      {reportOp && selected && (
        <Modal title="工序报工" subtitle={`${selected.id} / 工序 ${reportOp.seq} ${reportOp.name}`} onClose={() => setReportOp(null)}
          footer={<><Button onClick={() => setReportOp(null)} disabled={busy === 'report'}>取消</Button><Button variant="primary" loading={busy === 'report'} onClick={() => void submitReport()}>提交报工回执</Button></>}>
          <div className="report-qty-grid"><Field label="本批合格数量" hint={`尚未报工剩余 ${selected.qty - reportOp.completed_good} 件；超过会拒绝。`}><Input type="number" min={0} max={selected.qty - reportOp.completed_good} value={reportGood} onChange={(e) => setReportGood(e.target.value)} /></Field><Field label="本批报废数量" hint="报废不会降低工单的目标合格数量，需要补产。"><Input type="number" min={0} value={reportScrap} onChange={(e) => setReportScrap(e.target.value)} /></Field></div>
          <Field label="备注（可选）"><Textarea rows={2} value={reportNote} onChange={(e) => setReportNote(e.target.value)} placeholder="设备 / 批次 / 异常说明…" /></Field>
          <InlineNotice tone="info">同一回执键重试不会重复累加；当末道工序合格数量等于工单数量时，自动生成完工检验待办。</InlineNotice>
        </Modal>
      )}
    </div>
  )
}
