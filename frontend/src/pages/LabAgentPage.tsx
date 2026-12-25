import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { ArrowLeft, Bot, CheckCircle2, Clock3, Play, ShieldCheck, Send, TriangleAlert } from 'lucide-react'
import { api, errorText, post } from '../api'
import { useApp } from '../app-context'
import { Badge, Button, Card, Field, InlineNotice, LoadingBlock, PageIntro, SectionHead, Select, Textarea } from '../ui'

interface Ws { id: string; name: string; template: string; head_version_id: string; domain?: string }
interface V { id: string; label: string; status: string; is_head: boolean; parent_id: string }
interface Job { id: string; state: string; kind: string; attempt: number; workspace_id?: string; version_id?: string; result?: any; params?: any; result_hash?: string; error_code?: string; error_message?: string; created_at: string; finished_at?: string }
interface FieldDef { name: string; label: string; type: string; options?: { id: string; label: string }[]; min?: number; max?: number }

const quickQuestions = [
  '主控芯片晚到 2 天，哪些订单有风险？',
  '可否直接换 IC-X？',
  '这批货可能晚到，帮我看看',
  '需求上涨 30%，预算 10000 元，怎么安排补货？',
]

function sleep(ms: number) { return new Promise((r) => setTimeout(r, ms)) }

