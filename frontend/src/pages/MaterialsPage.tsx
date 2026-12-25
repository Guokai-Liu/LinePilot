import { useEffect, useMemo, useState, type CSSProperties } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import {
  AlertTriangle, ArrowRight, Calculator, CheckCircle2, ChevronRight, Clock3, Download, FileSpreadsheet,
  Filter, Info, PackageOpen, Plus, RefreshCw, Search, Send, Split, Truck, Upload, X,
} from 'lucide-react'
import { api, downloadFile, errorText, idemKey, post } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { fmtDate, fmtDateTime, fmtNum, suggestionStatusLabel, toLocalInput, zonedInputToIso } from '../format'
import type {
  InventoryOverview, MasterData, MRPRow, MRPRun, Order, PurchaseOrderLine, Suggestion, SupplierDelayAffectedOrder,
  SupplierDelayGap, SupplierDelayPreview, SupplierDelayOption, ImportBatchView,
} from '../types'
import { Badge, Button, Card, Drawer, EmptyBlock, ErrorBlock, Field, Input, InlineNotice, LoadingBlock, Modal, SectionHead, Select, Textarea } from '../ui'

function activeBom(md: MasterData, itemId: string) {
  return md.boms.find((b) => b.parent_item === itemId && b.status === 'active')
}

function BomTree({ itemId, qty, md, depth = 0, selected, onSelect }: {
  itemId: string; qty: number; md: MasterData; depth?: number; selected: string; onSelect: (id: string) => void
}) {
  const item = md.items.find((it) => it.id === itemId)
  const bom = activeBom(md, itemId)
  if (!item) return null
  return (
    <div className="bom-node">
      <button type="button" className={`bom-row ${selected === itemId ? 'selected' : ''}`} style={{ '--depth': depth } as CSSProperties} onClick={() => onSelect(itemId)} title="点击聚焦该物料的 MRP 需求">
        <span className="bom-caret">{bom ? '▾' : '·'}</span>
        <span className={`kind-dot kind-${item.kind}`}>{item.kind === 'make' ? '制' : '购'}</span>
        <span className="bom-name"><strong>{item.id}</strong><small>{item.name}</small></span>
        <span className="bom-qty mono">× {qty}</span>
        {selected === itemId && <ChevronRight size={14} />}
      </button>
      {bom && depth < 6 && bom.lines.map((l) => (
        <BomTree key={l.child_item_id} itemId={l.child_item_id} qty={qty * l.qty_per} md={md} depth={depth + 1} selected={selected} onSelect={onSelect} />
      ))}
    </div>
  )
}

interface MrpGroup {
  item_id: string
  item_name: string
  item_kind: string
  rows: MRPRow[]
  suggestions: Suggestion[]
  onHand: number
  reserved: number
  quarantine: number
  inbound: number
  planned: number
  shortage: number
}

