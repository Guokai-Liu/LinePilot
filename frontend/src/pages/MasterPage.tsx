import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { ArrowRight, CheckCircle2, CopyPlus, Edit3, FilePenLine, ListPlus, Plus, RefreshCw, Save, Trash2, X } from 'lucide-react'
import { api, errorText, post, patch } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { fmtDateTime, fmtNum, toLocalInput, zonedInputToIso } from '../format'
import type { Item, MasterData, Order } from '../types'
import { Badge, Button, Card, EmptyBlock, ErrorBlock, Field, FormRow, Input, InlineNotice, LoadingBlock, Modal, SectionHead, Select, Textarea } from '../ui'

interface OrderDraftLine { item_id: string; qty: string }
interface OrderDraft { id: string; customer: string; dueLocal: string; weight: string; notes: string; confirm: boolean; lines: OrderDraftLine[] }
interface BomDraftLine { child_item_id: string; qty_per: string }

function newOrderDraft(clock: string, tz: string): OrderDraft {
  const due = new Date(new Date(clock).getTime() + 4 * 24 * 3600 * 1000)
  due.setUTCMinutes(0, 0, 0)
  return { id: '', customer: '', dueLocal: toLocalInput(due.toISOString(), tz), weight: '3', notes: '', confirm: true, lines: [{ item_id: '', qty: '1' }] }
}

