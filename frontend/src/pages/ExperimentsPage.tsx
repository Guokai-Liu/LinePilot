import { useMemo, useState } from 'react'
import { AlertTriangle, ArrowDownRight, BarChart3, CheckCircle2, ChevronDown, Clock3, FlaskConical, Info, RefreshCw, Scale } from 'lucide-react'
import { api } from '../api'
import { useLoad } from '../hooks'
import { fmtDateTime, fmtNum, methodLabel, methodShort } from '../format'
import type { ExperimentData, ExperimentRow } from '../types'
import { Badge, Button, Card, EmptyBlock, ErrorBlock, InlineNotice, LoadingBlock, SectionHead, Select } from '../ui'

const METHOD_COLORS: Record<string, string> = { fcfs: '#64748b', edd: '#4a7fbd', spt: '#2e8b83', cpsat: '#c08b2f' }
const METHOD_ORDER = ['fcfs', 'edd', 'spt', 'cpsat']
const SCENARIO_LABEL: Record<string, string> = { normal: '正常', urgent: '急单', downtime: '停机', material_delay: '来料延期' }
const SCENARIO_ORDER = ['normal', 'urgent', 'downtime', 'material_delay']

function mean(values: number[]): number | null {
  if (values.length === 0) return null
  return values.reduce((a, b) => a + b, 0) / values.length
}

function fmtMaybeNum(v: number | null | undefined, digits = 1): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—'
  return digits === 0 ? fmtNum(Math.round(v)) : v.toFixed(digits)
}

