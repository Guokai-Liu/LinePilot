import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router-dom'
import { ArrowLeft, CheckCircle2, FileSpreadsheet, FileText, Play, ShieldCheck, UploadCloud } from 'lucide-react'
import { api, errorText, post } from '../api'
import { useApp } from '../app-context'
import { Badge, Button, Card, Field, InlineNotice, Input, PageIntro, SectionHead, Select, Textarea } from '../ui'

interface Ws { id: string; name: string; template: string; domain?: string; head_version_id: string; version_count: number }
interface ImportIssue { file?: string; row?: number; field?: string; code: string; message: string; value?: unknown }
interface FilePrev { filename: string; kind?: string; kind_confidence?: number; headers?: string[]; row_count?: number; mapping?: Record<string, string>; sample?: Record<string, string>[]; errors?: ImportIssue[]; warnings?: string[]; sheet_name?: string; size_bytes?: number }
interface ImportView { id: string; workspace_id: string; status: string; can_commit: boolean; summary?: Record<string, unknown>; files?: FilePrev[]; errors?: ImportIssue[]; as_of_date?: string; head_version_id?: string }
interface PreviewOut { import: ImportView }

function bytesBase64(bytes: Uint8Array): string { let s = ''; const c = 0x8000; for (let i = 0; i < bytes.length; i += c) s += String.fromCharCode(...bytes.subarray(i, i + c)); return btoa(s) }
function bytesToText(bytes: Uint8Array): string { return new TextDecoder('utf-8').decode(bytes) }

