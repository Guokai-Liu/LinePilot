import { useMemo, useState, type ReactNode } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import {
  ArrowRight, Boxes, CalendarClock, CheckCircle2, ChevronRight, CircleAlert, Clock3, Factory, Gauge,
  PackageCheck, Search, ShieldCheck, TriangleAlert, X,
} from 'lucide-react'
import { api, compactQuery } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { fmtDate, fmtDateTime, fmtMinutes, fmtNum, fmtPct, methodShort } from '../format'
import type {
  AnalyticsSummary, DeliveryRow, MasterData, MRPRun, Order, SchedulingState,
} from '../types'
import { Badge, Button, Card, Drawer, EmptyBlock, ErrorBlock, Input, LoadingBlock, SectionHead, Select } from '../ui'

interface DetailResponse {
  metric: string
  rows: unknown[]
  filters: Record<string, string>
  business_at: string
  plan_version_id?: string
  definitions: AnalyticsSummary['definitions']
}

const METRIC_TITLES: Record<string, string> = {
  delivery: '订单按期足量 · 下钻明细',
  kitting: '工单齐套 · 下钻明细',
  work_orders: '工单与工序进度 · 下钻明细',
  equipment_load: '设备计划负荷 · 下钻明细',
  quality: '首次完工检验合格率 · 下钻明细',
  inventory: '库存异常 · 下钻明细',
  alerts: '风险与预警 · 完整列表',
}

