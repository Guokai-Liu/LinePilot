import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { ArrowRight, Building2, ChevronRight, Factory, FlaskConical, ShoppingCart, UploadCloud } from 'lucide-react'
import { api, errorText, post } from '../api'
import { useApp } from '../app-context'
import { useLoad } from '../hooks'
import { Badge, Button, Card, InlineNotice, PageIntro as Intro, SectionHead } from '../ui'

interface Capability { key: string; label: string; ready: boolean; missing?: string[]; reason?: string; can_run?: boolean }
interface Ws { id: string; name: string; description: string; template: string; created_at: string; created_by: string; archived: boolean; head_version_id: string; version_count: number; domain?: string; capabilities?: Capability[] }
interface Job { id: string; workspace_id: string; kind: string; state: string; created_at: string; progress?: number; error_message?: string }

function domainLabel(d?: string) { return d === 'sales' ? '销售补货' : d === 'manufacturing' ? '制造装配' : d === 'mixed' ? '混合' : '空白 / 待导入' }
function templateLabel(t: string) { return t === 'demo_sales' ? '销售示例' : t === 'demo_factory' || t === 'demo_manufacturing' ? '工厂示例' : '上传 / 空白' }

export default function LabHomePage() {
  const navigate = useNavigate()
  const { toast } = useApp()
  const [busy, setBusy] = useState('')
  const { data, loading, error, reload } = useLoad<{ workspaces: Ws[] }>(() => api('/api/v2/workspaces'), [])
  const { data: jobData } = useLoad<{ jobs: Job[] }>(() => api('/api/v2/jobs?limit=6'), [])
  const workspaces = data?.workspaces || []
  const jobs = jobData?.jobs || []

  async function createDemo(template: 'demo_sales' | 'demo_factory') {
    setBusy(template)
    try {
      const res = await post<{ workspace: Ws }>('/api/v2/workspaces', {
        name: template === 'demo_sales' ? '体验销售补货' : '体验示例工厂',
        description: template === 'demo_sales' ? '合成销售历史 / 库存 / 在途，用于补货与风险演示' : '合成 BOM、设备、班次与订单，用于有限产能演示',
        template,
      })
      toast.success('示例工作区已创建（数据全部合成），不改 V1 执行账')
      navigate(`/lab/ws/${res.workspace.id}`)
    } catch (e) { toast.error(e) } finally { setBusy('') }
  }

  return (
    <div className="page lab-home">
      <Intro eyebrow="企业运营仿真 · 智能决策实验室" title="从一份自己的数据，到一条可复核的决策。"
        description="制造和销售补货共用一条数据与决策链：导入原始 CSV/XLSX → 确认字段、时间与单位 → 版本化假设 → 预测、净需求、排程、SimPy 仿真与风险 → 引用可查的报告。全部本地离线；不调用真实模型或 Embedding。" />
      <div className="lab-cta-grid">
        <Link to="/lab/import" className="lab-cta lab-cta-primary">
          <span className="lab-cta-icon"><UploadCloud size={26} /></span>
          <div><div className="lab-cta-kicker">空白开始</div><strong>导入我的数据</strong><p>CSV / XLSX / Markdown；先预览、确认映射、再原子提交。不用预置样例。</p></div>
          <ArrowRight size={20} />
        </Link>
        <button type="button" className="lab-cta" onClick={() => void createDemo('demo_factory')} disabled={busy !== ''}>
          <span className="lab-cta-icon"><Factory size={26} /></span>
          <div><div className="lab-cta-kicker">明确选择示例</div><strong>体验示例工厂</strong><p>BOM、工艺、设备、班次、订单与 IC 在途；看缺料、净需求与排程后果。</p></div>
          <ArrowRight size={20} />
        </button>
        <button type="button" className="lab-cta" onClick={() => void createDemo('demo_sales')} disabled={busy !== ''}>
          <span className="lab-cta-icon"><ShoppingCart size={26} /></span>
          <div><div className="lab-cta-kicker">明确选择示例</div><strong>体验销售补货</strong><p>历史销量、库存、在途与提前期；看日均、保护期、整箱与预算。</p></div>
          <ArrowRight size={20} />
        </button>
      </div>
      <InlineNotice tone="info" title="边界先说清"><span>示例数据仅在点击后创建；空白工作区不会混入示例数据。仿真、分支与报告不写 V1 订单/库存/排程执行账。真实模型、外部 Embedding 与云调用均为 0。</span></InlineNotice>

      <div className="lab-two-col">
        <Card className="panel">
          <SectionHead title="最近工作区" description="每个工作区有独立的数据版本、分支、任务与事件；点击继续。"
            actions={<Button size="sm" onClick={() => void reload()} loading={loading}>刷新</Button>} />
          {error && <div className="inline-error">{error}</div>}
          {!loading && workspaces.length === 0 && <div className="lab-empty"><Building2 size={22} /><strong>还没有工作区</strong><p>从上面的「导入我的数据」开始，或体验一个合成示例。示例不会写入你的空白空间。</p></div>}
          <div className="lab-ws-list">
            {workspaces.map((w) => (
              <Link key={w.id} to={`/lab/ws/${w.id}`} className={`lab-ws-row ${w.archived ? 'is-archived' : ''}`}>
                <div className="lab-ws-main">
                  <div className="lab-ws-title"><strong>{w.name}</strong>{w.archived && <Badge tone="neutral">已归档</Badge>}<Badge tone="info">{templateLabel(w.template)}</Badge></div>
                  <div className="lab-ws-meta"><span>{w.id.slice(0, 18)}</span><span>{w.version_count} 个版本</span><span>{domainLabel(w.domain)}</span><span>{w.created_at.slice(0, 16).replace('T', ' ')} UTC</span></div>
                  {w.description && <p>{w.description}</p>}
                </div>
                <div className="lab-ws-chips">{(w.capabilities || []).map((c) => <Badge key={c.key} tone={c.ready ? 'success' : 'neutral'}>{c.label}：{c.ready ? '可算' : '缺资料'}</Badge>)}</div>
                <ChevronRight size={18} />
              </Link>
            ))}
          </div>
        </Card>
        <Card className="panel">
          <SectionHead title="最近任务" description="Go 持久任务账：排队 → 运行 → 结果；取消、重试与恢复都有状态。"
            actions={<Link className="link-btn" to="/agent">Agent 决策 <ArrowRight size={13} /></Link>} />
          {jobs.length === 0 && <p className="muted-line">还没有运行。进入工作区后的预测、补货、仿真会出现在这里。</p>}
          <div className="lab-job-list">
            {jobs.slice(0, 6).map((j) => (
              <div key={j.id} className="lab-job-row">
                <span className={`lab-job-dot state-${j.state}`} />
                <div><strong>{j.kind}</strong><small>{j.workspace_id.slice(0, 22)} · {j.id.slice(-8)}</small></div>
                <Badge tone={j.state === 'succeeded' ? 'success' : j.state === 'failed' || j.state === 'cancelled' ? 'warn' : 'info'}>{j.state}</Badge>
              </div>
            ))}
          </div>
          <div className="lab-boundary">
            <FlaskConical size={16} />
            <p><strong>真实引擎，明确边界：</strong>OR-Tools CP-SAT 用于排程；SimPy 用于离散事件（不是动画）；“离线规则”只解析意图和模板，不冒充 LLM。实际模型调用数 = 0。</p>
          </div>
        </Card>
      </div>
      <p className="lab-footnote">LinePilot V5 · 输入可以导入，答案只用于你的本地工作区 · 页面与指标均来自本机受控计算。</p>
    </div>
  )
}