export default function LabImportPage() {
  const navigate = useNavigate()
  const { toast } = useApp()
  const [params] = useSearchParams()
  const [workspaces, setWorkspaces] = useState<Ws[]>([])
  const [selected, setSelected] = useState(params.get('workspace') || '')
  const [newName, setNewName] = useState('')
  const [files, setFiles] = useState<File[]>([])
  const [asOf, setAsOf] = useState('')
  const [timezone, setTimezone] = useState('Asia/Shanghai')
  const [currency, setCurrency] = useState('CNY')
  const [unit, setUnit] = useState('件')
  const [dueTime, setDueTime] = useState('16:00')
  const [materialReady, setMaterialReady] = useState('')
  const [uplift, setUplift] = useState('')
  const [budget, setBudget] = useState('')
  const [preview, setPreview] = useState<ImportView | null>(null)
  const [confirm, setConfirm] = useState(false)
  const [busy, setBusy] = useState('')
  const [err, setErr] = useState('')

  async function loadWorkspaces() {
    try { const r = await api<{ workspaces: Ws[] }>('/api/v2/workspaces'); setWorkspaces(r.workspaces || []); if (!selected && r.workspaces?.length === 0) setSelected('') } catch (e) { setErr(errorText(e)) }
  }
  useEffect(() => { void loadWorkspaces() }, [])
  const selectedWs = useMemo(() => workspaces.find((w) => w.id === selected), [workspaces, selected])

  async function newBlank() {
    if (!newName.trim()) { toast.error(new Error('先给空白工作区起一个名字')); return }
    setBusy('new')
    try {
      const r = await post<{ workspace: Ws }>('/api/v2/workspaces', { name: newName.trim(), template: 'blank', description: '由上传数据创建' })
      setWorkspaces((old) => [r.workspace, ...old]); setSelected(r.workspace.id); setNewName(''); toast.success('空白工作区已创建，现在可以上传数据')
    } catch (e) { toast.error(e) } finally { setBusy('') }
  }

  async function runPreview() {
    setErr(''); setPreview(null); setConfirm(false)
    if (!selected) { setErr('请先选择一个工作区，或新建空白工作区。'); return }
    if (files.length === 0) { setErr('请至少选择一个 CSV / XLSX / Markdown / TXT / DOCX 文件。'); return }
    setBusy('preview')
    try {
      const payloadFiles = []
      for (const f of files) {
        const ext = f.name.toLowerCase().split('.').pop() || ''
        if (ext === 'xlsx' || ext === 'docx') payloadFiles.push({ filename: f.name, content_base64: bytesBase64(new Uint8Array(await f.arrayBuffer())) })
        else payloadFiles.push({ filename: f.name, content: bytesToText(new Uint8Array(await f.arrayBuffer())) })
      }
      const options: Record<string, unknown> = { timezone, currency, quantity_unit: unit, due_time: dueTime }
      if (asOf.trim()) options.as_of_date = asOf.trim()
      if (materialReady.trim()) options.shared_material_ready_at = materialReady.trim()
      if (uplift.trim() !== '') options.demand_uplift_pct = Number(uplift)
      if (budget.trim() !== '') options.budget_limit = Number(budget)
      const r = await post<PreviewOut>(`/api/v2/workspaces/${selected}/imports/preview`, { files: payloadFiles, options })
      setPreview(r.import); setErr('')
      if (r.import.can_commit) toast.success('预览通过。请确认字段映射、时间与单位后再提交。')
      else toast.error(new Error(`预览发现 ${r.import.errors?.length || 0} 个问题，未入账`))
    } catch (e) { setErr(errorText(e)) } finally { setBusy('') }
  }

  async function commit() {
    if (!preview || !confirm) return
    setBusy('commit')
    try {
      const r = await post<{ version: { id: string; workspace_id: string; label: string } }>(`/api/v2/imports/${preview.id}/commit`, { confirm: true, label: `导入 · ${files.map((f) => f.name).join(' + ').slice(0, 70)}` })
      toast.success('已原子提交为不可变数据版本，旧版本仍保留')
      navigate(`/lab/ws/${r.version.workspace_id}?version=${r.version.id}`)
    } catch (e) { setErr(errorText(e)); toast.error(e) } finally { setBusy('') }
  }

  const issues = preview?.errors ?? []

  return (
    <div className="page lab-import-page">
      <PageIntro eyebrow="数据准备 · 可追溯导入" title="先看原始名单，再点确认。"
        description="CSV / XLSX（多工作表）逐列识别：中文别名、列顺序、前导零与日期格式都保留。预览不入账；提交前必须人工确认映射、时间、单位与缺失假设。错误批次不会部分写入。" actions={<Link to="/" className="link-btn"><ArrowLeft size={14} /> 返回决策工作台</Link>} />
      <InlineNotice tone="info" title="能力因资料而变">只有实销时可做预测；加库存/在途做补货；再加订单/BOM做净需求；补足工艺、班次、机器后才允许有限产能精排。没有价格资料时不会输出毛利或价格弹性。</InlineNotice>
      <div className="lab-import-grid">
        <Card className="panel">
          <SectionHead title="1 · 选择空间" description="空白工作区没有示例数据；也可以把新文件合并进已有工作区的当前版本（旧版本保留）。" />
          <div className="lab-form-grid">
            <Field label="已有工作区"><Select aria-label="选择导入工作区" value={selected} onChange={(e) => setSelected(e.target.value)}><option value="">— 选择 —</option>{workspaces.map((w) => <option key={w.id} value={w.id}>{w.name} · {w.id.slice(-8)}</option>)}</Select></Field>
            <Field label="或新建空白工作区"><div className="lab-inline"><Input aria-label="新工作区名称" placeholder="例如：我的三月销售" value={newName} onChange={(e) => setNewName(e.target.value)} /><Button onClick={() => void newBlank()} loading={busy === 'new'}>新建</Button></div></Field>
          </div>
          {selectedWs && <p className="muted-line">当前选择：<strong>{selectedWs.name}</strong> · {selectedWs.domain || 'blank'} · {selectedWs.version_count} 个版本；提交将生成新的不可变版本。</p>}

          <SectionHead title="2 · 上传文件" description="可一次选择多个 CSV/XLSX；制度文件支持 Markdown / TXT / DOCX。PDF 当前不支持（会明确提示）。" />
          <input aria-label="上传业务文件" className="lab-file-input" type="file" multiple accept=".csv,.tsv,.md,.markdown,.txt,.xlsx,.docx" onChange={(e) => { setFiles(Array.from(e.target.files || [])); setPreview(null) }} />
          <div className="lab-file-strip">{files.map((f) => <span key={f.name} className="lab-file-pill">{/\.xlsx$/i.test(f.name) ? <FileSpreadsheet size={14} /> : <FileText size={14} />}{f.name}<small>{(f.size / 1024).toFixed(1)} KB</small></span>)}</div>

          <SectionHead title="3 · 明确时间、单位与缺失假设" description="这些确认会写入导入记录；缺 as_of 只会推断并警告，不会静默混入未来数据。" />
          <div className="lab-form-grid">
            <Field label="as_of_date（快照日）" hint="销售：3 月 15 日开店前 = 2027-03-15"><Input placeholder="2027-03-15" value={asOf} onChange={(e) => setAsOf(e.target.value)} /></Field>
            <Field label="时区"><Input value={timezone} onChange={(e) => setTimezone(e.target.value)} /></Field>
            <Field label="币种"><Input value={currency} onChange={(e) => setCurrency(e.target.value)} /></Field>
            <Field label="数量单位"><Input value={unit} onChange={(e) => setUnit(e.target.value)} /></Field>
            <Field label="交付时刻（只有日期时）"><Input placeholder="16:00" value={dueTime} onChange={(e) => setDueTime(e.target.value)} /></Field>
            <Field label="共享备料时点（制造）"><Input placeholder="2027-03-02T08:00:00+08:00" value={materialReady} onChange={(e) => setMaterialReady(e.target.value)} /></Field>
            <Field label="初始需求增幅 %（可选）"><Input type="number" placeholder="例如 30" value={uplift} onChange={(e) => setUplift(e.target.value)} /></Field>
            <Field label="初始采购预算（可选）"><Input type="number" placeholder="例如 100" value={budget} onChange={(e) => setBudget(e.target.value)} /></Field>
          </div>
          <div className="lab-form-actions"><Button variant="primary" icon={<Play size={15} />} loading={busy === 'preview'} onClick={() => void runPreview()}>预览校验（不入账）</Button></div>
          {err && <div className="inline-error">{err}</div>}
        </Card>
        <Card className="panel lab-preview-card">
          <SectionHead title="4 · 预览与确认" description="看原始列名、候选表类型与映射；有任何错误时提交按钮不可用。" />
          {!preview && <div className="lab-empty"><UploadCloud size={25} /><strong>还没有预览</strong><p>先选文件并点「预览校验」。预览不会修改任何版本。</p></div>}
          {preview && <>
            <div className="lab-preview-head"><Badge tone={preview.can_commit ? 'success' : 'danger'}>{preview.can_commit ? '可提交' : '有问题，禁止提交'}</Badge><span className="mono">{preview.id}</span><span>as_of {preview.as_of_date || '未给出'}</span></div>
            {issues.length > 0 && <div className="lab-issue-list"><strong>发现 {issues.length} 个问题</strong>{issues.slice(0, 30).map((e, i) => <div key={i}>第 {e.row || '—'} 行 {e.field ? `· ${e.field} ·` : ''} <code>{e.code}</code> {e.message}</div>)}</div>}
            {(preview.files || []).map((f, i) => (
              <div key={i} className="lab-file-preview">
                <div className="lab-file-head"><strong>{f.filename}</strong>{f.sheet_name && <Badge tone="neutral">工作表 {f.sheet_name}</Badge>}<Badge tone={f.kind ? 'success' : 'danger'}>{f.kind || '未识别'}</Badge><span>{f.row_count ?? 0} 行</span></div>
                <details><summary>原始列名 / 确认映射（{Object.keys(f.mapping || {}).length} 字段）</summary>
                  <div className="lab-mapping">{Object.entries(f.mapping || {}).map(([k, v]) => <span key={k}><code>{k}</code> ← {v}</span>)}</div>
                  <div className="lab-headers">原始表头：{(f.headers || []).join(' · ')}</div>
                </details>
                {(f.warnings || []).length > 0 && <div className="lab-warn">{(f.warnings || []).map((w, j) => <div key={j}>{w}</div>)}</div>}
                {(f.errors || []).length > 0 && <div className="lab-issue-list small">{(f.errors || []).map((e, j) => <div key={j}>第 {e.row || '—'} 行 {e.field || ''} · {e.message}</div>)}</div>}
              </div>
            ))}
            {preview.can_commit && <div className="lab-confirm-box">
              <label><input type="checkbox" checked={confirm} onChange={(e) => setConfirm(e.target.checked)} /> <span><strong>我已确认</strong>原始列名映射、时间/币种/单位及缺失假设；提交会生成不可变新版本。</span></label>
              <Button variant="primary" icon={<CheckCircle2 size={15} />} disabled={!confirm} loading={busy === 'commit'} onClick={() => void commit()}>确认映射并原子提交</Button>
            </div>}
            <div className="lab-provenance"><ShieldCheck size={15} /> 预览批次保存在 platform_imports；原始文件、映射、错误与提交版本都可追溯。提交失败不会写入任何账。</div>
          </>}
        </Card>
      </div>
    </div>
  )
}