export default function OverviewPage() {
  const { bootstrap } = useApp()
  const [searchParams, setSearchParams] = useSearchParams()
  const query = searchParams.toString()
  const filters = {
    date_from: searchParams.get('date_from') || '',
    date_to: searchParams.get('date_to') || '',
    order_id: searchParams.get('order_id') || '',
    work_center: searchParams.get('work_center') || '',
    plan_version: searchParams.get('plan_version') || '',
  }
  const { data: summary, loading, error, reload } = useLoad(() => api<AnalyticsSummary>(`/api/analytics/summary${query ? `?${query}` : ''}`), [query])
  const { data: orders } = useLoad<Order[]>(() => api('/api/orders'), [])
  const { data: master } = useLoad<MasterData>(() => api('/api/master-data'), [])
  const { data: mrp } = useLoad<{ run: MRPRun | null }>(() => api('/api/mrp/latest'), [])
  const { data: scheduling } = useLoad<SchedulingState>(() => api('/api/scheduling'), [])
  const [drawer, setDrawer] = useState<string | null>(null)

  const setFilter = (key: string, value: string) => {
    const next = new URLSearchParams(searchParams)
    if (value) next.set(key, value)
    else next.delete(key)
    setSearchParams(next, { replace: true })
  }
  const resetFilters = () => setSearchParams({}, { replace: true })
  const hasFilters = Object.values(filters).some(Boolean)

  if (loading && !summary) return <div className="page"><LoadingBlock label="正在汇总订单、物料、设备与质量真实数据…" /></div>
  if (error && !summary) return <div className="page"><ErrorBlock message={error} onRetry={() => void reload()} /></div>
  if (!summary) return null

  const { delivery, kitting, quality, inventory, equipment_load: equipment, alerts } = summary
  const openSuggestions = mrp?.run ? mrp.run.suggestions.filter((s) => s.qty_open > 0).length : 0
  const riskOrder = delivery.rows.find((r) => r.due && r.actual_on_time === false)
  const nextDue = [...delivery.rows].sort((a, b) => a.due_at.localeCompare(b.due_at))[0]
  const topAlert = alerts[0]
  const constraintMachine = [...equipment.rows].sort((a, b) => (b.load_rate_pct || 0) - (a.load_rate_pct || 0))[0]
  const ordersForFilter = orders || []
  const centers = master?.work_centers || []

  return (
    <div className="page overview-page">
      <div className="overview-topline">
        <div>
          <div className="eyebrow">交付总览 · {bootstrap?.state.name}</div>
          <h1>今天先处理什么？</h1>
          <p className="page-description">从到期、齐套、瓶颈和质量四个问题出发；每个数字都可下钻回单据与公式。</p>
        </div>
        <div className="filter-bar" aria-label="总览筛选">
          <div className="filter-title"><Search size={14} /> 筛选联动</div>
          <Input type="date" aria-label="开始日期" value={filters.date_from} onChange={(e) => setFilter('date_from', e.target.value)} />
          <span className="filter-dash">至</span>
          <Input type="date" aria-label="结束日期" value={filters.date_to} onChange={(e) => setFilter('date_to', e.target.value)} />
          <Select aria-label="订单" value={filters.order_id} onChange={(e) => setFilter('order_id', e.target.value)}>
            <option value="">全部订单</option>
            {ordersForFilter.map((o) => <option key={o.id} value={o.id}>{o.id} · {o.customer}</option>)}
          </Select>
          <Select aria-label="产线" value={filters.work_center} onChange={(e) => setFilter('work_center', e.target.value)}>
            <option value="">全部产线</option>
            {centers.map((wc) => <option key={wc.id} value={wc.id}>{wc.name}</option>)}
          </Select>
          <Select aria-label="计划版本" value={filters.plan_version} onChange={(e) => setFilter('plan_version', e.target.value)}>
            <option value="">当前已发布计划</option>
            <option value="none">不比较计划</option>
            {(scheduling?.plan_versions || []).map((p) => <option key={p.id} value={p.id}>{`V${String(p.version_no).padStart(2, '0')} · ${methodShort(p.method)} · ${p.id}`}</option>)}
          </Select>
          {hasFilters && <button className="link-btn" onClick={resetFilters}>清除筛选</button>}
        </div>
      </div>

      <div className="summary-hero">
        <div className="hero-main">
          <div className="hero-kicker"><span className="pulse-dot" /> 当前最需要行动</div>
          {topAlert ? (
            <>
              <h2>{topAlert.title}</h2>
              <p>{topAlert.evidence}</p>
              <div className="hero-actions">
                <Link to={topAlert.action_path} className="btn btn-primary btn-md">去处理 <ArrowRight size={15} /></Link>
                <button className="link-btn" onClick={() => setDrawer('alerts')}>查看全部 {alerts.length} 条风险 <ChevronRight size={14} /></button>
              </div>
              <div className="hero-closure"><ShieldCheck size={14} /> 关闭依据：{topAlert.closure_rule}</div>
            </>
          ) : (
            <>
              <h2>当前没有未处理风险</h2>
              <p>最新 MRP、库存批次、订单交期与在制工单都没有触发规则预警。</p>
              <div className="hero-actions"><Link to="/schedule" className="btn btn-primary btn-md">查看计划与瓶颈 <ArrowRight size={15} /></Link></div>
            </>
          )}
        </div>
        <div className="hero-facts">
          <div className="hero-fact">
            <span className="hero-fact-label">到期订单的实际按期足量</span>
            <strong>{delivery.due_orders ? `${delivery.on_time_in_full} / ${delivery.due_orders}` : '—'}</strong>
            <small>{delivery.due_orders ? `按期率 ${fmtPct(delivery.on_time_rate_pct)}` : `尚未到期 ${delivery.not_due_orders} 张，单列不计分母`}</small>
          </div>
          <div className="hero-fact">
            <span className="hero-fact-label">下一张交期</span>
            <strong>{nextDue ? fmtDate(nextDue.due_at, bootstrap!.state.timezone) : '—'}</strong>
            <small>{nextDue ? `${nextDue.order_id} · ${nextDue.customer}` : '当前没有确认订单'}</small>
          </div>
          <div className="hero-fact">
            <span className="hero-fact-label">当前计划版本</span>
            <strong>{summary.plan_version_id || '—'}</strong>
            <small>{equipment.plan_version_id ? `${methodShort(summary.filters.plan_version || '') || '已发布'} · 加权拖期 ${delivery.planned_weighted_tardiness ?? '—'} 分钟` : '尚无可比较计划'}</small>
          </div>
        </div>
      </div>

      {equipment.plan_version_id && hasFilters && (
        <div className="filter-active-note">总览已应用筛选；顶部“当前计划版本”仍显示所选版本。业务时钟为 {fmtDateTime(summary.business_at, bootstrap!.state.timezone)}。</div>
      )}

      <div className="metric-grid">
        <MetricCard
          className="metric-card-primary"
          title="订单按期足量交付率"
          value={delivery.due_orders ? fmtPct(delivery.on_time_rate_pct) : '—'}
          note={delivery.due_orders ? `${delivery.on_time_in_full} / ${delivery.due_orders} 张到期订单` : `${delivery.not_due_orders} 张订单尚未到期，单列`}
          extra={<div className="mini-compare"><span>计划达交 <b>{delivery.planned_due_orders ? fmtPct(delivery.planned_on_time_rate_pct) : '—'}</b></span><span>实际逾期 <b>{delivery.late_orders} 张</b></span></div>}
          icon={<PackageCheck size={20} />}
          tone="teal"
          onClick={() => setDrawer('delivery')}
        />
        <MetricCard
          title="工单齐套率"
          value={fmtPct(kitting.kitted_rate_pct)}
          note={`${kitting.kitted_work_orders} / ${kitting.open_work_orders} 张未关闭工单已领料或已预留覆盖`}
          extra={<div className="mini-compare"><span>数量覆盖率 <b>{fmtPct(kitting.coverage_rate_pct)}</b></span><span>待备料 <b>{kitting.open_work_orders - kitting.kitted_work_orders} 张</b></span></div>}
          icon={<Boxes size={19} />}
          tone="amber"
          onClick={() => setDrawer('kitting')}
        />
        <MetricCard
          title="计划加权总拖期"
          value={delivery.planned_weighted_tardiness === undefined ? '—' : `${fmtNum(delivery.planned_weighted_tardiness)} 分钟`}
          note={summary.plan_version_id ? `选自计划 ${summary.plan_version_id} · CP-SAT 目标值` : '尚无已发布计划'}
          extra={<div className="mini-compare"><span>计划按期 <b>{delivery.planned_due_orders ? `${delivery.planned_on_time}/${delivery.planned_due_orders}` : '—'}</b></span><span>到期订单 <b>{delivery.due_orders} 张</b></span></div>}
          icon={<CalendarClock size={19} />}
          tone="blue"
          onClick={() => setDrawer('delivery')}
        />
        <MetricCard
          title="首次完工检验合格率"
          value={quality.first_inspection_qty ? fmtPct(quality.first_pass_yield_pct) : '—'}
          note={quality.first_inspection_qty ? `${quality.first_inspection_pass_qty} / ${quality.first_inspection_qty} 件首检合格 · 复检不计分母` : '尚无已完成的完工首次检验'}
          extra={<div className="mini-compare"><span>返工 <b>{quality.rework_qty}</b> 件</span><span>待检 <b>{quality.pending_inspections}</b> 单</span></div>}
          icon={<ShieldCheck size={19} />}
          tone="purple"
          onClick={() => setDrawer('quality')}
        />
      </div>

      <div className="overview-grid">
        <Card className="panel delivery-panel">
          <SectionHead
            title="订单交付节奏"
            description="实际以截止交期累计合格发货为准；计划完工时间来自当前所选计划。"
            actions={<button className="link-btn" onClick={() => setDrawer('delivery')}>查看明细 <ChevronRight size={15} /></button>}
          />
          {delivery.rows.length === 0 ? <EmptyBlock title="当前筛选下没有订单">调整日期或清除筛选后再看。</EmptyBlock> : (
            <div className="table-wrap">
              <table className="data-table order-table">
                <thead><tr><th>订单 / 客户</th><th>交期</th><th>已发 / 总量</th><th>实际状态</th><th>计划完工</th><th /></tr></thead>
                <tbody>
                  {delivery.rows.map((row) => (
                    <tr key={row.order_id}>
                      <td><div className="cell-primary mono">{row.order_id}</div><div className="cell-sub">{row.customer}</div></td>
                      <td><div className="mono">{fmtDate(row.due_at, bootstrap!.state.timezone)}</div><div className="cell-sub">{row.not_due ? '尚未到期' : '已到期'}</div></td>
                      <td><div className="qty-cell"><b>{row.shipped_qty}</b><span>/ {row.total_qty}</span></div><div className={`thin-progress ${row.shipped_qty >= row.total_qty ? 'done' : ''}`}><i style={{ width: `${row.total_qty ? Math.min(100, row.shipped_qty / row.total_qty * 100) : 0}%` }} /></div></td>
                      <td>
                        {row.not_due ? <Badge tone="info">尚未到期</Badge> : row.actual_on_time ? <Badge tone="success">按期足量</Badge> : <Badge tone="danger">逾期 {row.lateness_min ?? '—'} 分</Badge>}
                      </td>
                      <td><div className="mono">{row.plan_completion_at ? fmtDateTime(row.plan_completion_at, bootstrap!.state.timezone) : '—'}</div>{row.plan_on_time !== undefined && <div className="cell-sub">{row.plan_on_time ? '计划内' : `拖期 ${row.planned_lateness_min ?? 0} 分`}</div>}</td>
                      <td><Link to={`/schedule?order=${row.order_id}`} className="row-link" title="在排程页按订单查看">排程 <ArrowRight size={13} /></Link></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>

        <Card className="panel bottleneck-panel">
          <SectionHead
            title="设备计划负荷"
            description="已发布计划的占用 ÷ 可用工作日历（已扣停机）。不是 OEE；没有实际开动、节拍和合格数量。"
            actions={<button className="link-btn" onClick={() => setDrawer('equipment_load')}>设备明细 <ChevronRight size={15} /></button>}
          />
          {equipment.rows.length === 0 ? <EmptyBlock title="尚无计划可看设备负荷">先在排程页试算并发布一版计划。</EmptyBlock> : (
            <>
              <div className="chart-meta"><span>单位：分钟</span><span>样本 {equipment.rows.length} 台设备</span><span>时间窗：计划时域{hasFilters ? ' ∩ 当前筛选' : ''}</span></div>
              <div className="load-bars">
                {equipment.rows.map((row) => <LoadBar key={row.machine_id} row={row} />)}
              </div>
              {constraintMachine && (
                <div className="chart-insight"><Gauge size={16} /><span>当前最高负荷：<b>{constraintMachine.machine_name}</b> · {fmtPct(constraintMachine.load_rate_pct)}（{constraintMachine.planned_min}/{constraintMachine.available_min} 分钟）</span></div>
              )}
            </>
          )}
        </Card>

        <Card className="panel risk-panel">
          <SectionHead title="风险队列" description="每条预警都带证据路径与关闭依据；处理后由规则自动消除。" actions={<button className="link-btn" onClick={() => setDrawer('alerts')}>全部 {alerts.length} 条 <ChevronRight size={15} /></button>} />
          {alerts.length === 0 ? <EmptyBlock title="当前没有规则预警">没有待确认缺料、逾期订单、冻结批次或待检阻塞。</EmptyBlock> : (
            <div className="risk-list">
              {alerts.slice(0, 4).map((alert) => (
                <div className={`risk-row risk-${alert.severity}`} key={alert.key}>
                  <div className="risk-dot" />
                  <div className="risk-copy">
                    <div className="risk-title"><strong>{alert.title}</strong><Badge tone={alert.severity === 'high' ? 'danger' : 'warn'}>{alert.severity === 'high' ? '高' : '中'}</Badge></div>
                    <p>{alert.evidence}</p>
                    <small>关闭依据：{alert.closure_rule}</small>
                  </div>
                  <Link to={alert.action_path} className="risk-go" title="前往处理">去处理 <ArrowRight size={13} /></Link>
                </div>
              ))}
            </div>
          )}
        </Card>

        <Card className="panel quality-panel">
          <SectionHead title="质量与现场" description="检验结果和库存异常均来自已登记的检验 / 库存流水。" actions={<Link to="/quality" className="link-btn">进入质量与追溯 <ChevronRight size={15} /></Link>} />
          <div className="mini-metrics">
            <MiniMetric label="可用库存" value={`${fmtNum(inventory.total_available_qty)} 件`} tone="normal" />
            <MiniMetric label="待检批次" value={`${inventory.quarantine_lot_count} 批 / ${fmtNum(inventory.quarantine_qty)} 件`} tone={inventory.quarantine_qty ? 'warn' : 'normal'} />
            <MiniMetric label="冻结批次" value={`${inventory.frozen_lot_count} 批 / ${fmtNum(inventory.frozen_qty)} 件`} tone={inventory.frozen_lot_count ? 'danger' : 'normal'} />
            <MiniMetric label="低于安全库存" value={`${inventory.below_safety_count} 项物料`} tone={inventory.below_safety_count ? 'warn' : 'normal'} />
          </div>
          <div className="quality-strip">
            <div><span>首次完工检验</span><strong>{quality.first_inspection_qty ? `${quality.first_inspection_pass_qty} / ${quality.first_inspection_qty}` : '—'}</strong><small>合格 / 检验数量（不含复检）</small></div>
            <div><span>返工数量</span><strong>{quality.rework_qty}</strong><small>复检通过后再入库，不重复计产</small></div>
            <div><span>待确认 MRP 建议</span><strong>{openSuggestions}</strong><small>{openSuggestions ? '需要人工转单或忽略' : '最新 MRP 没有待确认建议'}</small></div>
          </div>
          <div className="panel-links"><Link to="/materials" className="link-btn">查看物料与 MRP <ArrowRight size={14} /></Link><Link to="/execution" className="link-btn">进入工位执行 <ArrowRight size={14} /></Link></div>
        </Card>
      </div>

      {drawer && (
        <MetricDrawer metric={drawer} query={query} tz={bootstrap!.state.timezone} onClose={() => setDrawer(null)} />
      )}
    </div>
  )
}

function MetricCard({ title, value, note, extra, icon, tone, onClick, className = '' }: {
  title: string; value: string; note: ReactNode; extra?: ReactNode; icon: ReactNode; tone: string; onClick: () => void; className?: string
}) {
  return (
    <button type="button" className={`metric-card metric-${tone} ${className}`} onClick={onClick} title="点击下钻明细">
      <div className="metric-top"><span className="metric-icon">{icon}</span><span>{title}</span><ChevronRight size={15} /></div>
      <strong className="metric-value">{value}</strong>
      <span className="metric-note">{note}</span>
      {extra}
    </button>
  )
}

function LoadBar({ row }: { row: { machine_name: string; work_center_name: string; available_min: number; planned_min: number; load_rate_pct?: number; task_count: number } }) {
  const pct = Math.min(100, row.load_rate_pct || 0)
  return (
    <div className="load-row">
      <div className="load-label"><strong>{row.machine_name}</strong><span>{row.work_center_name} · {row.task_count} 个任务</span></div>
      <div className="load-track"><i style={{ width: `${Math.max(pct, row.planned_min > 0 ? 1.5 : 0)}%` }} /></div>
      <div className="load-value">{fmtPct(row.load_rate_pct)}<small>{row.planned_min}/{row.available_min} 分</small></div>
    </div>
  )
}

function MiniMetric({ label, value, tone }: { label: string; value: string; tone: string }) {
  return <div className={`mini-metric mini-${tone}`}><span>{label}</span><strong>{value}</strong></div>
}

function MetricDrawer({ metric, query, tz, onClose }: { metric: string; query: string; tz: string; onClose: () => void }) {
  const url = `/api/analytics/detail?metric=${metric}${query ? `&${query}` : ''}`
  const { data, loading, error, reload } = useLoad<DetailResponse>(() => api(url), [metric, query])
  const definition = data?.definitions?.find((d) => d.key === metric)
  return (
    <Drawer title={METRIC_TITLES[metric] || metric} eyebrow="可点击数字的来源 · 实时重算" onClose={onClose}>
      {loading && !data && <LoadingBlock />}
      {error && !data && <ErrorBlock message={error} onRetry={() => void reload()} />}
      {data && (
        <>
          {definition && (
            <div className="definition-box"><strong>{definition.label}</strong><p>{definition.definition}</p><dl><dt>分母</dt><dd>{definition.denominator}</dd><dt>时间窗</dt><dd>{definition.window}</dd></dl></div>
          )}
          <div className="filter-summary">{Object.entries(data.filters).filter(([, v]) => v).map(([k, v]) => <span key={k}>{k}: <b>{v}</b></span>)}</div>
          <DetailTable metric={metric} rows={data.rows} tz={tz} />
        </>
      )}
    </Drawer>
  )
}

function DetailTable({ metric, rows, tz }: { metric: string; rows: unknown[]; tz: string }) {
  if (!rows || rows.length === 0) return <EmptyBlock title="当前筛选下没有明细">调整筛选后再试。</EmptyBlock>
  if (metric === 'delivery') {
    return <div className="table-wrap"><table className="data-table"><thead><tr><th>订单</th><th>交期</th><th>已发/总量</th><th>到期</th><th>实际按期</th><th>计划完成</th><th>计划按期</th></tr></thead><tbody>{rows.map((x, i) => { const r = x as DeliveryRow; return <tr key={i}><td className="mono">{r.order_id}</td><td>{fmtDateTime(r.due_at, tz)}</td><td>{r.shipped_qty}/{r.total_qty}</td><td>{r.due ? '是' : '否（未到期）'}</td><td>{r.actual_on_time === undefined || r.actual_on_time === null ? '—' : r.actual_on_time ? '是' : `否（${r.lateness_min} 分）`}</td><td>{r.plan_completion_at || '—'}</td><td>{r.plan_on_time === undefined || r.plan_on_time === null ? '—' : r.plan_on_time ? '是' : '否'}</td></tr> })}</tbody></table></div>
  }
  if (metric === 'kitting') {
    return <div className="table-wrap"><table className="data-table"><thead><tr><th>工单</th><th>物料</th><th>状态</th><th>需求</th><th>已领</th><th>有效预留</th><th>缺口</th><th>覆盖</th></tr></thead><tbody>{rows.map((x, i) => { const r = x as AnalyticsSummary['kitting']['rows'][number]; return <tr key={i}><td className="mono">{r.work_order_id}</td><td>{r.item_name}</td><td>{r.status}</td><td>{r.qty_required}</td><td>{r.qty_issued}</td><td>{r.qty_reserved}</td><td>{r.qty_gap}</td><td>{fmtPct(r.coverage_pct)}</td></tr> })}</tbody></table></div>
  }
  if (metric === 'work_orders') {
    return <div className="table-wrap"><table className="data-table"><thead><tr><th>工单</th><th>订单</th><th>物料</th><th>状态</th><th>合格 / 已入库</th><th>工序进度</th></tr></thead><tbody>{rows.map((x, i) => { const r = x as AnalyticsSummary['work_orders']['rows'][number]; return <tr key={i}><td className="mono">{r.work_order_id}</td><td className="mono">{r.order_id}</td><td>{r.item_name}</td><td>{r.status}</td><td>{r.qualified_qty} / {r.received_qty}</td><td>{r.ops_done}/{r.ops_total}（{fmtPct(r.ops_pct)}）</td></tr> })}</tbody></table></div>
  }
  if (metric === 'equipment_load') {
    return <div className="table-wrap"><table className="data-table"><thead><tr><th>设备</th><th>产线</th><th>任务数</th><th>占用（分钟）</th><th>可用（分钟）</th><th>计划负荷</th></tr></thead><tbody>{rows.map((x, i) => { const r = x as AnalyticsSummary['equipment_load']['rows'][number]; return <tr key={i}><td>{r.machine_name}</td><td>{r.work_center_name}</td><td>{r.task_count}</td><td>{r.planned_min}</td><td>{r.available_min}</td><td>{fmtPct(r.load_rate_pct)}</td></tr> })}</tbody></table></div>
  }
  if (metric === 'quality') {
    return <div className="table-wrap"><table className="data-table"><thead><tr><th>检验单</th><th>类型</th><th>物料</th><th>状态</th><th>送检</th><th>合格</th><th>返工</th><th>拒收</th><th>判定时间</th></tr></thead><tbody>{rows.map((x, i) => { const r = x as AnalyticsSummary['quality']['rows'][number]; return <tr key={i}><td>#{r.inspection_id}</td><td>{r.kind === 'final' ? '首次完工' : r.kind === 'recheck' ? '返工复检' : '来料'} </td><td>{r.item_name || '—'}</td><td>{r.status}</td><td>{r.qty_inspected}</td><td>{r.qty_pass}</td><td>{r.qty_rework}</td><td>{r.qty_reject}</td><td>{r.inspected_at || '—'}</td></tr> })}</tbody></table></div>
  }
  if (metric === 'inventory') {
    return <div className="table-wrap"><table className="data-table"><thead><tr><th>类型</th><th>对象</th><th>数量</th><th>证据</th></tr></thead><tbody>{rows.map((x, i) => { const r = x as AnalyticsSummary['inventory']['rows'][number]; return <tr key={i}><td>{r.kind === 'frozen_lot' ? '冻结批次' : r.kind === 'quarantine' ? '待检' : '低于安全库存'}</td><td>{r.lot_code || r.item_name}</td><td>{r.qty}</td><td>{r.detail}</td></tr> })}</tbody></table></div>
  }
  if (metric === 'alerts') {
    return <div className="alert-detail-list">{rows.map((x, i) => { const a = x as AnalyticsSummary['alerts'][number]; return <div key={i} className="alert-detail"><Badge tone={a.severity === 'high' ? 'danger' : 'warn'}>{a.severity === 'high' ? '高' : '中'}</Badge><strong>{a.title}</strong><p>{a.evidence}</p><small>关闭依据：{a.closure_rule}</small><Link to={a.action_path} className="link-btn">前往处理 <ChevronRight size={14} /></Link></div> })}</div>
  }
  return <pre className="json-preview">{JSON.stringify(rows, null, 2)}</pre>
}