export default function MasterPage() {
  const { bootstrap, refresh, can, toast } = useApp()
  const tz = bootstrap!.state.timezone
  const { data: md, loading, error, reload } = useLoad<MasterData>(() => api('/api/master-data'), [])
  const { data: orders, loading: orderLoading, error: orderError, reload: reloadOrders } = useLoad<Order[]>(() => api('/api/orders'), [])
  const [itemEdit, setItemEdit] = useState<Item | null>(null)
  const [itemForm, setItemForm] = useState({ safety: '', lead: '', moq: '', pack: '', supplier: '', active: true })
  const [orderDraft, setOrderDraft] = useState<OrderDraft | null>(null)
  const [orderEdit, setOrderEdit] = useState<{ id: string; customer: string; dueLocal: string; weight: string; notes: string } | null>(null)
  const [bomDraft, setBomDraft] = useState<{ parent: string; revision: string; name: string; activate: boolean; lines: BomDraftLine[] } | null>(null)
  const [busy, setBusy] = useState<string | null>(null)

  const allOrders = orders || []
  const activeItems = (md?.items || []).filter((i) => i.active)
  const boms = md?.boms || []
  const routes = md?.routes || []
  const editingItem = md?.items.find((i) => i.id === itemEdit?.id) || itemEdit

  const reloadAll = async () => { await Promise.all([reload(), reloadOrders()]) }

  const startItemEdit = (item: Item) => {
    setItemEdit(item)
    setItemForm({ safety: String(item.safety_stock), lead: String(item.lead_time_days), moq: String(item.min_order_qty), pack: String(item.pack_multiple), supplier: item.supplier_id || '', active: item.active })
  }
  const saveItem = async () => {
    if (!itemEdit) return
    setBusy('item')
    try {
      await patch(`/api/items/${itemEdit.id}`, { safety_stock: Number(itemForm.safety), lead_time_days: Number(itemForm.lead), min_order_qty: Number(itemForm.moq), pack_multiple: Number(itemForm.pack), supplier_id: itemForm.supplier, active: itemForm.active })
      toast.success(`物料 ${itemEdit.id} 已更新；安全库存/提前期/批量规则会改变下一次 MRP`)
      setItemEdit(null)
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  const createOrder = async () => {
    if (!orderDraft) return
    const lines = orderDraft.lines.filter((l) => l.item_id).map((l, i) => ({ line_no: i + 1, item_id: l.item_id, qty: Number(l.qty) }))
    setBusy('order')
    try {
      await post('/api/orders', { id: orderDraft.id.trim(), customer: orderDraft.customer.trim(), due_at: zonedInputToIso(orderDraft.dueLocal, tz), priority_weight: Number(orderDraft.weight), notes: orderDraft.notes, lines, confirm: orderDraft.confirm })
      toast.success(`订单 ${orderDraft.id} 已创建${orderDraft.confirm ? '并确认' : '为草稿'}`)
      setOrderDraft(null)
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  const saveOrderEdit = async () => {
    if (!orderEdit) return
    setBusy('orderedit')
    try {
      await patch(`/api/orders/${orderEdit.id}`, { customer: orderEdit.customer, due_at: zonedInputToIso(orderEdit.dueLocal, tz), priority_weight: Number(orderEdit.weight), notes: orderEdit.notes })
      toast.success(`订单 ${orderEdit.id} 已变更；旧排程候选将标记过期`)
      setOrderEdit(null)
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  const confirmOrder = async (o: Order) => {
    try { await post(`/api/orders/${o.id}/confirm`, {}); toast.success(`订单 ${o.id} 已确认`); await refresh(); await reloadAll() } catch (e) { toast.error(e) }
  }
  const cancelOrder = async (o: Order) => {
    if (!window.confirm(`取消订单 ${o.id}？仅未生成工单或发货记录的订单允许直接取消。`)) return
    try { await post(`/api/orders/${o.id}/cancel`, {}); toast.success(`订单 ${o.id} 已取消`); await refresh(); await reloadAll() } catch (e) { toast.error(e) }
  }
  const openBom = (parent = '') => {
    const active = boms.find((b) => b.parent_item === parent && b.status === 'active')
    setBomDraft({ parent, revision: 'R2', name: '', activate: true, lines: active?.lines.map((l) => ({ child_item_id: l.child_item_id, qty_per: String(l.qty_per) })) || [{ child_item_id: '', qty_per: '1' }] })
  }
  const submitBom = async () => {
    if (!bomDraft) return
    setBusy('bom')
    try {
      await post('/api/boms', { parent_item: bomDraft.parent, revision: bomDraft.revision.trim(), name: bomDraft.name, activate: bomDraft.activate, lines: bomDraft.lines.filter((l) => l.child_item_id).map((l) => ({ child_item_id: l.child_item_id, qty_per: Number(l.qty_per) })) })
      toast.success(`BOM ${bomDraft.parent} ${bomDraft.revision} 已创建${bomDraft.activate ? '并启用（旧版本保留为历史）' : '（草稿）'}`)
      setBomDraft(null)
      await refresh(); await reloadAll()
    } catch (e) { toast.error(e) } finally { setBusy(null) }
  }
  const selectBomParent = (parent: string) => {
    if (!bomDraft) return
    const active = boms.find((b) => b.parent_item === parent && b.status === 'active')
    setBomDraft({ ...bomDraft, parent, lines: active?.lines.map((l) => ({ child_item_id: l.child_item_id, qty_per: String(l.qty_per) })) || [{ child_item_id: '', qty_per: '1' }] })
  }

  if (loading && !md) return <div className="page"><LoadingBlock label="正在读取主数据与订单…" /></div>
  if (error && !md) return <div className="page"><ErrorBlock message={error} onRetry={() => void reload()} /></div>
  if (!md) return null
  const makeBomParents = activeItems.filter((i) => i.kind === 'make')

  return (
    <div className="page master-page">
      <header className="page-intro">
        <div>
          <div className="eyebrow">核心主数据 · 计划员工作台</div>
          <h1>数据不对，后面每个数字都会说错话。</h1>
          <p className="page-description">查看与编辑物料计划参数、订单需求、BOM 版本、工艺路线和班次日历。已释放工单固定引用创建时的 BOM / 工艺版本，不会被新版本静默改写。</p>
        </div>
        <div className="page-actions">
          <Button variant="primary" onClick={() => setOrderDraft(newOrderDraft(bootstrap!.state.clock_at, tz))} disabled={!can('orders:write')} icon={<ListPlus size={15} />}>新增需求</Button>
          <Button variant="secondary" onClick={() => openBom('')} disabled={!can('master:write')} icon={<CopyPlus size={15} />}>新建 BOM 版本</Button>
        </div>
      </header>

      <Card className="panel orders-admin-panel">
        <SectionHead title="需求与订单" description="支持多行、数量、交期与优先级；变更订单交期/权重会增加数据版本，旧排程候选只能查看不能发布。" />
        {orderError && <ErrorBlock message={orderError} onRetry={() => void reloadOrders()} />}
        <div className="table-wrap">
          <table className="data-table orders-admin-table">
            <thead><tr><th>订单 / 客户</th><th>需求行</th><th>数量 / 已发</th><th>交期</th><th>权重</th><th>状态</th><th /></tr></thead>
            <tbody>
              {allOrders.map((o) => (
                <tr key={o.id}>
                  <td><strong className="mono">{o.id}</strong><small className="block-sub">{o.customer}</small></td>
                  <td>{o.lines.map((l) => <div key={l.id}><span className="mono">{l.item_id}</span> · {l.item_name} <span className="muted-inline">× {l.qty}</span></div>)}</td>
                  <td><b>{o.total_qty}</b> / {o.shipped_qty}</td>
                  <td className="mono">{fmtDateTime(o.due_at, tz)}</td>
                  <td>{o.priority_weight}</td>
                  <td><Badge tone={o.status === 'confirmed' ? 'info' : o.status === 'closed' ? 'success' : o.status === 'cancelled' ? 'danger' : 'neutral'}>{o.status === 'confirmed' ? '已确认' : o.status === 'closed' ? '已关闭' : o.status === 'cancelled' ? '已取消' : '草稿'}</Badge></td>
                  <td>
                    <div className="row-actions">
                      {o.status === 'draft' && <Button size="sm" variant="primary" onClick={() => void confirmOrder(o)} disabled={!can('orders:write')}>确认</Button>}
                      {(o.status === 'draft' || o.status === 'confirmed') && <Button size="sm" variant="ghost" onClick={() => { setOrderEdit({ id: o.id, customer: o.customer, dueLocal: toLocalInput(o.due_at, tz), weight: String(o.priority_weight), notes: o.notes || '' }) }} disabled={!can('orders:write')} icon={<Edit3 size={13} />}>变更</Button>}
                      {(o.status === 'draft' || o.status === 'confirmed') && <Button size="sm" variant="ghost" onClick={() => void cancelOrder(o)} disabled={!can('orders:write')}>取消</Button>}
                      <Link to={`/materials?order_id=${encodeURIComponent(o.id)}`} className="row-link">物料 <ArrowRight size={13} /></Link>
                    </div>
                  </td>
                </tr>
              ))}
              {allOrders.length === 0 && <tr><td colSpan={7}><EmptyBlock title="还没有订单">点击右上角“新增需求”，或到物料页导入 CSV。</EmptyBlock></td></tr>}
            </tbody>
          </table>
        </div>
      </Card>

      <Card className="panel items-admin-panel">
        <SectionHead title="物料主数据" description="数量均为整数件；提前期按工作日。MOQ / 包装倍数只影响 MRP 建议，不会在已释放工单上重算历史。" />
        <div className="table-wrap">
          <table className="data-table master-items-table">
            <thead><tr><th>物料</th><th>类型</th><th>可用 / 待检 / 预留</th><th>安全库存</th><th>提前期</th><th>MOQ / 包装</th><th>供应商</th><th /></tr></thead>
            <tbody>
              {md.items.map((it) => (
                <tr key={it.id}>
                  <td><span className="mono"><b>{it.id}</b></span><small className="block-sub">{it.name} · {it.uom} · {it.active ? '启用' : '停用'}</small></td>
                  <td><Badge tone={it.kind === 'make' ? 'info' : 'neutral'}>{it.kind === 'make' ? '自制' : '外购'}</Badge></td>
                  <td><b className={it.available_to_promise && it.available_to_promise < 0 ? 'text-danger' : ''}>{fmtNum(it.available_to_promise || 0)}</b><small className="block-sub">可用 {fmtNum(it.on_hand || 0)} · 待检 {fmtNum(it.quarantine || 0)} · 预留 {fmtNum(it.reserved || 0)}</small></td>
                  <td>{it.safety_stock}</td>
                  <td>{it.lead_time_days} 工作日</td>
                  <td>{it.min_order_qty} / {it.pack_multiple}</td>
                  <td>{it.supplier_id || '—'}</td>
                  <td><Button size="sm" variant="ghost" onClick={() => startItemEdit(it)} disabled={!can('master:write')} icon={<Edit3 size={13} />}>编辑</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>

      <div className="master-two-col">
        <Card className="panel boms-admin-panel">
          <SectionHead title="BOM 版本" description="每个自制件同时只有一个 active 版本；新版本启用时旧版本保留为历史。BOM 环、无效子件、负用量会被后端定位拒绝。" />
          <div className="bom-version-list">
            {makeBomParents.map((it) => {
              const list = boms.filter((b) => b.parent_item === it.id)
              return (
                <div className="bom-version-group" key={it.id}>
                  <div className="bom-version-title"><div><strong className="mono">{it.id}</strong><span>{it.name}</span></div><Button size="sm" variant="ghost" onClick={() => openBom(it.id)} disabled={!can('master:write')} icon={<Plus size={13} />}>新版本</Button></div>
                  {list.length === 0 ? <p className="muted-line">尚无 BOM 版本；自制件无法展开 MRP。</p> : list.map((b) => (
                    <details key={b.id} className="bom-rev" open={b.status === 'active'}>
                      <summary><span className="mono">BOM #{b.id}</span><strong>{b.revision}</strong><Badge tone={b.status === 'active' ? 'success' : b.status === 'draft' ? 'info' : 'neutral'}>{b.status === 'active' ? '启用' : b.status === 'draft' ? '草稿' : '历史'}</Badge><span>{b.name || '—'}</span></summary>
                      <div className="bom-lines-mini">{b.lines.map((l) => <span key={l.child_item_id}><b className="mono">{l.child_item_id}</b> {l.child_name} × {l.qty_per}</span>)}</div>
                    </details>
                  ))}
                </div>
              )
            })}
          </div>
        </Card>

        <Card className="panel routes-admin-panel">
          <SectionHead title="工艺路线 / 设备能力 / 班次日历" description="能力差异通过 speed_pct 作用于单件工时（准备时间不变）；班次日历与停机共同形成设备可排窗口。" />
          <div className="route-readonly">
            {routes.filter((r) => r.status === 'active').map((r) => (
              <div className="route-block" key={r.id}><div className="route-head"><strong className="mono">{r.item_id}</strong><span>{r.name}</span><Badge tone="info">{r.revision}</Badge></div>{r.operations.map((op) => <div className="route-op" key={op.seq}><b>{op.seq}</b><span>{op.name}</span><small>{op.work_center_name} · 准备 {op.setup_min} 分 + {op.run_min_per_unit} 分/件</small></div>)}</div>
            ))}
          </div>
          <div className="master-tags"><div><b>设备</b>{md.machines.filter((m) => m.active).map((m) => <span key={m.id}>{m.id} · {m.work_center} · {m.speed_pct}%</span>)}</div><div><b>班次</b>{md.shifts.map((s) => <span key={s.id}>{s.name} · {String(Math.floor(s.start_min / 60)).padStart(2, '0')}:{String(s.start_min % 60).padStart(2, '0')}–{String(Math.floor(s.end_min / 60)).padStart(2, '0')}:{String(s.end_min % 60).padStart(2, '0')}</span>)}</div></div>
        </Card>
      </div>

      {itemEdit && editingItem && (
        <Modal title={`编辑物料 ${itemEdit.id}`} subtitle={`${editingItem.name} · ${editingItem.kind === 'make' ? '自制' : '外购'}`} onClose={() => setItemEdit(null)} footer={<><Button onClick={() => setItemEdit(null)} disabled={busy === 'item'}>取消</Button><Button variant="primary" loading={busy === 'item'} onClick={() => void saveItem()}>保存物料参数</Button></>}>
          <div className="form-row"><Field label="安全库存目标（件）" hint="MRP 物料级目标，不是硬冻结；不按订单重复扣减。"><Input type="number" min={0} value={itemForm.safety} onChange={(e) => setItemForm({ ...itemForm, safety: e.target.value })} /></Field><Field label="提前期（工作日）"><Input type="number" min={0} value={itemForm.lead} onChange={(e) => setItemForm({ ...itemForm, lead: e.target.value })} /></Field></div>
          <div className="form-row"><Field label="最小订货量 MOQ"><Input type="number" min={1} value={itemForm.moq} onChange={(e) => setItemForm({ ...itemForm, moq: e.target.value })} /></Field><Field label="包装倍数"><Input type="number" min={1} value={itemForm.pack} onChange={(e) => setItemForm({ ...itemForm, pack: e.target.value })} /></Field></div>
          <div className="form-row"><Field label="供应商（外购件）"><Select value={itemForm.supplier} onChange={(e) => setItemForm({ ...itemForm, supplier: e.target.value })}><option value="">无</option>{md.suppliers.map((s) => <option key={s.id} value={s.id}>{s.id} · {s.name}</option>)}</Select></Field><Field label="启用状态"><Select value={itemForm.active ? '1' : '0'} onChange={(e) => setItemForm({ ...itemForm, active: e.target.value === '1' })}><option value="1">启用</option><option value="0">停用（不再可下单/新建订单）</option></Select></Field></div>
          <InlineNotice tone="info">保存会增加数据版本；已释放工单使用的是创建时固定快照，不受这里修改影响。下一轮 MRP 才会按新规则建议。</InlineNotice>
        </Modal>
      )}

      {orderDraft && (
        <Modal wide title="新增需求" subtitle="一张订单可以有多行需求；同一订单共享交期、客户和优先级权重。" onClose={() => setOrderDraft(null)} footer={<><Button onClick={() => setOrderDraft(null)} disabled={busy === 'order'}>取消</Button><Button variant="primary" loading={busy === 'order'} onClick={() => void createOrder()} icon={<Save size={14} />}>创建订单</Button></>}>
          <div className="form-row"><Field label="订单号" hint="3–40 位字母、数字、点、下划线或连字符"><Input value={orderDraft.id} onChange={(e) => setOrderDraft({ ...orderDraft, id: e.target.value })} placeholder="SO-270301-01" /></Field><Field label="客户（虚构）"><Input value={orderDraft.customer} onChange={(e) => setOrderDraft({ ...orderDraft, customer: e.target.value })} placeholder="示例客户（虚构）" /></Field></div>
          <div className="form-row"><Field label="交期（场景时区）"><Input type="datetime-local" value={orderDraft.dueLocal} onChange={(e) => setOrderDraft({ ...orderDraft, dueLocal: e.target.value })} /></Field><Field label="优先级权重"><Input type="number" min={1} value={orderDraft.weight} onChange={(e) => setOrderDraft({ ...orderDraft, weight: e.target.value })} /></Field></div>
          <Field label="订单备注（可选）"><Input value={orderDraft.notes} onChange={(e) => setOrderDraft({ ...orderDraft, notes: e.target.value })} /></Field>
          <div className="line-editor"><div className="line-editor-head"><strong>需求行</strong><Button size="sm" variant="ghost" onClick={() => setOrderDraft({ ...orderDraft, lines: [...orderDraft.lines, { item_id: '', qty: '1' }] })} icon={<Plus size={13} />}>添加一行</Button></div>{orderDraft.lines.map((line, idx) => <div className="line-edit-row" key={idx}><span className="line-no">{idx + 1}</span><Select value={line.item_id} onChange={(e) => { const lines = [...orderDraft.lines]; lines[idx] = { ...line, item_id: e.target.value }; setOrderDraft({ ...orderDraft, lines }) }}><option value="">选择物料…</option>{activeItems.map((it) => <option key={it.id} value={it.id}>{it.id} · {it.name}（{it.kind === 'make' ? '自制' : '外购'}）</option>)}</Select><Input type="number" min={1} value={line.qty} onChange={(e) => { const lines = [...orderDraft.lines]; lines[idx] = { ...line, qty: e.target.value }; setOrderDraft({ ...orderDraft, lines }) }} placeholder="数量" /><Button size="sm" variant="ghost" onClick={() => setOrderDraft({ ...orderDraft, lines: orderDraft.lines.filter((_, i) => i !== idx) })} disabled={orderDraft.lines.length <= 1} aria-label="删除需求行"><Trash2 size={14} /></Button></div>)}</div>
          <label className="check-label"><input type="checkbox" checked={orderDraft.confirm} onChange={(e) => setOrderDraft({ ...orderDraft, confirm: e.target.checked })} /><span>创建后立即确认（确认后才能进入 MRP / 排程）</span></label>
          <InlineNotice tone="info">确认需求后请到物料与采购页运行 MRP，人工确认建议生成工单 / 采购单。</InlineNotice>
        </Modal>
      )}

      {orderEdit && (
        <Modal title={`变更订单 ${orderEdit.id}`} subtitle="只修改交期、权重、客户和备注；需求行与历史单据不会静默重写。" onClose={() => setOrderEdit(null)} footer={<><Button onClick={() => setOrderEdit(null)} disabled={busy === 'orderedit'}>取消</Button><Button variant="primary" loading={busy === 'orderedit'} onClick={() => void saveOrderEdit()}>保存订单变更</Button></>}>
          <Field label="客户"><Input value={orderEdit.customer} onChange={(e) => setOrderEdit({ ...orderEdit, customer: e.target.value })} /></Field>
          <div className="form-row"><Field label="交期"><Input type="datetime-local" value={orderEdit.dueLocal} onChange={(e) => setOrderEdit({ ...orderEdit, dueLocal: e.target.value })} /></Field><Field label="优先级权重"><Input type="number" min={1} value={orderEdit.weight} onChange={(e) => setOrderEdit({ ...orderEdit, weight: e.target.value })} /></Field></div>
          <Field label="备注"><Textarea rows={2} value={orderEdit.notes} onChange={(e) => setOrderEdit({ ...orderEdit, notes: e.target.value })} /></Field>
          <InlineNotice tone="warn">交期和权重会影响加权拖期目标；保存后旧排程候选将标记过期，只能重新试算后再发布。</InlineNotice>
        </Modal>
      )}

      {bomDraft && (
        <Modal wide title="新建 BOM 版本" subtitle="父件必须是启用的自制物料；子件必须是启用的有效物料。环检测在保存前执行并指出路径。" onClose={() => setBomDraft(null)} footer={<><Button onClick={() => setBomDraft(null)} disabled={busy === 'bom'}>取消</Button><Button variant="primary" loading={busy === 'bom'} onClick={() => void submitBom()}>保存 BOM 版本</Button></>}>
          <div className="form-row"><Field label="父件（自制）"><Select value={bomDraft.parent} onChange={(e) => selectBomParent(e.target.value)}><option value="">选择父件…</option>{makeBomParents.map((it) => <option key={it.id} value={it.id}>{it.id} · {it.name}</option>)}</Select></Field><Field label="版本号" hint="字母、数字、点、下划线、连字符；1–20 位"><Input value={bomDraft.revision} onChange={(e) => setBomDraft({ ...bomDraft, revision: e.target.value })} placeholder="R2" /></Field></div>
          <Field label="版本名称（可选）"><Input value={bomDraft.name} onChange={(e) => setBomDraft({ ...bomDraft, name: e.target.value })} placeholder="标准控制器 R2" /></Field>
          <div className="line-editor"><div className="line-editor-head"><strong>BOM 行</strong><Button size="sm" variant="ghost" onClick={() => setBomDraft({ ...bomDraft, lines: [...bomDraft.lines, { child_item_id: '', qty_per: '1' }] })} icon={<Plus size={13} />}>添加子件</Button></div>{bomDraft.lines.map((line, idx) => <div className="line-edit-row" key={idx}><span className="line-no">{idx + 1}</span><Select value={line.child_item_id} onChange={(e) => { const lines = [...bomDraft.lines]; lines[idx] = { ...line, child_item_id: e.target.value }; setBomDraft({ ...bomDraft, lines }) }}><option value="">选择子件…</option>{activeItems.filter((it) => it.id !== bomDraft.parent).map((it) => <option key={it.id} value={it.id}>{it.id} · {it.name}（{it.kind === 'make' ? '自制' : '外购'}）</option>)}</Select><Input type="number" min={1} value={line.qty_per} onChange={(e) => { const lines = [...bomDraft.lines]; lines[idx] = { ...line, qty_per: e.target.value }; setBomDraft({ ...bomDraft, lines }) }} placeholder="单位用量" /><Button size="sm" variant="ghost" onClick={() => setBomDraft({ ...bomDraft, lines: bomDraft.lines.filter((_, i) => i !== idx) })} disabled={bomDraft.lines.length <= 1} aria-label="删除子件"><Trash2 size={14} /></Button></div>)}</div>
          <label className="check-label"><input type="checkbox" checked={bomDraft.activate} onChange={(e) => setBomDraft({ ...bomDraft, activate: e.target.checked })} /><span>保存后立即启用（旧 active 版本自动置为历史；已释放工单不受影响）</span></label>
        </Modal>
      )}
    </div>
  )
}
