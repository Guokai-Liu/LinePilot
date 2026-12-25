import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  AlertTriangle, ArrowRight, Boxes, CheckCircle2, ChevronRight, ClipboardCheck, Eye, FileCheck2, Info,
  Layers3, Lock, LockOpen, PackageCheck, RotateCcw, Search, Send, ShieldAlert, ShieldCheck, Snowflake, Truck, Unlock,
} from 'lucide-react'
import { api, errorText, idemKey, post } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { fmtDateTime, fmtNum, fmtPct, opStatusLabel, woStatusLabel } from '../format'
import type {
  Inspection, InventoryOverview, Lot, Order, ShipmentView, TraceEdge, TraceNode, TraceResult, WorkOrder,
} from '../types'
import { Badge, Button, Card, Drawer, EmptyBlock, ErrorBlock, Field, InlineNotice, Input, LoadingBlock, Modal, SectionHead, Select, Textarea } from '../ui'

function kindLabel(kind: string) {
  return kind === 'incoming' ? '来料检验' : kind === 'final' ? '完工检验' : kind === 'recheck' ? '返工复检' : kind
}

function lotTotal(lot: Lot) { return lot.available + lot.quarantine + lot.hold + lot.rejected }

export default function QualityPage() {
  const { bootstrap, refresh, can, toast } = useApp()
  const tz = bootstrap!.state.timezone
  const [params, setParams] = useSearchParams()
  const { data: inv, loading, error, reload } = useLoad<InventoryOverview>(() => api('/api/inventory'), [])
  const { data: orders, reload: reloadOrders } = useLoad<Order[]>(() => api('/api/orders'), [])
  const { data: shipments, reload: reloadShipments } = useLoad<ShipmentView[]>(() => api('/api/shipments'), [])
  const [inspection, setInspection] = useState<Inspection | null>(null)
  const [inspParts, setInspParts] = useState({ pass: '0', rework: '0', reject: '0', notes: '', key: '' })
  const [freezeLot, setFreezeLot] = useState<Lot | null>(null)
  const [freezeReason, setFreezeReason] = useState('')
  const [shipOrder, setShipOrder] = useState<Order | null>(null)
  const [shipQty, setShipQty] = useState<Record<number, string>>({})
  const [shipKey, setShipKey] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const [lotFilter, setLotFilter] = useState<'all' | 'frozen' | 'quarantine' | 'finished'>('all')
  const [lotSearch, setLotSearch] = useState('')
  const autoOpened = useRef(false)

  const inspections = inv?.inspections || []
  const lots = inv?.lots || []
  const pending = inspections.filter((i) => i.status === 'pending')
  const completed = inspections.filter((i) => i.status === 'completed')
  const selectedLotParam = params.get('lot')
  const defaultLot = lots.find((l) => String(l.id) === selectedLotParam) || [...lots].sort((a, b) => (a.frozen === b.frozen ? b.id - a.id : a.frozen ? -1 : 1))[0]
  const selectedLotID = defaultLot?.id
  const setLot = (id: number) => {
    const next = new URLSearchParams(params); next.set('lot', String(id)); setParams(next, { replace: true })
  }
  const finalFirst = completed.filter((i) => i.kind === 'final')
  const fpyQty = finalFirst.reduce((n, i) => n + i.qty_inspected, 0)
  const fpyPass = finalFirst.reduce((n, i) => n + i.qty_pass, 0)
  const fpy = fpyQty ? fpyPass * 100 / fpyQty : null
  const openReworks = (inv?.rework_records || []).filter((r) => r.status === 'open')
  const frozenLots = lots.filter((l) => l.frozen)
  const visibleLots = lots.filter((l) => {
    if (lotFilter === 'frozen' && !l.frozen) return false
    if (lotFilter === 'quarantine' && l.quarantine <= 0) return false
    if (lotFilter === 'finished' && l.source_type !== 'production') return false
    if (lotSearch.trim()) {
      const q = lotSearch.trim().toLowerCase()
      return l.lot_code.toLowerCase().includes(q) || l.item_id.toLowerCase().includes(q) || l.item_name.toLowerCase().includes(q)
    }
    return true
  })

  useEffect(() => {
    // A link from the overview alert can deep-link a pending inspection.
    if (autoOpened.current || !inspections.length) return
    const id = Number(params.get('inspection') || 0)
    if (id) {
      const found = inspections.find((i) => i.id === id && i.status === 'pending')
      if (found) { openInspection(found); autoOpened.current = true }
    }
  }, [inspections.length])

  const reloadAll = async () => { await Promise.all([reload(), reloadOrders(), reloadShipments()]) }

  function openInspection(insp: Inspection) {
    setInspection(insp)
    setInspParts({ pass: String(insp.qty_inspected), rework: '0', reject: '0', notes: '', key: idemKey('inspection') })
  }
  const submitInspection = async () => {
    if (!inspection) return
    const pass = Number(inspParts.pass), rework = Number(inspParts.rework), reject = Number(inspParts.reject)
    if (![pass, rework, reject].every(Number.isInteger) || pass < 0 || rework < 0 || reject < 0) { toast.error(new Error('数量必须为非负整数')); return }
    if (pass + rework + reject !== inspection.qty_inspected) { toast.error(new Error(`合格 + 返工 + 拒收必须等于送检数量 ${inspection.qty_inspected}`)); return }
    setBusy('inspection')
    try {
      const res = await post<{ inspection: Inspection; work_order_status?: string; qualified_qty?: number; rework_record_id?: number; available_added?: number }>(`/api/inspections/${inspection.id}/result`, { pass_qty: pass, rework_qty: rework, reject_qty: reject, notes: inspParts.notes.trim() }, { 'Idempotency-Key': inspParts.key })
      let msg = `${kindLabel(inspection.kind)} #${inspection.id} 已记录：合格 ${pass}${rework ? ` / 返工 ${rework}` : ''}${reject ? ` / 拒收 ${reject}` : ''}`
      if (inspection.kind === 'incoming') msg += `；新增可用 ${res.available_added || 0} 件`
      if (inspection.kind === 'final' && rework > 0) msg += `；完工返工记录 #${res.rework_record_id}，工单转为返工中`
      if (inspection.kind === 'final' && rework === 0) msg += '；工单可待入库'
      if (inspection.kind === 'recheck' && rework === 0) msg += `；工单累计合格 ${res.qualified_qty ?? '—'} 件`
      toast.success(msg)
      setInspection(null)
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }

  const setFreeze = async (frozen: boolean) => {
    if (!freezeLot) return
    if (!freezeReason.trim()) { toast.error(new Error('冻结或解冻批次必须填写原因')); return }
    setBusy('freeze')
    try {
      await post(`/api/lots/${freezeLot.id}/${frozen ? 'freeze' : 'unfreeze'}`, { reason: freezeReason.trim() })
      toast.success(frozen ? `批次 ${freezeLot.lot_code} 已冻结；受影响范围可在追溯中复核` : `批次 ${freezeLot.lot_code} 已解冻`)
      setFreezeLot(null); setFreezeReason('')
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }

  const openShip = (order: Order) => {
    setShipOrder(order)
    const q: Record<number, string> = {}
    order.lines.forEach((l) => { q[l.id] = String(l.remaining_qty) })
    setShipQty(q); setShipKey(idemKey('ship'))
  }
  const submitShip = async () => {
    if (!shipOrder) return
    const lines = shipOrder.lines.filter((l) => Number(shipQty[l.id] || 0) > 0).map((l) => ({ order_line_id: l.id, qty: Number(shipQty[l.id]) }))
    if (lines.length === 0) { toast.error(new Error('请至少填写一行正整数发货数量')); return }
    setBusy('ship')
    try {
      const res = await post<{ shipment: { id: string; qty?: number }; shipped_qty: number; remaining_qty: number; completed: boolean; delivered_on_time?: boolean; order_status: string }>(`/api/orders/${shipOrder.id}/ship`, { lines }, { 'Idempotency-Key': shipKey })
      let msg = `发货单 ${res.shipment.id} 已登记：累计 ${res.shipped_qty}/${shipOrder.total_qty}，剩余 ${res.remaining_qty}`
      if (res.completed) msg += res.delivered_on_time ? '；整单按期交清，订单已关闭' : '；整单已交清但已晚于交期'
      toast.success(msg)
      setShipOrder(null)
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }

  if (loading && !inv) return <div className="page"><LoadingBlock label="正在读取检验、批次和发运流水…" /></div>
  if (error && !inv) return <div className="page"><ErrorBlock message={error} onRetry={() => void reload()} /></div>
  if (!inv) return null

  return (
    <div className="page quality-page">
      <header className="page-intro">
        <div>
          <div className="eyebrow">质量、批次追溯与交付</div>
          <h1>每一件合格品，都能讲清它从哪些批次来。</h1>
          <p className="page-description">来料 / 完工 / 复检分别记录；返工复检只补足剩余合格数，不重复算产量。冻结问题批次前先看影响范围，冻结后禁止继续发料与发货。</p>
        </div>
        <div className="page-actions">
          <Button variant="secondary" onClick={() => void reloadAll()} icon={<Search size={15} />}>刷新质量数据</Button>
        </div>
      </header>

      <div className="quality-top-grid">
        <Card className="stat-tile"><span>待检检验</span><strong className={pending.length ? 'text-warn' : ''}>{pending.length}</strong><small>{pending.filter((i) => i.kind === 'incoming').length} 来料 · {pending.filter((i) => i.kind === 'final').length} 完工 · {pending.filter((i) => i.kind === 'recheck').length} 复检</small></Card>
        <Card className="stat-tile"><span>首次完工检验合格率</span><strong>{fpyQty ? fmtPct(fpy) : '—'}</strong><small>{fpyPass}/{fpyQty} 件 · 只统计 kind=final，复检不计分母</small></Card>
        <Card className="stat-tile"><span>已冻结批次</span><strong className={frozenLots.length ? 'text-danger' : ''}>{frozenLots.length}</strong><small>冻结批次禁止发料和发货，不影响历史流水</small></Card>
        <Card className="stat-tile"><span>返工待完成</span><strong className={openReworks.length ? 'text-warn' : ''}>{openReworks.length}</strong><small>返修完成由操作员提交；之后生成复检单</small></Card>
      </div>

      <div className="quality-grid">
        <Card className="panel inspection-panel">
          <SectionHead title={`检验待办 · ${pending.length} 单`} description="来料放行前只处于待检区；完工首检与返工复检分开记录，判定数量必须核对送检数量。" />
          {pending.length === 0 ? <EmptyBlock title="目前没有待检单">来料收货、末道报工或返修完成会自动生成待检记录。</EmptyBlock> : (
            <div className="inspection-list">
              {pending.map((insp) => (
                <div className="inspection-card" key={insp.id}>
                  <div className="inspection-mark">{insp.kind === 'incoming' ? <Boxes size={18} /> : insp.kind === 'final' ? <FileCheck2 size={18} /> : <RotateCcw size={18} />}</div>
                  <div className="inspection-copy">
                    <div className="inspection-title"><strong>{kindLabel(insp.kind)} #{insp.id}</strong><Badge tone={insp.kind === 'incoming' ? 'info' : insp.kind === 'final' ? 'warn' : 'danger'}>{insp.kind === 'incoming' ? '待放行' : insp.kind === 'final' ? '完工待判' : '复检待判'}</Badge></div>
                    <p><b>{insp.item_id}</b> · {insp.item_name} · 送检 <b>{insp.qty_inspected}</b> 件</p>
                    <small>{insp.work_order_id ? `工单 ${insp.work_order_id}` : '采购收货'} · 创建 {fmtDateTime(insp.created_at, tz)}{insp.receipt_id ? ` · 收货 ${insp.receipt_id}` : ''}</small>
                  </div>
                  <Button size="sm" variant="primary" onClick={() => openInspection(insp)} disabled={!can('inspection:write')} title={!can('inspection:write') ? '当前身份（质检员）才能判定' : '打开检验判定'}>开始判定</Button>
                </div>
              ))}
            </div>
          )}
          {openReworks.length > 0 && (
            <div className="rework-queue"><div className="drawer-subhead">返修待完成</div>{openReworks.map((r) => <div className="rework-line" key={r.id}><span>返工记录 #{r.id} · 工单 {r.work_order_id} · {r.qty} 件</span><span className="muted-inline">请由操作员在“现场执行”完成返修后生成复检</span></div>)}</div>
          )}
          <details className="completed-inspections">
            <summary>已判定记录（{completed.length}）</summary>
            <div className="table-wrap"><table className="data-table compact"><thead><tr><th>检验</th><th>类型</th><th>物料</th><th>送检</th><th>合格</th><th>返工</th><th>拒收</th><th>时间</th></tr></thead><tbody>{completed.slice(0, 12).map((i) => <tr key={i.id}><td>#{i.id}</td><td>{kindLabel(i.kind)}</td><td>{i.item_id} · {i.item_name}</td><td>{i.qty_inspected}</td><td>{i.qty_pass}</td><td>{i.qty_rework}</td><td>{i.qty_reject}</td><td>{fmtDateTime(i.inspected_at, tz)}</td></tr>)}</tbody></table></div>
          </details>
        </Card>

        <Card className="panel lots-panel">
          <SectionHead title={`批次账本 · ${lots.length} 批`} description="可用、待检、拒绝、冻结分别可见；点击批次打开正反向追溯与影响范围。" actions={<div className="lot-filters"><Select aria-label="批次筛选" value={lotFilter} onChange={(e) => setLotFilter(e.target.value as typeof lotFilter)}><option value="all">全部批次</option><option value="frozen">冻结中</option><option value="quarantine">有待检量</option><option value="finished">成品批次</option></Select><div className="search-wrap"><Search size={14} /><Input aria-label="搜索批次" placeholder="批号 / 物料" value={lotSearch} onChange={(e) => setLotSearch(e.target.value)} /></div></div>} />
          <div className="lot-list">
            {visibleLots.map((l) => (
              <button type="button" key={l.id} className={`lot-item ${selectedLotID === l.id ? 'selected' : ''} ${l.frozen ? 'frozen' : ''}`} onClick={() => setLot(l.id)}>
                <div className="lot-top"><strong className="mono">{l.lot_code}</strong>{l.frozen && <Badge tone="danger"><Lock size={11} /> 已冻结</Badge>}<span className={`lot-dot ${l.available > 0 ? 'ok' : l.quarantine > 0 ? 'wait' : 'off'}`} /></div>
                <div className="lot-meta"><span>{l.item_id} · {l.item_name}</span><span className="mono">可用 {l.available} · 待检 {l.quarantine} · 冻结 {l.hold + (l.frozen ? l.available : 0)}</span></div>
                <div className="lot-foot"><span>{l.source_type === 'opening' ? '期初' : l.source_type === 'production' ? '完工入库' : l.source_type === 'purchase' ? '采购收货' : '调整'}</span><span>ATP {l.available_to_promise} · 预留 {l.reserved}</span></div>
              </button>
            ))}
            {visibleLots.length === 0 && <EmptyBlock title="没有匹配批次">调整筛选。</EmptyBlock>}
          </div>
        </Card>
      </div>

      {selectedLotID && <LotTracePanel lotID={selectedLotID} tz={tz} onFreeze={(l) => { setFreezeLot(l); setFreezeReason('') }} />}

      <Card className="panel shipping-panel">
        <SectionHead title="发货与交付 · 合格发货" description="只有可用成品库存可发；累计合格发货达到订单数量且不晚于交期才算按期足量。超发与并发最后库存由服务端拒绝。"
          actions={<Link to="/" className="link-btn">返回总览核对交期 <ArrowRight size={14} /></Link>} />
        {!orders ? <LoadingBlock /> : (
          <div className="table-wrap">
            <table className="data-table shipping-table">
              <thead><tr><th>订单 / 客户</th><th>产品</th><th>订购 / 已发 / 剩余可交</th><th>交期</th><th>状态 / 实际交期</th><th /></tr></thead>
              <tbody>
                {(orders || []).filter((o) => o.status === 'confirmed' || o.status === 'closed').sort((a, b) => a.due_at.localeCompare(b.due_at)).map((o) => {
                  const remaining = o.lines.reduce((n, l) => n + l.remaining_qty, 0)
                  const lotsForOrder = lots.filter((l) => l.source_type === 'production' && o.lines.some((line) => line.item_id === l.item_id) && l.available_to_promise > 0)
                  return (
                    <tr key={o.id}>
                      <td><strong className="mono">{o.id}</strong><small className="block-sub">{o.customer}</small></td>
                      <td>{o.lines.map((l) => <div key={l.id}><span className="mono">{l.item_id}</span> · {l.item_name}</div>)}</td>
                      <td><b>{o.total_qty}</b> <span className="muted-inline">/ {o.shipped_qty} /</span> <b className={remaining > 0 ? 'text-warn' : 'text-success'}>{remaining}</b><small className="block-sub">成品可发库存 {lotsForOrder.reduce((n, l) => n + l.available_to_promise, 0)} 件</small></td>
                      <td className="mono">{fmtDateTime(o.due_at, tz)}</td>
                      <td>{o.status === 'closed' ? <Badge tone={o.actual_delivery_at && new Date(o.actual_delivery_at) <= new Date(o.due_at) ? 'success' : 'danger'}>{o.actual_delivery_at && new Date(o.actual_delivery_at) <= new Date(o.due_at) ? '按期足量交付' : '已交付 · 晚于交期'}</Badge> : <Badge tone={new Date(o.due_at) < new Date(bootstrap!.state.clock_at) ? 'danger' : 'info'}>{new Date(o.due_at) < new Date(bootstrap!.state.clock_at) ? '已到期未交清' : '未到期 · 进行中'}</Badge>}{o.actual_delivery_at && <small className="block-sub">实际交清 {fmtDateTime(o.actual_delivery_at, tz)}</small>}</td>
                      <td>{remaining > 0 && <Button size="sm" variant="primary" onClick={() => openShip(o)} disabled={!can('shipment:write')} title={!can('shipment:write') ? '当前身份（仓管员）才能发货' : '打开部分 / 最终发货'}>发货</Button>}</td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
        <details className="shipment-history"><summary>发货记录（{(shipments || []).length}）</summary>
          {(shipments || []).length === 0 ? <p className="muted-line">还没有发货记录。</p> : <div className="table-wrap"><table className="data-table compact"><thead><tr><th>发货单</th><th>订单</th><th>时间</th><th>明细</th><th>操作人</th></tr></thead><tbody>{(shipments || []).map((s) => <tr key={s.id}><td className="mono">{s.id}</td><td className="mono">{s.order_id}</td><td>{fmtDateTime(s.shipped_at, tz)}</td><td>{s.lines.map((l) => `${l.item_name} × ${l.qty}`).join('，')}</td><td>{s.shipped_by}</td></tr>)}</tbody></table></div>}
        </details>
      </Card>

      {inspection && (
        <Modal title={`${kindLabel(inspection.kind)}判定`} subtitle={`检验单 #${inspection.id} · ${inspection.item_name} · 送检 ${inspection.qty_inspected} 件`} onClose={() => setInspection(null)}
          footer={<><Button onClick={() => setInspection(null)} disabled={busy === 'inspection'}>取消</Button><Button variant="primary" loading={busy === 'inspection'} onClick={() => void submitInspection()}>确认检验判定</Button></>}>
          <div className="inspection-qty-grid">
            <Field label="合格放行"><Input type="number" min={0} max={inspection.qty_inspected} value={inspParts.pass} onChange={(e) => setInspParts({ ...inspParts, pass: e.target.value })} /></Field>
            {inspection.kind !== 'incoming' && <Field label="返工"><Input type="number" min={0} max={inspection.qty_inspected} value={inspParts.rework} onChange={(e) => setInspParts({ ...inspParts, rework: e.target.value })} /></Field>}
            <Field label="拒收 / 报废"><Input type="number" min={0} max={inspection.qty_inspected} value={inspParts.reject} onChange={(e) => setInspParts({ ...inspParts, reject: e.target.value })} /></Field>
          </div>
          <div className={`inspection-sum ${Number(inspParts.pass) + Number(inspParts.rework) + Number(inspParts.reject) === inspection.qty_inspected ? 'ok' : 'bad'}`}>判定合计 {Number(inspParts.pass) + Number(inspParts.rework) + Number(inspParts.reject)} / 送检 {inspection.qty_inspected}</div>
          <Field label="判定备注（可选）"><Textarea rows={2} value={inspParts.notes} onChange={(e) => setInspParts({ ...inspParts, notes: e.target.value })} placeholder="不合格原因 / 返工要求 / 处置说明…" /></Field>
          {inspection.kind === 'incoming' && <InlineNotice tone="warn">来料检验只支持合格放行或拒收。合格数量才转到可用库存；待检库存不能领料。</InlineNotice>}
          {inspection.kind === 'final' && <InlineNotice tone="info">首检合格率只计算本次首次完工检验的合格 / 送检；返工后复检单不计入分母。返工数量会生成工单返工记录。</InlineNotice>}
          {inspection.kind === 'recheck' && <InlineNotice tone="info">复检仅补齐剩余的合格数量；通过后累计合格数不能超过工单数量，不会把 9 + 复检 1 记成 11。</InlineNotice>}
        </Modal>
      )}

      {freezeLot && (
        <Modal title={freezeLot.frozen ? '解冻批次' : '冻结问题批次'} subtitle={`${freezeLot.lot_code} · ${freezeLot.item_name}`} onClose={() => setFreezeLot(null)}
          footer={<><Button onClick={() => setFreezeLot(null)} disabled={busy === 'freeze'}>取消</Button><Button variant={freezeLot.frozen ? 'secondary' : 'danger'} loading={busy === 'freeze'} onClick={() => void setFreeze(!freezeLot.frozen)}>{freezeLot.frozen ? '确认解冻' : '确认冻结并停止流转'}</Button></>}>
          <Field label={freezeLot.frozen ? '解冻原因（必填）' : '冻结原因（必填）'} hint={freezeLot.frozen ? '解冻前确认问题已处置或排除；解冻后可重新领用/发货，历史流水不改。' : '冻结不会修改历史流水，但后续发料/发货/预留都会拒绝；先在下方追溯中查看受影响订单。'}>
            <Textarea autoFocus rows={3} value={freezeReason} onChange={(e) => setFreezeReason(e.target.value)} placeholder={freezeLot.frozen ? '问题已排除，依据…' : '例如：供应商质量通报，批次隔离待确认'} />
          </Field>
          {!freezeLot.frozen && <InlineNotice tone="warn">当前账面可用 {freezeLot.available}、待检 {freezeLot.quarantine}；冻结后 ATP 立即变为 0，不能继续发料或发货。</InlineNotice>}
        </Modal>
      )}

      {shipOrder && (
        <Modal title="登记发货" subtitle={`${shipOrder.id} · ${shipOrder.customer} · 交期 ${fmtDateTime(shipOrder.due_at, tz)}`} onClose={() => setShipOrder(null)}
          footer={<><Button onClick={() => setShipOrder(null)} disabled={busy === 'ship'}>取消</Button><Button variant="primary" loading={busy === 'ship'} onClick={() => void submitShip()}>确认发货回执</Button></>}>
          {shipOrder.lines.filter((l) => l.remaining_qty > 0).map((l) => (
            <Field key={l.id} label={`${l.item_id} · ${l.item_name}`} hint={`订购 ${l.qty}，已发 ${l.shipped_qty}，剩余可交 ${l.remaining_qty}。部分发货请输入少于剩余量；最终发货会关闭订单。`}>
              <Input type="number" min={1} max={l.remaining_qty} value={shipQty[l.id] ?? ''} onChange={(e) => setShipQty({ ...shipQty, [l.id]: e.target.value })} />
            </Field>
          ))}
          <InlineNotice tone="info">发货只从非冻结、非预留的可用成品批次按先进先出分配；超发、库存不足、重复提交都由后端检查并给出明确回执。</InlineNotice>
          <InlineNotice tone="warn">本次发货数量会直接扣减库存，不能通过刷新或重复点击重复发货；幂等键绑定本次弹窗。</InlineNotice>
        </Modal>
      )}
    </div>
  )
}

function LotTracePanel({ lotID, tz, onFreeze }: { lotID: number; tz: string; onFreeze: (lot: Lot) => void }) {
  const { bootstrap, refresh, can, toast } = useApp()
  const { data: trace, loading, error, reload } = useLoad<TraceResult>(() => api(`/api/trace/lot/${lotID}`), [lotID])
  if (loading && !trace) return <Card className="panel"><LoadingBlock label="正在展开批次正反向追溯…" /></Card>
  if (error && !trace) return <Card className="panel"><ErrorBlock message={error} onRetry={() => void reload()} /></Card>
  if (!trace) return null
  const root = trace.root_lot
  const f = bootstrap!
  const nodeMap = new Map(trace.nodes.map((n) => [n.id, n]))
  const label = (id: string) => nodeMap.get(id)?.label || id
  const wos = trace.work_orders
  const inputLots = trace.nodes.filter((n) => n.kind === 'lot' && trace.edges.some((e) => e.from === n.id && e.kind === 'consumed_by'))
  const outputLots = trace.nodes.filter((n) => n.kind === 'lot' && trace.edges.some((e) => e.to === n.id && e.kind === 'produced'))
  const uniq = (arr: TraceNode[]) => arr.filter((n, i) => arr.findIndex((x) => x.id === n.id) === i)

  return (
    <Card className={`panel trace-panel ${root.frozen ? 'trace-frozen' : ''}`}>
      <div className="trace-head">
        <div>
          <div className="eyebrow">批次追溯 · 正查耗用 / 反查投入</div>
          <h2><span className="mono">{root.lot_code}</span> · {root.item_name} <Badge tone={root.frozen ? 'danger' : 'info'}>{root.frozen ? '已冻结' : '正常'}</Badge></h2>
          <p>{trace.summary}</p>
        </div>
        <div className="trace-actions">
          <Button variant={root.frozen ? 'secondary' : 'danger'} onClick={() => onFreeze(root)} disabled={!can(root.frozen ? 'lot:unfreeze' : 'lot:freeze')} icon={root.frozen ? <Unlock size={15} /> : <Snowflake size={15} />} title={!can(root.frozen ? 'lot:unfreeze' : 'lot:freeze') ? '当前身份（质检员）才能冻结/解冻' : undefined}>{root.frozen ? '解冻批次' : '冻结问题批次'}</Button>
        </div>
      </div>
      {root.frozen && <InlineNotice tone="danger" title={`批次已冻结 · ${root.frozen_reason || '质量隔离'}`}>该批次继续发料/发货的接口会拒绝。下方受影响订单与已发记录是冻结前仍保留的历史证据，不被篡改。</InlineNotice>}
      <div className="trace-chain" aria-label="批次追溯链路">
        <div className="trace-col"><div className="trace-col-title">投入批次 <span>{uniq(inputLots).length || (root.quarantine + root.available > 0 ? 1 : 0)}</span></div>{uniq(inputLots).slice(0, 8).map((n) => <button className="trace-pill" key={n.id} onClick={() => { window.location.href = `/quality?lot=${n.id.split(':')[1]}` }}><span className="mono">{n.label}</span><small>{n.item_name} · {n.qty}</small></button>)}{inputLots.length === 0 && <div className="trace-empty">该批次没有上游投入</div>}</div>
        <div className="chain-arrow">→</div>
        <div className="trace-col"><div className="trace-col-title">工单 / 工序 <span>{wos.length}</span></div>{wos.slice(0, 8).map((w) => <div key={w.id} className="trace-pill static"><span className="mono">{w.id}</span><small>{w.item_name} · {woStatusLabel[w.status] || w.status}</small></div>)}{wos.length === 0 && <div className="trace-empty">尚未耗用于工单</div>}</div>
        <div className="chain-arrow">→</div>
        <div className="trace-col"><div className="trace-col-title">产出批次 <span>{uniq(outputLots).length}</span></div>{uniq(outputLots).slice(0, 8).map((n) => <button className="trace-pill" key={n.id} onClick={() => { window.location.href = `/quality?lot=${n.id.split(':')[1]}` }}><span className="mono">{n.label}</span><small>{n.item_name} · {n.qty}</small></button>)}{outputLots.length === 0 && <div className="trace-empty">尚无完工产出批次</div>}</div>
        <div className="chain-arrow">→</div>
        <div className="trace-col"><div className="trace-col-title">发货 / 订单 <span>{trace.shipments.length}</span></div>{trace.shipments.slice(0, 6).map((s) => <div key={s.id} className="trace-pill static"><span className="mono">{s.id}</span><small>{s.order_id} · {fmtDateTime(s.shipped_at, tz)}</small></div>)}{trace.shipments.length === 0 && <div className="trace-empty">尚未发货</div>}</div>
      </div>
      <div className="trace-summary-grid">
        <div><span>账面构成</span><strong>{fmtNum(lotTotal(root))} 件</strong><small>可用 {root.available} · 待检 {root.quarantine} · 拒绝 {root.rejected} · 预留 {root.reserved}</small></div>
        <div><span>受影响订单</span><strong>{trace.orders.length} 张</strong><small>{trace.orders.map((o) => `${o.id} · 已发 ${o.shipped_qty}/${o.total_qty}`).join('；') || '尚未关联订单'}</small></div>
        <div><span>已发数量（关联批次）</span><strong>{trace.shipments.reduce((n, s) => n + s.lines.reduce((m, l) => m + l.qty, 0), 0)} 件</strong><small>{trace.shipments.length} 张发货单</small></div>
        <div><span>检验记录</span><strong>{trace.inspections.length} 条</strong><small>{trace.inspections.slice(0, 4).map((i) => `${kindLabel(i.kind)} #${i.id} ${i.qty_pass}/${i.qty_inspected}`).join('；') || '无'}</small></div>
      </div>
      <details className="trace-details" open>
        <summary>工单、工序与检验明细（可复核）</summary>
        {wos.length === 0 ? <p className="muted-line">这个批次尚未进入生产工单。</p> : <div className="trace-wos">{wos.map((w) => {
          const wi = trace.inspections.filter((i) => i.work_order_id === w.id)
          const ops = w.operations || []
          return <div className="trace-wo" key={w.id}><div className="trace-wo-head"><strong className="mono">{w.id}</strong><span>{w.item_name} × {w.qty}</span><Badge tone="neutral">{woStatusLabel[w.status] || w.status}</Badge><span>订单 {w.order_id}</span></div><table className="data-table compact"><thead><tr><th>工序</th><th>工作中心</th><th>状态</th><th>合格 / 报废</th><th>实际起止</th></tr></thead><tbody>{ops.map((op) => <tr key={op.id}><td>{op.seq} · {op.name}</td><td>{op.work_center_name}</td><td>{opStatusLabel[op.status] || op.status}</td><td>{op.completed_good} / {op.scrap_qty}</td><td>{op.actual_start ? `${fmtDateTime(op.actual_start, tz)} → ${op.actual_end ? fmtDateTime(op.actual_end, tz) : '…'}` : '—'}</td></tr>)}</tbody></table>{wi.length > 0 && <div className="trace-insp-row">{wi.map((i) => <span key={i.id}><Badge tone={i.kind === 'final' ? 'warn' : i.kind === 'recheck' ? 'info' : 'neutral'}>{kindLabel(i.kind)} #{i.id}</Badge>合格 {i.qty_pass} / 返工 {i.qty_rework} / 拒收 {i.qty_reject}</span>)}</div>}</div>
        })}</div>}
      </details>
      <details className="trace-details"><summary>影响关系边（{trace.edges.length} 条）</summary><div className="trace-edges">{trace.edges.map((e, i) => <div key={i}><span className="mono">{label(e.from)}</span><em>{e.kind === 'consumed_by' ? '耗用于' : e.kind === 'produced' ? '产出' : e.kind === 'shipped' ? '发货' : '归入'} {e.kind === 'consumed_by' ? '工单' : e.kind === 'produced' ? '批次' : e.kind === 'shipped' ? '发货单' : '订单'}</em><span className="mono">{label(e.to)}</span>{e.qty !== undefined && <b> {e.qty} 件</b>}</div>)}</div></details>
    </Card>
  )
}