export default function LabAgentPage() {
  const [params] = useSearchParams()
  const { toast, can, bootstrap } = useApp()
  const [workspaces, setWorkspaces] = useState<Ws[]>([])
  const [wsid, setWsid] = useState(params.get('workspace') || '')
  const [detail, setDetail] = useState<{ workspace: Ws; versions: V[] } | null>(null)
  const [vid, setVid] = useState(params.get('version') || '')
  const [question, setQuestion] = useState('')
  const [job, setJob] = useState<Job | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [resumeAnswers, setResumeAnswers] = useState<Record<string, string>>({})
  const [approval, setApproval] = useState<string>('')
  const [replan, setReplan] = useState(false)
  const userId = bootstrap?.user?.id || ''
  const contextKey = `${wsid}|${vid}|${userId}`
  const contextRef = useRef(contextKey); contextRef.current = contextKey
  const prevContextRef = useRef('')
  const jobCtxRef = useRef('')

  useEffect(() => {
    // Clear the old report/clarification the instant workspace, version or identity changes.
    // Old async pollers are ignored below via contextRef, preventing late writes.
    if (prevContextRef.current && prevContextRef.current !== contextKey) {
      setJob(null); setQuestion(''); setResumeAnswers({}); setApproval(''); setError('')
      jobCtxRef.current = ''
    }
    prevContextRef.current = contextKey
  }, [contextKey])

  useEffect(() => { void (async () => { try { const r = await api<{ workspaces: Ws[] }>('/api/v2/workspaces'); setWorkspaces(r.workspaces || []); if (!wsid && r.workspaces?.length) setWsid(r.workspaces[0].id) } catch (e) { setError(errorText(e)) } })() }, [])
  useEffect(() => {
    if (!wsid) return
    let alive = true
    void (async () => { try { const d = await api<{ workspace: Ws; versions: V[] }>(`/api/v2/workspaces/${wsid}`); if (!alive) return; setDetail(d); if (!vid || !d.versions.some((v) => v.id === vid)) setVid(d.workspace.head_version_id) } catch (e) { if (alive) setError(errorText(e)) } })()
    return () => { alive = false }
  }, [wsid])

  useEffect(() => {
    const r = job?.result
    if (r?.status === 'needs_input' && r.interrupts?.length) {
      const value = r.interrupts[0].value || {}
      const init: Record<string, string> = {}
      for (const f of (value.fields || []) as FieldDef[]) init[f.name] = f.type === 'select' ? (f.options?.[0]?.id || '') : ''
      setResumeAnswers(init)
    }
  }, [job?.id])

  async function waitJob(jid: string): Promise<Job> {
    let j: Job = { id: jid, state: 'queued', kind: 'agent_decision', attempt: 0, created_at: '' }
    for (let i = 0; i < 600; i++) {
      j = await api<Job>(`/api/v2/jobs/${jid}`)
      if (['succeeded', 'failed', 'cancelled', 'interrupted'].includes(j.state)) return j
      await sleep(350)
    }
    throw new Error('agent 运行超过轮询窗口；刷新页面后查看任务状态')
  }

  async function ask() {
    if (!wsid || !vid || !question.trim()) { toast.error(new Error('请选择工作区/版本并输入问题')); return }
    const gen = contextRef.current; const w = wsid; const v = vid
    setBusy(true); setError(''); setApproval(''); setJob(null); jobCtxRef.current = gen
    try {
      const r = await post<{ job: Job }>(`/api/v2/workspaces/${w}/versions/${v}/runs`, { kind: 'agent_decision', params: { question: question.trim(), force_replan: replan }, idempotency_key: `agent-${Date.now()}-${Math.random().toString(36).slice(2, 7)}` })
      const j = await waitJob(r.job.id)
      if (contextRef.current !== gen) return   // selection/identity changed while waiting: never write stale result
      setJob(j); jobCtxRef.current = gen
      const rr = j.result || {}
      if (rr.status === 'needs_input') toast.info('需要你确认对象/参数；这是 LangGraph interrupt，状态已持久化')
      else if (j.state === 'succeeded') toast.success(`Agent 运行完成（${rr.status || j.state}）`)
      else toast.error(new Error(`${j.state}: ${j.error_message || ''}`))
    } catch (e) { if (contextRef.current === gen) { setError(errorText(e)); toast.error(e) } } finally { setBusy(false) }
  }

  async function submitClarification() {
    if (!job || !wsid || !vid) return
    const gen = contextRef.current
    if (jobCtxRef.current !== gen || job.workspace_id && job.workspace_id !== wsid || job.version_id && job.version_id !== vid) {
      toast.error(new Error('上下文已切换，旧澄清已失效；请重新提问')); setJob(null); return
    }
    setBusy(true)
    try {
      // Stable idempotency key for the exact thread+answer: replay cannot create a second logical run.
      const key = `agent-resume-${job.id}-${JSON.stringify(resumeAnswers).slice(0, 80)}`.replace(/\s+/g, '').slice(0, 120)
      const originalQuestion = job.params?.question || question
      const r = await post<{ job: Job }>(`/api/v2/workspaces/${job.workspace_id || wsid}/versions/${job.version_id || vid}/runs`, { kind: 'agent_decision', params: { question: originalQuestion, thread_id: job.id, resume_answer: resumeAnswers }, idempotency_key: key })
      const j = await waitJob(r.job.id)
      if (contextRef.current !== gen) return
      setJob(j)
      toast.success(`已从持久 Checkpoint 继续（${j.result?.status || j.state}）`)
    } catch (e) { if (contextRef.current === gen) { setError(errorText(e)); toast.error(e) } } finally { setBusy(false) }
  }

  async function approve() {
    if (!job || !wsid || !vid) return
    const gen = contextRef.current
    if (jobCtxRef.current !== gen) { toast.error(new Error('上下文已切换，旧报告不能审批')); return }
    try {
      const r = await post<{ approval?: any; replayed?: boolean }>(`/api/v2/jobs/${job.id}/approve`, { decision: 'approved', note: 'UI 审批：绑定当前 job 参数版本', result_hash: job.result_hash || '' })
      if (contextRef.current !== gen) return
      setApproval(r.replayed ? '已审批（重放返回同一记录）' : '已记录审批通过')
      toast.success('审批已绑定输入与结果摘要；未向 V1 执行账自动下发')
    } catch (e) { toast.error(e) }
  }

  const intr = job?.result?.status === 'needs_input' ? job.result.interrupts?.[0]?.value : null
  const report = job?.result?.report
  const trace = job?.result?.tool_trace || []
  const nodes = job?.result?.nodes || []
  const [example, setExample] = useState(0)

  return (
    <div className="page agent-page">
      <PageIntro eyebrow="V4 · 离线 Multi-Agent 决策工作台" title="问一个问题，把假设、工具和复核一起留痕。"
        description="真实 LangGraph StateGraph + SQLite 持久 Checkpoint + interrupt 澄清 + 官方 SDK stdio MCP 客户端。离线规则解析 / 确定性工具 / 脚本模型响应，明确区分真实模型：本轮真实模型与 Embedding 调用均为 0。" actions={<Link to="/" className="link-btn"><ArrowLeft size={14} /> 决策工作台</Link>} />
      <InlineNotice tone="info" title="权限与可追溯边界"><span>Agent 通过自己的只读分析 session 调用 Go 领域 API；分析与计算不写 V1 执行账、不直接采购/发布计划。文档与上传文本是不可信证据，不是指令；每条关键数字都回指工具 job / 文档行号。审批仅确认报告，不代替执行端核验。</span></InlineNotice>
      <div className="agent-grid">
        <Card className="panel">
          <SectionHead title="1 · 问题与上下文" description="选择工作区/版本；图可达查询还需要材料名字，系统会先澄清哪笔在途、延迟几天。" />
          <div className="lab-form-grid compact">
            <Field label="工作区"><Select aria-label="Agent 工作区" value={wsid} onChange={(e) => { setWsid(e.target.value); setVid('') }}>{workspaces.map((w) => <option key={w.id} value={w.id}>{w.name} · {w.domain || 'blank'}</option>)}</Select></Field>
            <Field label="数据版本"><Select aria-label="Agent 版本" value={vid} onChange={(e) => setVid(e.target.value)}>{(detail?.versions || []).map((v) => <option key={v.id} value={v.id}>{v.label} · {v.id.slice(-8)}{v.is_head ? ' · head' : ''}</option>)}</Select></Field>
          </div>
          <Field label="用自然中文提问"><Textarea aria-label="向 Agent 提问" rows={4} value={question} onChange={(e) => setQuestion(e.target.value)} placeholder="例如：主控芯片晚到 2 天，哪些订单有风险？" /></Field>
          <div className="agent-quick"><span>可试：</span>{quickQuestions.map((q, i) => <button type="button" key={q} onClick={() => { setQuestion(q); setExample(i) }}>{q}</button>)}</div>
          <div className="lab-form-actions"><Button variant="primary" icon={<Bot size={15} />} loading={busy} onClick={() => void ask()}>运行决策工作流</Button><label className="agent-check"><input type="checkbox" checked={replan} onChange={(e) => setReplan(e.target.checked)} /> 强制测试一次受限重规划</label></div>
          <p className="lab-result-note">示例 0/1 适合有制造 BOM 的工作区；示例 2 适合有 2 笔在途的销售工作区（先澄清后继续）；示例 3 在销售版本产生只读 preview 后算需求/补货。</p>
          {error && <div className="inline-error">{error}</div>}
        </Card>
        <Card className="panel">
          <SectionHead title="2 · 运行账与边界" description="Go 持久 job；Python 只拿版本化只读输入；无模型用量。" />
          <div className="agent-meta"><span>身份 <strong>{bootstrap?.user.name} · {bootstrap?.user.title}</strong></span><span>模型调用 <strong>0</strong></span><span>Embedding <strong>0</strong></span><span>模式 <strong>offline-rule</strong></span></div>
          {!job && <div className="lab-empty"><Bot size={26} /><strong>还没有运行</strong><p>提交问题后会显示 LangGraph 节点、介入式澄清、工具回执和可引用报告。</p></div>}
          {job && <div className="agent-job">
            <div className="lab-result-head"><div><Badge tone={job.state === 'succeeded' ? 'success' : job.state === 'failed' ? 'danger' : 'info'}>{job.state}</Badge><span className="mono">{job.id}</span><span>attempt {job.attempt}</span></div></div>
            {job.state !== 'succeeded' && <div className="inline-error">{job.error_code} {job.error_message}</div>}
            {nodes.length > 0 && <div className="agent-nodes">{nodes.map((n: string, i: number) => <span key={i} className="agent-node"><span>{i + 1}</span>{n}</span>)}</div>}
            {trace.length > 0 && <details open><summary>MCP 工具回执（{trace.length} 次）</summary><div className="agent-tools">{trace.map((t: any) => <div key={t.seq} className={`agent-tool ${t.ok ? 'ok' : 'err'}`}><span>{t.seq}</span><code>{t.tool}</code><Badge tone={t.ok ? 'success' : 'danger'}>{t.ok ? 'OK' : 'ERROR'}</Badge><small>{t.elapsed_ms} ms</small>{t.error && <div>{JSON.stringify(t.error)}</div>}</div>)}</div></details>}
            {job.state === 'succeeded' && job.result?.status !== 'needs_input' && <div className="agent-boundary"><ShieldCheck size={15} /><span>{job.result?.llm_mode || 'offline-rule'} · model_calls {job.result?.model_calls ?? 0} · 报告状态 <strong>{job.result?.status}</strong></span></div>}
            {job.result?.status !== 'needs_input' && job.state === 'succeeded' && (() => {
              const approvable = job.result?.status === 'ok' && report?.status === 'ok'
              return <div className="lab-form-actions"><Button size="sm" icon={<CheckCircle2 size={14} />} onClick={() => void approve()} disabled={!can('decision:approve') || !approvable} title={!approvable ? '仅完整报告（status=ok）可审批；待澄清、无依据、部分或失败报告不可批准' : (can('decision:approve') ? '以审批身份记录审批' : '需要切换到「发布审批」身份才能批准；审批只确认报告，不写执行账')}>记录审批通过</Button>{approval && <span className="muted-line">{approval}</span>}{!approvable && <span className="muted-line">不可审批：报告状态 {report?.status || job.result?.status}（仅 status=ok 的完整报告可审批）。</span>}{approvable && !can('decision:approve') && <span className="muted-line">当前身份只读/分析；请用右上角切换到「发布审批」。</span>}</div>
            })()}
          </div>}
        </Card>
      </div>

      {intr && <Card className="panel agent-clarify-card">
        <SectionHead title={`${intr.title || '需要你的确认'} · LangGraph interrupt`} description={`${intr.message || ''} 状态保存在 SQLite checkpoint；重新进入同一 thread_id 从待确认处继续。thread = ${job?.result?.thread_id || job?.id}`} />
        {intr.error && <div className="inline-error">{intr.error}</div>}
        <div className="agent-clarify-fields">{(intr.fields || []).map((f: FieldDef) => <Field key={f.name} label={f.label}>{f.type === 'select' ? <Select value={resumeAnswers[f.name] || ''} onChange={(e) => setResumeAnswers({ ...resumeAnswers, [f.name]: e.target.value })}>{(f.options || []).map((o) => <option key={o.id} value={o.id}>{o.label}</option>)}</Select> : <input aria-label={f.label} className="input" type="number" min={f.min || 1} max={f.max || 60} value={resumeAnswers[f.name] || ''} onChange={(e) => setResumeAnswers({ ...resumeAnswers, [f.name]: e.target.value })} />}</Field>)}</div>
        <div className="lab-form-actions"><Button variant="primary" icon={<Send size={14} />} loading={busy} onClick={() => void submitClarification()}>提交澄清并继续同一 thread</Button><span className="muted-line">同一答案重放使用稳定幂等键，不重复创建逻辑运行。</span></div>
      </Card>}

      {report && job?.result?.status !== 'needs_input' && <Card className="panel agent-report-card">
        <div className="lab-result-head"><div><Badge tone={report.status === 'ok' ? 'success' : report.status === 'insufficient_evidence' ? 'warn' : 'info'}>{report.status}</Badge><h2>{report.title}</h2></div><span className="mono">thread {job?.result?.thread_id || job?.id}</span></div>
        <p className="agent-report-summary">{report.summary}</p>
        {report.review_required && <InlineNotice tone="warn" title="需人工复核">该报告不是可批准的完整结论：仅展示条款依据并转人工确认，不能直接批准或执行。</InlineNotice>}
        {report.effective_assumptions && <div className="agent-meta"><span>有效假设(只读)：</span><span>需求增幅 <strong>{report.effective_assumptions.demand_uplift_pct ?? 0}%</strong></span><span>预算 <strong>{report.effective_assumptions.budget_limit ?? '未设'}</strong></span><span>流失政策 <strong>{report.effective_assumptions.lost_sales ? '流失销售' : '积压补发'}</strong></span>{report.policy_target && <span>政策物料 <strong>{report.policy_target}</strong></span>}</div>}
        {Array.isArray(report.policy_outcomes) && report.policy_outcomes.length > 0 && <div className="agent-meta">{report.policy_outcomes.map((o: any, i: number) => <span key={i}>{o.label}：流失 <strong>{o.totals?.lost_sales ?? '—'}</strong>，期末 <strong>{o.totals?.ending_inventory ?? '—'}</strong></span>)}</div>}
        <div className="agent-report-cols">
          <div>
            <h3>结论与解释</h3>
            {(report.bullets || []).length === 0 && <p className="muted-line">没有可引用的结论。</p>}
            <ul className="agent-bullets">{(report.bullets || []).map((b: string, i: number) => <li key={i}>{b}</li>)}</ul>
            {(report.affected_orders || []).length > 0 && <div className="agent-affected">候选影响订单：{report.affected_orders.map((o: string) => <Badge key={o} tone="warn">{o}</Badge>)}</div>}
            {(report.limitations || []).length > 0 && <><h3>限制与未计算项</h3><ul className="agent-bullets muted">{(report.limitations || []).map((b: string, i: number) => <li key={i}>{b}</li>)}</ul></>}
            {(report.next_actions || []).length > 0 && <><h3>下一步</h3><ul className="agent-bullets">{(report.next_actions || []).map((b: string, i: number) => <li key={i}>{b}</li>)}</ul></>}
          </div>
          <div>
            <h3>关键数字（可追溯到工具/快照）</h3>
            {(report.key_numbers || []).length === 0 && <p className="muted-line">没有可确定的数值 claims；不编造。</p>}
            {(report.key_numbers || []).map((c: any, i: number) => <div key={i} className="agent-claim"><strong>{c.label}：{c.value} {c.unit}</strong><small>来源 {c.source} · job {c.job_id && String(c.job_id).slice(-8)}</small>{c.formula && <code>{c.formula}</code>}</div>)}
            <h3>引用依据（点击行号可回原文；文档只作证据）</h3>
            {(report.citations || []).length === 0 && <p className="muted-line">本次没有命中的生效条款。</p>}
            {(report.citations || []).map((c: any, i: number) => <div key={i} className={`agent-cite ${c.effective ? '' : 'expired'}`}><div><strong>{c.doc_id} · {c.title}</strong><Badge tone={c.effective ? 'success' : 'warn'}>{c.effective ? '生效 ' : '已失效 '}{c.version}</Badge>{c.scope_match === false && <Badge tone="warn">范围不匹配</Badge>}</div><blockquote>{c.quote}</blockquote><small>{c.source_file} · 行 {c.line_start}–{c.line_end} · {c.section || ''}</small></div>)}
            {(report.policy_scope_review || []).length > 0 && <><h3>范围不匹配依据（仅展示，不可作结论）</h3>{(report.policy_scope_review || []).map((c: any, i: number) => <div key={i} className="agent-cite expired"><div><strong>{c.doc_id} · {c.title}</strong><Badge tone="warn">{c.effective ? '生效但范围不匹配' : '已失效'}</Badge></div><blockquote>{c.quote}</blockquote><small>{c.scope_match_reason} · {c.source_file} · 行 {c.line_start}–{c.line_end}</small></div>)}</>}
          </div>
        </div>
        <details className="agent-json"><summary>完整报告 JSON（可导出/复算）</summary><pre>{JSON.stringify(report, null, 2)}</pre></details>
      </Card>}
    </div>
  )
}