export default function ExperimentsPage() {
  const { data, loading, error, reload } = useLoad<ExperimentData>(() => api('/api/experiments'), [])
  const [scenario, setScenario] = useState('all')
  const [method, setMethod] = useState('all')
  const [showInfeasibleOnly, setShowInfeasibleOnly] = useState(false)

  const rows = data?.rows || []
  const filteredRows = useMemo(() => rows.filter((r) => {
    if (scenario !== 'all' && r.scenario !== scenario) return false
    if (method !== 'all' && r.method !== method) return false
    if (showInfeasibleOnly && r.feasible) return false
    return true
  }), [rows, scenario, method, showInfeasibleOnly])

  const chart = useMemo(() => {
    const out: { scenario: string; label: string; bars: { method: string; value: number | null; n: number; feasible: number }[] }[] = []
    for (const sc of SCENARIO_ORDER) {
      if (scenario !== 'all' && sc !== scenario) continue
      const methods = METHOD_ORDER.filter((m) => method === 'all' || m === method)
      out.push({
        scenario: sc, label: SCENARIO_LABEL[sc] || sc,
        bars: methods.map((m) => {
          const subset = rows.filter((r) => r.scenario === sc && r.method === m)
          const complete = subset.filter((r) => r.feasible && typeof r.weighted_tardiness === 'number')
          return { method: m, value: mean(complete.map((r) => r.weighted_tardiness as number)), n: subset.length, feasible: subset.filter((r) => r.feasible).length }
        }),
      })
    }
    return out
  }, [rows, scenario, method])

  const stats = useMemo(() => {
    const instances = new Map<string, Map<string, ExperimentRow>>()
    rows.forEach((r) => {
      const m = instances.get(r.instance_id) || new Map<string, ExperimentRow>()
      m.set(r.method, r)
      instances.set(r.instance_id, m)
    })
    let allFull = 0
    let cpsatOptimal = 0
    let cpsatFull = 0
    let tie = 0
    let win = 0
    let loss = 0
    let comparable = 0
    instances.forEach((byMethod) => {
      const allFeasible = METHOD_ORDER.every((m) => byMethod.get(m)?.feasible)
      if (allFeasible) allFull++
      const cp = byMethod.get('cpsat')
      if (cp?.feasible) {
        cpsatFull++
        if (cp.optimal) cpsatOptimal++
        if (typeof cp.weighted_tardiness === 'number') {
          const heus = METHOD_ORDER.filter((m) => m !== 'cpsat').map((m) => byMethod.get(m)).filter((x): x is ExperimentRow => !!x && x.feasible && typeof x.weighted_tardiness === 'number')
          if (heus.length) {
            comparable++
            const best = Math.min(...heus.map((h) => h.weighted_tardiness as number))
            if (best < cp.weighted_tardiness) win++
            else if (best === cp.weighted_tardiness) tie++
            else loss++
          }
        }
      }
    })
    const timeout = rows.filter((r) => r.status === 'TIMEOUT_NO_SOLUTION').length
    const infeasible = rows.filter((r) => r.status === 'INFEASIBLE').length
    const errors = rows.filter((r) => r.status === 'ERROR').length
    const heuristicFailed = rows.filter((r) => r.status === 'HEURISTIC_FAILED').length
    return { instances: instances.size, allFull, cpsatOptimal, cpsatFull, tie, win, loss, comparable, timeout, infeasible, errors, heuristicFailed }
  }, [rows])

  if (loading && !data) return <div className="page"><LoadingBlock label="正在读取本地配对实验数据…" /></div>
  if (error && !data) return (
    <div className="page">
      <ErrorBlock message={error} onRetry={() => void reload()} />
      <Card className="panel"><EmptyBlock title="实验尚未生成"><p>在项目根目录运行 <code>make benchmark</code>（或 <code>python3 scripts/run_benchmark.py</code>）；结果会写入 fixtures/benchmark/results.json。</p></EmptyBlock></Card>
    </div>
  )
  if (!data) return null

  const maxValue = Math.max(1, ...chart.flatMap((g) => g.bars.map((b) => b.value || 0)))
  const meta = data.meta || {}
  const edgeCases = data.edge_cases || []

  return (
    <div className="page experiments-page">
      <header className="page-intro">
        <div>
          <div className="eyebrow">配对对照实验 · 同输入 / 同约束 / 同预算</div>
          <h1>不用挑一个最好看的种子。</h1>
          <p className="page-description">每个场景 3 个固定种子，每个快照跑四种方法；结果全部保留，包括打平、超时、不可行与失败。所有数据均为本地合成仿真，不是实厂收益。</p>
        </div>
        <div className="page-actions"><Button variant="secondary" icon={<RefreshCw size={15} />} onClick={() => void reload()}>重新读取结果</Button></div>
      </header>

      <Card className="panel experiment-meta">
        <div className="meta-item"><span>样本量</span><strong>{stats.instances} 快照 × {meta.methods?.length || 4} 方法 = {rows.length} 行</strong><small>4 类场景 × 3 固定种子；不筛选、不追加剧型</small></div>
        <div className="meta-item"><span>求解预算</span><strong>{meta.solver_budget_sec ?? '—'} 秒 / CP-SAT</strong><small>workers {meta.workers ?? '—'} · random seed {meta.random_seed ?? '—'}</small></div>
        <div className="meta-item"><span>时间与单位</span><strong>分钟 · 从场景时点起</strong><small>固定 2027-03-01 08:00 (+08:00) · 14 天时域</small></div>
        <div className="meta-item"><span>环境</span><strong>{meta.ortools_version ? `OR-Tools ${meta.ortools_version}` : '—'}</strong><small>{meta.hardware || meta.os || '本机'} · Python {meta.python_version || '—'}</small></div>
        <div className="meta-item meta-wide"><span>结果文件</span><strong>fixtures/benchmark/results.json</strong><small>生成于 {meta.generated_at ? fmtDateTime(meta.generated_at, 'Asia/Shanghai') : '—'} · 原始输入快照与 SHA-256 在 manifest.json / snapshots/ · 复跑：<code>make benchmark</code></small></div>
      </Card>

      <InlineNotice tone="warn" title="读图约束">
        加权总拖期越低越好，单位是“权重 × 拖期分钟”，不是金额或企业收益；每张图只展示完整可行结果的平均值，样本量标在图上。未可行 / 超时 / 错误数量单列，不以 0 冒充。未出现规则胜出时不会写“提升”。
      </InlineNotice>

      <Card className="panel experiment-chart-panel">
        <SectionHead title="平均加权总拖期 · 按场景 × 方法" description="越低越好 · 均值按完整可行快照计算，n 标注在每个柱上；数值标签为加权分钟。时间窗：2027-03-01 08:00 (+08:00) 起，固定 14 天时域。"
          actions={<div className="chart-actions"><Select aria-label="实验场景" value={scenario} onChange={(e) => setScenario(e.target.value)}><option value="all">全部场景</option>{SCENARIO_ORDER.map((s) => <option key={s} value={s}>{SCENARIO_LABEL[s]}</option>)}</Select><Select aria-label="排程方法" value={method} onChange={(e) => setMethod(e.target.value)}><option value="all">全部方法</option>{METHOD_ORDER.map((m) => <option key={m} value={m}>{methodLabel(m)}</option>)}</Select></div>} />
        <div className="chart-legend">{METHOD_ORDER.map((m) => <span key={m}><i style={{ background: METHOD_COLORS[m] }} />{methodShort(m)} · {methodLabel(m).split(' · ')[1]}</span>)}</div>
        {chart.length === 0 ? <EmptyBlock title="当前筛选下无结果" /> : (
          <div className="bar-chart" role="img" aria-label="各场景各方法平均加权总拖期柱状图">
            {chart.map((g) => (
              <div className="bar-group" key={g.scenario}>
                <div className="bar-area">
                  {g.bars.map((b) => {
                    const height = b.value === null ? 0 : Math.max(2, b.value / maxValue * 150)
                    return <div className="bar-col" key={b.method} title={`${g.label} · ${methodLabel(b.method)}：平均 ${b.value === null ? '无完整可行样本' : `${fmtMaybeNum(b.value)} 加权分钟`}（完整可行 ${b.feasible}/${b.n}）`}><span className="bar-value">{b.value === null ? '—' : fmtMaybeNum(b.value)}</span><i className={`bar-fill ${b.value === null ? 'missing' : ''}`} style={{ height: b.value === null ? 4 : height, background: METHOD_COLORS[b.method] }} /><span className="bar-n">n={b.n} · 可行 {b.feasible}</span></div>
                  })}
                </div>
                <strong>{g.label}</strong>
                <small>{g.bars.reduce((n, b) => n + b.n, 0)} 条结果</small>
              </div>
            ))}
          </div>
        )}
        <div className="chart-meta"><span>指标方向：越低越好</span><span>单位：加权分钟</span><span>场景样本：每类 3 快照</span><span>时间窗：2027-03-01 08:00 +08:00 起（分钟 0）</span><span>明细入口：下方全量结果表 / fixtures/benchmark/results.csv</span></div>
      </Card>

      <div className="experiment-summary-grid">
        <Card className="panel exp-stat"><span>全部四种方法均得到完整可行解的快照</span><strong>{stats.allFull} / {stats.instances}</strong><small>完整可行 = 所有验证通过的分配覆盖全部任务</small></Card>
        <Card className="panel exp-stat"><span>CP-SAT 给出“已证明最优”的快照</span><strong>{stats.cpsatOptimal} / {stats.cpsatFull}</strong><small>超时无解 {stats.timeout} · 不可行 {stats.infeasible} · 错误 {stats.errors} · 启发式未排全 {stats.heuristicFailed}</small></Card>
        <Card className="panel exp-stat"><span>简单规则 vs CP-SAT（相等/胜/负）</span><strong>{stats.tie} / {stats.win} / {stats.loss}</strong><small>在 {stats.comparable} 个可比实例上按最佳简单规则与 CP-SAT 的加权总拖期比较；零分母不写提升率</small></Card>
      </div>

      <Card className="panel experiments-detail-panel" id="benchmark-detail">
        <SectionHead title={`全量结果表 · ${filteredRows.length} / ${rows.length} 行`} description="不隐藏不利结果；空值代表不可行 / 未排全 / 超时无解。变化任务数相对同一快照的 FCFS 分配计算（相同机器与起止即 0）。" actions={<label className="check-label"><input type="checkbox" checked={showInfeasibleOnly} onChange={(e) => setShowInfeasibleOnly(e.target.checked)} /><span>只看未完整可行</span></label>} />
        <div className="table-wrap experiment-table-wrap">
          <table className="data-table experiment-table">
            <thead><tr><th>实例</th><th>场景 / 种子</th><th>方法</th><th>订单/任务</th><th>可行 / 状态</th><th>加权总拖期</th><th>最大完工</th><th>按期订单</th><th>求解 ms</th><th>变化任务</th><th>gap</th></tr></thead>
            <tbody>
              {filteredRows.map((r, i) => (
                <tr key={`${r.instance_id}-${r.method}-${i}`} className={!r.feasible ? 'row-danger' : ''}>
                  <td className="mono">{r.instance_id}</td>
                  <td>{SCENARIO_LABEL[r.scenario] || r.scenario} / {r.seed}</td>
                  <td><span className="method-chip"><i style={{ background: METHOD_COLORS[r.method] }} />{methodShort(r.method)}</span></td>
                  <td>{r.orders} / {r.tasks}</td>
                  <td><Badge tone={r.status === 'OPTIMAL' ? 'success' : r.feasible ? 'info' : 'danger'}>{r.status === 'OPTIMAL' ? '最优' : r.feasible ? '可行' : r.status === 'INFEASIBLE' ? '不可行' : r.status === 'TIMEOUT_NO_SOLUTION' ? '超时无解' : r.status === 'HEURISTIC_FAILED' ? '未排全' : r.status}</Badge></td>
                  <td className="num">{r.weighted_tardiness === null || r.weighted_tardiness === undefined ? '—' : fmtNum(r.weighted_tardiness)}</td>
                  <td className="num">{r.makespan === null || r.makespan === undefined ? '—' : fmtNum(r.makespan)}</td>
                  <td className="num">{r.on_time_orders === null || r.on_time_orders === undefined ? '—' : `${r.on_time_orders}/${r.orders}`}</td>
                  <td className="num">{fmtNum(r.solve_ms)}</td>
                  <td className="num">{r.changed_tasks === null || r.changed_tasks === undefined ? '—' : fmtNum(r.changed_tasks)}</td>
                  <td className="num">{r.gap_pct === null || r.gap_pct === undefined ? '—' : `${fmtMaybeNum(r.gap_pct)}%`}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>

      {edgeCases.length > 0 && (
        <Card className="panel edge-cases-panel">
          <SectionHead title="两种“不行”不是一回事" description="“不可行”表示约束下不存在可行排程；“可行但不可能准时”表示可排但最优拖期仍大于 0。图中状态由求解器返回，不用人工标签替代。" />
          <div className="edge-grid">
            {edgeCases.map((e) => <div className={`edge-card edge-${e.feasible ? 'late' : 'infeasible'}`} key={e.id}><div><AlertTriangle size={17} /><strong>{e.label}</strong><Badge tone={e.feasible ? 'warn' : 'danger'}>{e.feasible ? '可行但不可能准时' : '不可行'}</Badge></div><p>{e.note || ''}</p><dl><dt>CP-SAT 状态</dt><dd>{e.status}</dd><dt>可行</dt><dd>{e.feasible ? '是' : '否'}</dd><dt>加权总拖期</dt><dd>{e.weighted_tardiness === null || e.weighted_tardiness === undefined ? '—' : `${e.weighted_tardiness} 分钟`}</dd><dt>任务数</dt><dd>{e.task_count ?? '—'}</dd></dl></div>)}
          </div>
        </Card>
      )}

      <Card className="panel policy-card">
        <SectionHead title="实验口径与限制" />
        <div className="experiment-policy-grid">
          <div><h3>固定条件</h3><ul><li>同一快照、同一 14 天时域、同一班次与停机、同一锁定工序与物料就绪；四种方法只改启发式/求解策略。</li><li>CP-SAT 目标为字典序（加权总拖期，最大完工时间）；启发式按 FCFS / EDD / SPT 列表顺序排入最早可放窗口。</li><li>CP-SAT 单线程、固定随机种子、固定预算；超时且无解记 TIMEOUT_NO_SOLUTION，不混入可行行。</li><li>每个场景 3 个固定种子形成独立快照；急单、停机、来料延期在独立新数据库中重复相同扰动。</li></ul></div>
          <div><h3>已知边界</h3><ul><li>这是单厂小规模合成仿真，不是实厂试点，不得写成生产收益、成本节省或 OEE 提升。</li><li>基准假设不换型、不抢占、整批工序；工时来自虚构路线，不包含人员、刀具、缓存与运输约束。</li><li>结果来自本机 CPU 与单次固定预算；不同硬件/线程数/版本可能改变超时状态。</li><li>“CP-SAT 最优”只对给定快照和模型成立；不能外推到所有生产场景。</li></ul></div>
        </div>
        <div className="experiment-files"><code>fixtures/benchmark/snapshots/*.json</code><code>fixtures/benchmark/manifest.json</code><code>fixtures/benchmark/results.csv</code><code>fixtures/benchmark/results.json</code><code>fixtures/benchmark/README.md</code></div>
      </Card>
    </div>
  )
}