export default function MaterialsPage() {
  const { bootstrap, refresh, can, toast } = useApp()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const tz = bootstrap!.state.timezone
  const { data: runWrap, loading: runLoading, error: runError, reload: reloadRun } = useLoad<{ run: MRPRun | null }>(() => api('/api/mrp/latest'), [])
  const { data: md, loading: mdLoading, error: mdError, reload: reloadMd } = useLoad<MasterData>(() => api('/api/master-data'), [])
  const { data: orders, loading: orderLoading, error: orderError, reload: reloadOrders } = useLoad<Order[]>(() => api('/api/orders'), [])
  const { data: inventory, reload: reloadInventory } = useLoad<InventoryOverview>(() => api('/api/inventory'), [])
  const [onlyShortage, setOnlyShortage] = useState(false)
  const [search, setSearch] = useState('')
  const [runBusy, setRunBusy] = useState(false)
  const [convertTarget, setConvertTarget] = useState<Suggestion | null>(null)
  const [convertQty, setConvertQty] = useState('')
  const [dismissTarget, setDismissTarget] = useState<Suggestion | null>(null)
  const [dismissReason, setDismissReason] = useState('')
  const [formulaRow, setFormulaRow] = useState<MRPRow | null>(null)
  const [importOpen, setImportOpen] = useState(false)
  const [delayOpen, setDelayOpen] = useState(false)
  const [receiveLine, setReceiveLine] = useState<PurchaseOrderLine | null>(null)
  const [receiveQty, setReceiveQty] = useState('')
  const [receiveNote, setReceiveNote] = useState('')
  const [receiveBusy, setReceiveBusy] = useState(false)

  const run = runWrap?.run || null
  const focusItem = params.get('item') || ''
  const setFocusItem = (itemID: string) => {
    const next = new URLSearchParams(params)
    if (itemID) next.set('item', itemID)
    else next.delete('item')
    setParams(next, { replace: true })
  }
  const selectedOrderID = params.get('order_id') || ''
  const visibleOrders = (orders || []).filter((o) => o.status !== 'cancelled')
  const selectedOrder = visibleOrders.find((o) => o.id === selectedOrderID) || visibleOrders.find((o) => o.status === 'confirmed') || visibleOrders[0]
  const selectOrder = (id: string) => {
    const next = new URLSearchParams(params)
    next.set('order_id', id)
    next.delete('item')
    setParams(next, { replace: true })
  }

  useEffect(() => {
    if (!focusItem) return
    const el = document.getElementById(`mrp-item-${focusItem}`)
    if (el) el.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }, [focusItem, run?.id])

  const groups = useMemo<MrpGroup[]>(() => {
    if (!run || !md) return []
    const map = new Map<string, MrpGroup>()
    for (const row of run.rows) {
      let g = map.get(row.item_id)
      if (!g) {
        g = { item_id: row.item_id, item_name: row.item_name, item_kind: md.items.find((i) => i.id === row.item_id)?.kind || 'buy', rows: [], suggestions: [], onHand: 0, reserved: 0, quarantine: 0, inbound: 0, planned: 0, shortage: 0 }
        map.set(row.item_id, g)
      }
      g.rows.push(row)
      g.onHand = Math.max(g.onHand, row.on_hand)
      g.reserved = Math.max(g.reserved, row.reserved)
      g.quarantine = Math.max(g.quarantine, row.quarantine)
      g.inbound += row.inbound_qty
      g.planned += row.planned_receipt
      g.shortage += row.shortage
    }
    for (const s of run.suggestions) {
      const g = map.get(s.item_id)
      if (g) g.suggestions.push(s)
    }
    return Array.from(map.values())
  }, [run, md])

  const visibleGroups = groups.filter((g) => {
    if (onlyShortage && !(g.shortage > 0 || g.suggestions.some((s) => s.qty_open > 0))) return false
    if (!search.trim()) return true
    const q = search.trim().toLowerCase()
    return g.item_id.toLowerCase().includes(q) || g.item_name.toLowerCase().includes(q)
  })
  const openSuggestions = run?.suggestions.filter((s) => s.qty_open > 0) || []
  const expediteCount = run?.suggestions.filter((s) => s.expedite && s.qty_open > 0).length || 0

  const reload = async () => { await Promise.all([reloadRun(), reloadMd(), reloadOrders(), reloadInventory()]) }

  const runMRP = async () => {
    setRunBusy(true)
    try {
      const result = await post<MRPRun>('/api/mrp/run', { notes: '计划员手动重算（UI）' })
      toast.success(`MRP ${result.id} 已完成：${result.rows.length} 个时间桶，${result.suggestions.length} 条新建议`)
      await refresh()
    } catch (e) { toast.error(e) } finally { setRunBusy(false) }
  }

  const convertSuggestion = async (s: Suggestion, qty?: number) => {
    try {
      const res = await post<{ doc_type: string; doc_id: string; qty: number; remaining: number; status: string }>(`/api/mrp/suggestions/${s.id}/convert`, qty ? { qty } : {})
      toast.success(`已转单 ${res.qty} 件 → ${res.doc_type === 'purchase_order' ? '采购单' : '自制工单'} ${res.doc_id}`)
      setConvertTarget(null)
      await refresh()
    } catch (e) { toast.error(e) }
  }

  const convertAllOpen = async () => {
    if (openSuggestions.length === 0) return
    try {
      let done = 0
      for (const s of openSuggestions) {
        await post(`/api/mrp/suggestions/${s.id}/convert`, {})
        done++
      }
      toast.success(`已人工确认并转单 ${done} 条 MRP 建议`)
      await refresh()
    } catch (e) { toast.error(e); await refresh() }
  }

  const dismissSuggestion = async () => {
    if (!dismissTarget) return
    if (!dismissReason.trim()) { toast.error(new Error('忽略建议必须填写原因')); return }
    try {
      await post(`/api/mrp/suggestions/${dismissTarget.id}/dismiss`, { reason: dismissReason.trim() })
      toast.success('已忽略该建议；原因已写入审计记录')
      setDismissTarget(null); setDismissReason('')
      await refresh()
    } catch (e) { toast.error(e) }
  }

  const receivePO = async () => {
    if (!receiveLine) return
    const qty = Number(receiveQty)
    if (!Number.isInteger(qty) || qty <= 0) { toast.error(new Error('收货数量必须为正整数')); return }
    setReceiveBusy(true)
    try {
      const res = await post<{ receipt: { id: string; qty: number }; inspection: { id: number }; po_status: string }>(`/api/purchase-order-lines/${receiveLine.id}/receive`, { qty, note: receiveNote.trim() }, { 'Idempotency-Key': idemKey('receive') })
      toast.success(`已收货 ${qty} 件（${res.receipt.id}），生成来料检验 #${res.inspection.id}；质检放行前不能领料`)
      setReceiveLine(null); setReceiveQty(''); setReceiveNote('')
      await refresh()
    } catch (e) { toast.error(e) } finally { setReceiveBusy(false) }
  }

  if (runLoading && !runWrap) return <div className="page"><LoadingBlock label="正在读取 MRP 与订单…" /></div>
  if (runError && !runWrap) return <div className="page"><ErrorBlock message={runError} onRetry={() => void reloadRun()} /></div>
  if (!md || mdError && !md) return <div className="page"><ErrorBlock message={mdError || '主数据不可用'} onRetry={() => void reloadMd()} /></div>
  if (!orders && orderError) return <div className="page"><ErrorBlock message={orderError} onRetry={() => void reloadOrders()} /></div>
  if (!md) return null

  const allLines: PurchaseOrderLine[] = (inventory?.purchase_orders || []).flatMap((po) => po.lines.map((l) => l))
  const openLines = allLines.filter((l) => l.qty_open > 0 && ['confirmed', 'partially_received'].includes((inventory?.purchase_orders || []).find((p) => p.id === l.po_id)?.status || ''))

  return (
    <div className="page materials-page">
      <header className="page-intro">
        <div>
          <div className="eyebrow">物料与采购 · MRP 净算</div>
          <h1>缺料从哪里来，下一步该确认什么？</h1>
          <p className="page-description">从订单拆到 BOM 层级；每个数字都能打开来源、批次和确认供给。MRP 建议必须由计划员人工确认后才变成单据。</p>
        </div>
        <div className="page-actions">
          <Button variant="secondary" onClick={() => void downloadFile('/api/exports/mrp?format=csv', 'linepilot-mrp-shortage.csv')} icon={<Download size={15} />}>欠料表 CSV</Button>
          <Button variant="secondary" onClick={() => { setDelayOpen(true) }} icon={<Clock3 size={15} />} disabled={!can('planning_case:write')} title={!can('planning_case:write') ? '当前身份无权试算供应商延误' : '打开供应商延误试算'}>供应商延误</Button>
          <Button variant="secondary" onClick={() => setImportOpen(true)} icon={<Upload size={15} />} disabled={!can('imports:write')} title={!can('imports:write') ? '当前身份无权导入订单' : undefined}>导入需求 CSV</Button>
          <Button variant="primary" loading={runBusy} onClick={() => void runMRP()} disabled={!can('mrp:run')} icon={<RefreshCw size={15} />} title={!can('mrp:run') ? '当前身份无权运行 MRP' : undefined}>运行 MRP</Button>
        </div>
      </header>

      {!run ? (
        <Card className="panel"><EmptyBlock title="还没有 MRP 运行"><p>先确认订单，再运行 MRP 生成齐套与采购建议。</p><Button variant="primary" loading={runBusy} onClick={() => void runMRP()} disabled={!can('mrp:run')}>运行首次 MRP</Button></EmptyBlock></Card>
      ) : (
        <div className="materials-layout">
          <Card className="panel bom-panel">
            <SectionHead title="订单与 BOM 树" description="点击订单切换备料范围；点击物料节点聚焦右侧 MRP 行。" />
            <div className="order-pick-list">
              {visibleOrders.map((o) => (
                <button key={o.id} type="button" className={`order-pick ${selectedOrder?.id === o.id ? 'selected' : ''}`} onClick={() => selectOrder(o.id)}>
                  <div><strong className="mono">{o.id}</strong><span className="order-pick-customer">{o.customer}</span></div>
                  <div className="order-pick-meta"><span>{fmtDate(o.due_at, tz)} 交期</span><span>权重 {o.priority_weight}</span><Badge tone={o.status === 'closed' ? 'success' : o.status === 'confirmed' ? 'info' : 'neutral'}>{o.status === 'confirmed' ? '已确认' : o.status === 'closed' ? '已关闭' : o.status === 'draft' ? '草稿' : '已取消'}</Badge></div>
                </button>
              ))}
              {visibleOrders.length === 0 && <EmptyBlock title="没有订单">先在总览或主数据创建需求。</EmptyBlock>}
            </div>
            {selectedOrder && (
              <div className="selected-order-block">
                <div className="selected-order-title"><span>展开需求</span><strong className="mono">{selectedOrder.id}</strong><Badge tone={selectedOrder.status === 'confirmed' ? 'info' : 'neutral'}>{selectedOrder.status}</Badge></div>
                <div className="order-summary-line"><span>客户</span><b>{selectedOrder.customer}</b><span>交期</span><b>{fmtDateTime(selectedOrder.due_at, tz)}</b></div>
                {selectedOrder.lines.map((line) => (
                  <div className="bom-tree-wrap" key={line.id}>
                    <div className="tree-caption"><span className="mono">{line.item_id}</span><span>{line.item_name}</span><b>{line.qty} {md.items.find((i) => i.id === line.item_id)?.uom || '件'}</b></div>
                    <BomTree itemId={line.item_id} qty={line.qty} md={md} selected={focusItem} onSelect={setFocusItem} />
                  </div>
                ))}
                <div className="tree-legend"><span><i className="kind-dot kind-make">制</i> 自制</span><span><i className="kind-dot kind-buy">购</i> 外购</span><span>数量为订单需求展开量</span></div>
              </div>
            )}
            <div className="bom-foot"><Info size={14} /><span>BOM 版本：{md.boms.filter((b) => b.status === 'active').length} 个启用版本；已释放工单固定引用创建时的 BOM ≤ / 工艺版本。</span></div>
          </Card>

          <div className="mrp-main">
            <Card className="panel mrp-head-panel">
              <div className="mrp-head-row">
                <div>
                  <div className="eyebrow">当前 MRP 运行 · {run.id}</div>
                  <div className="mrp-title-line"><h2>{run.rows.length} 个时间桶，{run.suggestions.length} 条建议</h2>{expediteCount > 0 && <Badge tone="danger">{expediteCount} 条加急</Badge>}</div>
                  <p className="muted-line">业务时点 {fmtDateTime(run.business_at, tz)} · 输入哈希 <span className="mono">{run.input_hash.slice(0, 12)}…</span> · 安全库存按物料单列，不按订单重复扣减。</p>
                </div>
                <div className="mrp-head-actions">
                  <label className="check-label"><input type="checkbox" checked={onlyShortage} onChange={(e) => setOnlyShortage(e.target.checked)} /><span>只看缺料行</span></label>
                  <div className="search-wrap"><Search size={15} /><Input placeholder="搜索物料 / 名称" value={search} onChange={(e) => setSearch(e.target.value)} aria-label="搜索物料" /></div>
                </div>
              </div>
              <div className="mrp-kpis">
                <div><span>待人工确认建议</span><strong className={openSuggestions.length ? 'text-warn' : ''}>{openSuggestions.length}</strong><small>未转单 / 部分未转</small></div>
                <div><span>加急建议</span><strong className={expediteCount ? 'text-danger' : ''}>{expediteCount}</strong><small>建议下达日早于业务时点</small></div>
                <div><span>在途确认（本表行合计）</span><strong>{fmtNum(groups.reduce((n, g) => n + g.inbound, 0))}</strong><small>已确认采购未收</small></div>
                <div><span>已收到待检</span><strong>{fmtNum(groups.reduce((n, g) => n + g.quarantine, 0))}</strong><small>不能作可用库存</small></div>
                <div><span>过滤后显示</span><strong>{visibleGroups.length}<small> / {groups.length}</small></strong><small>{onlyShortage ? '仅缺口 / 待确认' : '全部有需求物料'}</small></div>
              </div>
              <div className="mrp-toolbar">
                {openSuggestions.length > 0 && <Button variant="primary" size="sm" loading={runBusy} disabled={!can('mrp:convert')} onClick={() => void convertAllOpen()} icon={<CheckCircle2 size={14} />} title={!can('mrp:convert') ? '当前身份无权转单' : undefined}>已人工确认，全部转单（{openSuggestions.length}）</Button>}
                {focusItem && <button className="focus-chip" onClick={() => setFocusItem('')}><X size={13} /> 聚焦 {focusItem}（清除）</button>}
                <span className="muted-line">同一份快照 → 相同约束 → 先“建议”后“转单”；采购单需仓库收货、质检放行后才变成可用库存。</span>
              </div>
            </Card>

            {visibleGroups.length === 0 ? <Card className="panel"><EmptyBlock title="当前筛选下没有物料行">清除搜索或“只看缺料”后重试。</EmptyBlock></Card> : visibleGroups.map((g) => (
              <Card key={g.item_id} id={`mrp-item-${g.item_id}`} className={`panel mrp-item-card ${focusItem === g.item_id ? 'focused' : ''}`}>
                <div className="mrp-item-head">
                  <div className="mrp-item-id">
                    <span className={`kind-dot kind-${g.item_kind}`}>{g.item_kind === 'make' ? '制' : '购'}</span>
                    <div><h3><span className="mono">{g.item_id}</span> · {g.item_name}</h3><small>{g.item_kind === 'make' ? '自制件 · 先净算再展开下级 BOM' : '外购件 · 按提前期/批量生成采购建议'}</small></div>
                  </div>
                  <div className="stock-pills">
                    <span><i>可用</i><b>{fmtNum(g.onHand)}</b></span>
                    <span><i>已预留</i><b>{fmtNum(g.reserved)}</b></span>
                    <span><i>待检</i><b>{fmtNum(g.quarantine)}</b></span>
                    <span><i>确认在途</i><b>{fmtNum(g.inbound)}</b></span>
                    <span><i>建议接收</i><b>{fmtNum(g.planned)}</b></span>
                  </div>
                </div>
                {g.suggestions.length > 0 && (
                  <div className="suggestion-stack">
                    {g.suggestions.map((s) => (
                      <div className={`suggestion-row sug-${s.status}`} key={s.id}>
                        <div className="suggestion-mark">{s.status === 'converted' ? <CheckCircle2 size={16} /> : s.expedite && s.qty_open > 0 ? <AlertTriangle size={16} /> : <PackageOpen size={16} />}</div>
                        <div className="suggestion-copy">
                          <div className="suggestion-title"><strong>{s.kind === 'buy' ? '采购' : '自制'}建议 {s.qty} 件</strong><Badge tone={s.status === 'converted' ? 'success' : s.status === 'dismissed' ? 'neutral' : s.expedite ? 'danger' : 'warn'}>{suggestionStatusLabel[s.status]}{s.expedite && s.qty_open > 0 ? ' · 加急' : ''}</Badge>{s.qty_converted > 0 && s.status !== 'converted' && <span className="converted-note">已转 {s.qty_converted} / {s.qty}</span>}</div>
                          <p>建议接收 <span className="mono">{fmtDateTime(s.need_at, tz)}</span> · 建议下达 <span className="mono">{fmtDateTime(s.release_at, tz)}</span>{s.qty_open > 0 && <span> · 尚可转 {s.qty_open}</span>}</p>
                          <small>{s.reason || ''}</small>
                          {s.converted_doc_id && <span className="doc-link">来源：{s.converted_doc_type === 'purchase_order' ? '采购单' : '工单'} <span className="mono">{s.converted_doc_id}</span></span>}
                        </div>
                        {s.qty_open > 0 && (
                          <div className="suggestion-actions">
                            <Button size="sm" variant="primary" onClick={() => void convertSuggestion(s)} disabled={!can('mrp:convert')} title={!can('mrp:convert') ? '当前身份无权转单' : '确认全部转单'}>转单 {s.qty_open}</Button>
                            <Button size="sm" onClick={() => { setConvertTarget(s); setConvertQty(String(s.qty_open)) }} disabled={!can('mrp:convert')} title={!can('mrp:convert') ? '当前身份无权转单' : '填写部分数量'}>部分</Button>
                            <Button size="sm" variant="ghost" onClick={() => { setDismissTarget(s); setDismissReason('') }} disabled={!can('mrp:convert')} title={!can('mrp:convert') ? '当前身份无权忽略建议' : '填写忽略原因'}>忽略</Button>
                          </div>
                        )}
                      </div>
                    ))}
                  </div>
                )}
                <div className="table-wrap">
                  <table className="data-table mrp-table">
                    <thead><tr><th>需求 / 到料时间</th><th>毛需求</th><th>安全库存</th><th>可用 / 本次到料</th><th>生产缺口</th><th>净需求</th><th>建议接收</th><th>预计结余</th><th>来源与算式</th></tr></thead>
                    <tbody>
                      {g.rows.map((r) => (
                        <tr key={r.id} className={r.expedite ? 'row-danger' : ''}>
                          <td><strong className="mono">{fmtDate(r.bucket_at, tz)}</strong><small className="block-sub">{fmtDateTime(r.bucket_at, tz).split(' ')[1]}</small></td>
                          <td className="num">{fmtNum(r.gross_req)}</td>
                          <td className="num">{fmtNum(r.safety_stock)}</td>
                          <td><span className="num">{fmtNum(r.on_hand)}</span>{r.reserved > 0 && <small className="block-sub">预留 {r.reserved}</small>}{r.inbound_qty + r.released_supply > 0 && <small className="block-sub">到料 {r.inbound_qty + r.released_supply}</small>}</td>
                          <td className={`num ${r.shortage > 0 ? 'text-danger' : ''}`}>{fmtNum(r.shortage)}</td>
                          <td className="num"><strong>{fmtNum(r.net_req)}</strong></td>
                          <td className="num">{r.planned_receipt > 0 ? <><strong>{fmtNum(r.planned_receipt)}</strong>{r.expedite && <Badge tone="danger">加急</Badge>}</> : '—'}</td>
                          <td className="num">{fmtNum(r.projected_balance)}</td>
                          <td><button className="formula-link" onClick={() => setFormulaRow(r)} title="查看数字来源与算式"><Calculator size={14} /> 算式</button></td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </Card>
            ))}
          </div>
        </div>
      )}

      <Card className="panel po-panel">
        <SectionHead title="采购行 · 收货与在途" description="确认在途 ≠ 现场可领用；收货先进入待检区，质检合格放行后才转为可用库存。" actions={<Link to="/quality" className="link-btn">质量与待检 <ChevronRight size={15} /></Link>} />
        {openLines.length === 0 && allLines.length === 0 ? <EmptyBlock title="还没有采购单">人工确认 MRP 采购建议后会出现在这里。</EmptyBlock> : (
          <div className="table-wrap">
            <table className="data-table po-table">
              <thead><tr><th>采购单 / 行</th><th>物料</th><th>订购 / 已收 / 未收</th><th>承诺到货</th><th>状态</th><th /></tr></thead>
              <tbody>
                {(inventory?.purchase_orders || []).flatMap((po) => po.lines.map((l) => (
                  <tr key={l.id}>
                    <td><strong className="mono">{po.id}</strong><small className="block-sub">行 {l.line_no}{po.supplier_name ? ` · ${po.supplier_name}` : ''}</small></td>
                    <td><span className="mono">{l.item_id}</span><small className="block-sub">{l.item_name}</small></td>
                    <td><b>{l.qty_ordered}</b><span className="muted-inline"> / {l.qty_received} / </span><b className={l.qty_open > 0 ? 'text-warn' : ''}>{l.qty_open}</b></td>
                    <td className="mono">{fmtDateTime(l.promised_at, tz)}</td>
                    <td><Badge tone={po.status === 'received' ? 'success' : po.status === 'partially_received' ? 'info' : po.status === 'confirmed' ? 'warn' : 'neutral'}>{po.status === 'received' ? '已收齐' : po.status === 'partially_received' ? '部分收货' : po.status === 'confirmed' ? '已确认在途' : po.status}</Badge></td>
                    <td>{l.qty_open > 0 && <Button size="sm" variant="primary" onClick={() => { setReceiveLine(l); setReceiveQty(String(l.qty_open)); setReceiveNote('') }} disabled={!can('receipt:write')} title={!can('receipt:write') ? '当前身份（仓管员）才能收货' : '登记分批收货'}>收货</Button>}</td>
                  </tr>
                )))}
              </tbody>
            </table>
          </div>
        )}
      </Card>

      {formulaRow && <FormulaDrawer row={formulaRow} run={run} tz={tz} onClose={() => setFormulaRow(null)} />}
      {convertTarget && (
        <Modal title="部分转单" subtitle={`${convertTarget.item_name} · ${convertTarget.id}`} onClose={() => setConvertTarget(null)}
          footer={<><Button onClick={() => setConvertTarget(null)}>取消</Button><Button variant="primary" onClick={() => void convertSuggestion(convertTarget, Number(convertQty))}>确认转单</Button></>}>
          <Field label="本次转单数量" hint={`可转 ${convertTarget.qty_open}；少于可转数量时，剩余保持“待确认”。`}>
            <Input type="number" min={1} max={convertTarget.qty_open} value={convertQty} onChange={(e) => setConvertQty(e.target.value)} />
          </Field>
          <InlineNotice tone="info">确认后立即生成{convertTarget.kind === 'buy' ? '采购单' : '自制工单'}并固定 BOM / 工艺版本；此操作记录操作人、业务时点与来源建议。</InlineNotice>
        </Modal>
      )}
      {dismissTarget && (
        <Modal title="忽略 MRP 建议" subtitle={`${dismissTarget.item_name} · ${dismissTarget.id}`} onClose={() => setDismissTarget(null)}
          footer={<><Button onClick={() => setDismissTarget(null)}>返回</Button><Button variant="danger" onClick={() => void dismissSuggestion()}>确认忽略</Button></>}>
          <Field label="忽略原因（必填）" hint="例如：已有手工替代供给、客户订单取消、等待工程变更。会进入审计记录。">
            <Textarea rows={3} autoFocus value={dismissReason} onChange={(e) => setDismissReason(e.target.value)} placeholder="说明为什么不再转单…" />
          </Field>
        </Modal>
      )}
      {receiveLine && (
        <Modal title="登记采购收货" subtitle={`${receiveLine.po_id} / 行 ${receiveLine.line_no} · ${receiveLine.item_name}`} onClose={() => setReceiveLine(null)}
          footer={<><Button onClick={() => setReceiveLine(null)} disabled={receiveBusy}>取消</Button><Button variant="primary" loading={receiveBusy} onClick={() => void receivePO()}>确认收货</Button></>}>
          <Field label="本次收货数量" hint={`未收 ${receiveLine.qty_open} 件；支持分批收货，超收会被拒绝并回滚。`}>
            <Input type="number" min={1} max={receiveLine.qty_open} value={receiveQty} onChange={(e) => setReceiveQty(e.target.value)} />
          </Field>
          <Field label="备注（可选）"><Textarea rows={2} value={receiveNote} onChange={(e) => setReceiveNote(e.target.value)} placeholder="送货单号 / 物流批次…" /></Field>
          <InlineNotice tone="warn">收货只把数量移入“待检区”并创建来料检验。待检库存不能领料、不能排可用；由质检员判定合格后才转为可用。</InlineNotice>
        </Modal>
      )}
      {importOpen && <ImportCSVModal onClose={() => setImportOpen(false)} />}
      {delayOpen && <SupplierDelayDrawer onClose={() => setDelayOpen(false)} openLines={openLines} />}
    </div>
  )
}

function FormulaDrawer({ row, run, tz, onClose }: { row: MRPRow; run: MRPRun | null; tz: string; onClose: () => void }) {
  const current = run?.suggestions.find((s) => s.item_id === row.item_id && s.need_at === row.bucket_at)
  return (
    <Drawer title={`${row.item_name} · ${fmtDateTime(row.bucket_at, tz)}`} eyebrow={`MRP 数字来源 · ${row.run_id}`} onClose={onClose}>
      <div className="formula-card">
        <div className="formula-line"><span>毛需求</span><b>{row.gross_req}</b></div>
        <div className="formula-line"><span>+ 安全库存目标（物料级，不按订单重复）</span><b>{row.safety_stock}</b></div>
        <div className="formula-line"><span>− 可用（业务时点，可用库存含预留前）</span><b>{row.on_hand}</b></div>
        <div className="formula-line"><span>− 已预留（已在已有工单需求中扣除）</span><b>{row.reserved}</b></div>
        <div className="formula-line"><span>− 截至需求时点的确认到料</span><b>{row.inbound_qty + row.released_supply}</b></div>
        <div className="formula-line formula-result"><span>= 本桶净需求（按批量取整前）</span><b>{row.net_req}</b></div>
        <div className="formula-extra">其中生产缺口（不考虑安全库存）= {row.shortage}；按 MOQ / 包装倍数取整后建议接收 = {row.planned_receipt}；预计结余 = {row.projected_balance}。</div>
        {row.expedite && <InlineNotice tone="danger" title="逾期建议 · 请加急">建议下达日早于业务时点；不修改历史，只标记加急并把下级需求时点拉回当前。</InlineNotice>}
      </div>
      <h3 className="drawer-subhead">需求来源（{row.sources.length}）</h3>
      {row.sources.length === 0 ? <p className="muted-line">本行无毛需求（可能是仅显示未来在途结余）。</p> : <div className="source-list">{row.sources.map((s, i) => <div key={i} className="source-row"><Badge tone={s.source_type === 'order' ? 'info' : 'neutral'}>{s.source_type === 'order' ? '订单' : s.source_type === 'planned_make' ? '建议制造展开' : s.source_type === 'work_order' ? '工单组件' : s.source_type}</Badge><div><strong>{s.label}</strong><small>{s.source_id} · {fmtDateTime(s.time, tz)}</small></div><b>{s.qty} 件</b></div>)}</div>}
      <h3 className="drawer-subhead">本次计入的供给（{row.supplies.length}）</h3>
      {row.supplies.length === 0 ? <p className="muted-line">需求时点前没有确认到料。晚于需求时点的到料会在后面单独显示未来结余，不会抹掉本次缺口。</p> : <div className="source-list">{row.supplies.map((s, i) => <div key={i} className="source-row"><Badge tone={s.source_type === 'po' ? 'success' : 'info'}>{s.source_type === 'po' ? '采购在途' : '已释放工单'}</Badge><div><strong>{s.label}</strong><small>{s.source_id} · {fmtDateTime(s.time, tz)}</small></div><b>{s.qty} 件</b></div>)}</div>}
      {current && <div className="formula-suggestion"><h3 className="drawer-subhead">对应 MRP 建议</h3><p><strong>{current.id}</strong> · {current.kind === 'buy' ? '采购' : '自制'} {current.qty} 件 · {suggestionStatusLabel[current.status]}{current.reason ? ` · ${current.reason}` : ''}</p></div>}
    </Drawer>
  )
}

function ImportCSVModal({ onClose }: { onClose: () => void }) {
  const { bootstrap, refresh, toast, can } = useApp()
  const [content, setContent] = useState('')
  const [filename, setFilename] = useState('orders.csv')
  const [preview, setPreview] = useState<ImportBatchView | null>(null)
  const [busy, setBusy] = useState(false)
  const [key, setKey] = useState(() => idemKey('import'))
  const [showRaw, setShowRaw] = useState(false)

  const pickFile = async (file: File | null) => {
    if (!file) return
    setFilename(file.name); setContent(await file.text()); setPreview(null); setKey(idemKey('import'))
  }
  const runPreview = async () => {
    if (!content.trim()) { toast.error(new Error('请选择 CSV 文件或粘贴内容')); return }
    setBusy(true)
    try {
      const result = await post<ImportBatchView>('/api/imports/orders/preview', { filename, content, idempotency_key: key })
      setPreview(result)
      toast.info(result.can_commit ? `预览通过：${result.valid_rows} 行 / ${result.order_count} 张订单` : `预览发现 ${result.errors.length} 个错误；未写入任何业务数据`)
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }
  const commit = async () => {
    if (!preview?.can_commit) return
    setBusy(true)
    try {
      const result = await post<ImportBatchView>(`/api/imports/orders/${preview.id}/commit`, {})
      setPreview(result)
      toast.success('订单 CSV 已原子提交；重复提交同一批不会新增订单')
      await refresh()
      onClose()
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }
  return (
    <Modal wide title="批量导入需求（订单 CSV）" subtitle="模板、预览、字段级报错、原子提交和同单重放保护；错误批次不写入任何订单。" onClose={onClose}
      footer={<><Button onClick={onClose} disabled={busy}>关闭</Button><Button onClick={() => void runPreview()} loading={busy} disabled={!content.trim()}>预览校验</Button><Button variant="primary" onClick={() => void commit()} loading={busy} disabled={!preview?.can_commit || !can('imports:write')}>原子提交导入</Button></>}>
      <div className="import-top">
        <div className="import-col">
          <Field label="1. 选择 UTF-8 CSV" hint="支持带 BOM 的导出文件；列：order_id, customer, line_no, item_id, qty, due_at, priority_weight。">
            <input className="file-input" type="file" accept=".csv,text/csv" onChange={(e) => void pickFile(e.target.files?.[0] || null)} />
            <div className="import-file-name"><FileSpreadsheet size={15} /> {filename}</div>
          </Field>
          <div className="import-template-links"><a href="/api/imports/template/orders" download className="link-btn"><Download size={14} /> 下载官方模板</a><a href="/api/exports/orders?format=csv" className="link-btn"><Download size={14} /> 下载当前订单（同字段）</a></div>
        </div>
        <div className="import-col">
          <Field label="或粘贴 CSV 文本（将按上方文件名记录）"><Textarea rows={5} value={content} onChange={(e) => { setContent(e.target.value); setPreview(null); setKey(idemKey('import')) }} placeholder="order_id,customer,line_no,item_id,qty,due_at,priority_weight…" /></Field>
        </div>
      </div>
      {preview && (
        <div className="import-preview">
          <div className="import-summary">
            <Badge tone={preview.status === 'committed' ? 'success' : preview.can_commit ? 'info' : 'danger'}>{preview.status === 'committed' ? '已提交' : preview.can_commit ? '可提交' : '有错误 · 未写入'}</Badge>
            <span>批次 <span className="mono">{preview.id}</span></span><span>行 {preview.valid_rows} / {preview.row_count}</span><span>订单 {preview.order_count}</span><span>预览时数据版本 v{preview.state_version}</span>
            <button className="link-btn" onClick={() => setShowRaw((v) => !v)}>{showRaw ? '隐藏' : '查看'}正常行</button>
          </div>
          {preview.errors.length > 0 && <div className="table-wrap"><table className="data-table import-errors"><thead><tr><th>CSV 行</th><th>字段</th><th>错误码</th><th>原因</th><th>值</th></tr></thead><tbody>{preview.errors.map((e, i) => <tr key={i}><td>{e.row}</td><td><code>{e.field}</code></td><td><code>{e.code}</code></td><td>{e.message}</td><td className="mono">{e.value || '—'}</td></tr>)}</tbody></table></div>}
          {showRaw && preview.rows.length > 0 && <div className="table-wrap"><table className="data-table"><thead><tr><th>订单</th><th>客户</th><th>行</th><th>物料</th><th>数量</th><th>交期</th><th>权重</th></tr></thead><tbody>{preview.rows.map((r, i) => <tr key={i}><td>{String(r.order_id)}</td><td>{String(r.customer)}</td><td>{String(r.line_no)}</td><td>{String(r.item_id)}</td><td>{String(r.qty)}</td><td>{String(r.due_at)}</td><td>{String(r.priority_weight)}</td></tr>)}</tbody></table></div>}
          <div className="import-note"><Info size={14} /> 提交在单个 SQLite 事务内执行；任何行冲突或状态版本变化都会整体回滚。同一幂等键重放会返回同一批次回执，不会重复建单。</div>
        </div>
      )}
    </Modal>
  )
}

function SupplierDelayDrawer({ onClose, openLines }: { onClose: () => void; openLines: PurchaseOrderLine[] }) {
  const { bootstrap, refresh, can, toast } = useApp()
  const navigate = useNavigate()
  const tz = bootstrap!.state.timezone
  const [lineId, setLineId] = useState(openLines[0]?.id ? String(openLines[0].id) : '')
  const line = openLines.find((l) => String(l.id) === lineId)
  const [newAt, setNewAt] = useState(() => {
    if (!openLines[0]) return ''
    return toLocalPlus(openLines[0].promised_at, tz, 24 * 60)
  })
  const [preview, setPreview] = useState<SupplierDelayPreview | null>(null)
  const [busy, setBusy] = useState<string | null>(null)
  const [expediteAt, setExpediteAt] = useState('')
  const [splitQty, setSplitQty] = useState('')
  const [shiftMinutes, setShiftMinutes] = useState('1440')
  const [note, setNote] = useState('')

  const pickLine = (value: string) => {
    setLineId(value); setPreview(null)
    const picked = openLines.find((l) => String(l.id) === value)
    if (picked) setNewAt(toLocalPlus(picked.promised_at, tz, 24 * 60))
  }
  const previewDelay = async () => {
    if (!line || !newAt) { toast.error(new Error('请选择未收采购行并填写新的承诺时间')); return }
    setBusy('preview')
    try {
      const res = await post<SupplierDelayPreview>('/api/disruptions/supplier-delay/preview', { po_line_id: line.id, new_promised_at: zonedInputToIso(newAt, tz) })
      setPreview(res)
      setExpediteAt(toLocalInput(res.old_promised_at, tz))
      const split = res.options.find((o) => o.id === 'split')
      setSplitQty(String(Math.max(1, Math.min(res.qty_open - 1, split?.suggested_on_time_qty || 1))))
      toast.info('延误影响试算完成；尚未修改任何采购或订单数据')
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  const execute = async (option: SupplierDelayOption['id']) => {
    if (!preview) return
    const body: Record<string, unknown> = { option, note: note.trim() }
    if (option === 'expedite') body.target_promised_at = zonedInputToIso(expediteAt, tz)
    if (option === 'split') body.on_time_qty = Number(splitQty)
    if (option === 'reschedule') body.shift_minutes = Number(shiftMinutes)
    setBusy(option)
    try {
      const res = await post<{ message: string }>(`/api/disruptions/supplier-delay/${preview.id}/execute`, body)
      toast.success(res.message)
      if (can('mrp:run')) {
        try { await post('/api/mrp/run', { notes: '供应商延误处置后重算' }) } catch { /* show refresh below */ }
      }
      await refresh()
      setPreview(null)
      onClose()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  const createScheduleCase = async () => {
    if (!preview) return
    setBusy('case')
    try {
      const res = await post<{ id: string }>('/api/planning-cases', { name: `来料延期 · ${preview.item_id}`, kind: 'material_delay', po_line_id: preview.po_line_id, new_promised_at: preview.new_promised_at, reason: note.trim() || '供应商延误假设' })
      toast.success('已创建排程假设（未改动已发布计划），正在打开排程页')
      onClose()
      navigate(`/schedule?case=${res.id}`)
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  if (openLines.length === 0) {
    return <Drawer title="供应商延误试算" eyebrow="缺料 → 影响 → 可选动作" onClose={onClose}><EmptyBlock title="当前没有未收采购行">先生成并确认采购建议，形成已确认在途。</EmptyBlock></Drawer>
  }
  return (
    <Drawer title="供应商延误试算" eyebrow="保存基线 · 比较缺口 · 人工选择动作" onClose={onClose}>
      <div className="delay-form">
        <Field label="1. 选择一条未收采购行">
          <Select value={lineId} onChange={(e) => pickLine(e.target.value)}>
            {openLines.map((l) => <option key={l.id} value={l.id}>{l.po_id} / 行 {l.line_no} · {l.item_name} · 未收 {l.qty_open} · 承诺 {fmtDateTime(l.promised_at, tz)}</option>)}
          </Select>
        </Field>
        <Field label="2. 供应商新的到货承诺时间" hint="必须晚于当前承诺。试算只读，不会修改采购单、订单或已发布计划。">
          <Input type="datetime-local" value={newAt} onChange={(e) => { setNewAt(e.target.value); setPreview(null) }} />
        </Field>
        <Button variant="primary" loading={busy === 'preview'} onClick={() => void previewDelay()} icon={<Clock3 size={15} />}>计算延误影响</Button>
      </div>
      {preview && (
        <div className="delay-result">
          <InlineNotice tone="warn" title="已保存的基线不会改变"><p>{preview.message}</p><p className="small">原承诺 {fmtDateTime(preview.old_promised_at, tz)} → 新承诺 {fmtDateTime(preview.new_promised_at, tz)}；未收 {preview.qty_open} 件。MRP 基线 {preview.baseline_run_id || '—'}。</p></InlineNotice>
          <h3 className="drawer-subhead">受影响订单 · 估算缺口</h3>
          {preview.affected_orders.length === 0 ? <p className="muted-line">按当前启用 BOM，没有已确认订单使用该物料。</p> : (
            <div className="table-wrap"><table className="data-table compact"><thead><tr><th>订单 / 客户</th><th>交期</th><th>本物料需求</th><th>估算缺口*</th></tr></thead><tbody>{preview.affected_orders.map((o) => <tr key={o.order_id}><td><strong className="mono">{o.order_id}</strong><small className="block-sub">{o.customer}</small></td><td>{fmtDateTime(o.due_at, tz)}</td><td>{o.required_item_qty}</td><td className="text-danger"><b>{o.estimated_gap_qty}</b></td></tr>)}</tbody></table></div>
          )}
          <p className="small muted-line">* 按 BOM 需求占比分摊的说明性估算，用来排序风险；不是订单承诺或实际分配。</p>
          <h3 className="drawer-subhead">MRP 缺口变化</h3>
          {preview.gaps.length === 0 ? <p className="muted-line">以当前可用 + 已确认在途计算，这个日期变化没有增加计划建议或缺口。</p> : (
            <div className="table-wrap"><table className="data-table compact"><thead><tr><th>物料</th><th>建议前 → 后</th><th>生产缺口前 → 后</th><th>新增净需求</th></tr></thead><tbody>{preview.gaps.map((g) => <tr key={g.item_id}><td><strong className="mono">{g.item_id}</strong><small className="block-sub">{g.item_name}</small></td><td>{g.planned_before} → <b className={g.delta_planned > 0 ? 'text-warn' : ''}>{g.planned_after}</b></td><td>{g.shortage_before} → <b className={g.delta_shortage > 0 ? 'text-danger' : ''}>{g.shortage_after}</b></td><td><b>{g.delta_net > 0 ? `+${g.delta_net}` : g.delta_net}</b></td></tr>)}</tbody></table></div>
          )}
          <h3 className="drawer-subhead">3. 选择一项实际执行</h3>
          <div className="delay-options">
            {preview.options.map((op) => (
              <div className="delay-option" key={op.id}>
                <div className="delay-option-head"><strong>{op.id === 'expedite' ? <Truck size={15} /> : op.id === 'split' ? <Split size={15} /> : <Clock3 size={15} />} {op.title}</strong>{!op.available && <Badge tone="neutral">当前不可用</Badge>}</div>
                <p>{op.description}</p>
                {op.id === 'expedite' && <div className="option-controls"><Field label="新的供应商承诺时间"><Input type="datetime-local" value={expediteAt} onChange={(e) => setExpediteAt(e.target.value)} /></Field><Button size="sm" variant="primary" loading={busy === 'expedite'} onClick={() => void execute('expedite')} disabled={!can('planning_case:write')}>确认催料</Button></div>}
                {op.id === 'split' && <div className="option-controls"><Field label={`原期到货数量（1–${preview.qty_open - 1}）`}><Input type="number" min={1} max={preview.qty_open - 1} value={splitQty} onChange={(e) => setSplitQty(e.target.value)} /></Field><div className="split-rest">余 {Math.max(0, preview.qty_open - Number(splitQty || 0))} 件 → {fmtDateTime(preview.new_promised_at, tz)}</div><Button size="sm" variant="primary" loading={busy === 'split'} onClick={() => void execute('split')} disabled={!op.available || !can('planning_case:write')}>确认拆分</Button></div>}
                {op.id === 'reschedule' && <div className="option-controls"><Field label="受影响订单顺延（分钟）"><Input type="number" min={1} value={shiftMinutes} onChange={(e) => setShiftMinutes(e.target.value)} /></Field><Button size="sm" variant="primary" loading={busy === 'reschedule'} onClick={() => void execute('reschedule')} disabled={!op.available || !can('planning_case:write')}>确认改期</Button></div>}
              </div>
            ))}
          </div>
          <Field label="处置备注（可选）"><Textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} placeholder="例如：已与供应商电话确认（虚构示例）" /></Field>
          <div className="delay-case-actions"><Button variant="secondary" loading={busy === 'case'} onClick={() => void createScheduleCase()} icon={<ArrowRight size={14} />} disabled={!can('planning_case:write')}>不改单据，仅创建排程假设并对比</Button></div>
          <div className="import-note"><Info size={14} /> 选项执行会真实修改本地采购承诺、拆分行或订单交期，并增加状态版本；执行后将提示你重跑 MRP。旧预览不能在数据变化后重放。</div>
        </div>
      )}
    </Drawer>
  )
}

function toLocalPlus(iso: string, tz: string, minutes: number): string {
  const next = new Date(new Date(iso).getTime() + minutes * 60000).toISOString()
  return toLocalInput(next, tz)
}
