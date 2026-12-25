import { useCallback, useEffect, useMemo, useState } from 'react'
import { BrowserRouter, NavLink, Outlet, Route, Routes, useLocation, useNavigate } from 'react-router-dom'
import {
  Activity, Boxes, CalendarClock, CalendarRange, CheckCircle2, Clock3, Database, FlaskConical, Factory,
  LayoutDashboard, Plus, RefreshCw, ShieldCheck, X, AlertTriangle, Info, BrainCircuit, Bot,
} from 'lucide-react'
import { api, errorText, post } from './api'
import { AppContext, useApp, type AppContextValue, type AppToast } from './app-context'
import { useLoad } from './hooks'
import { currentShiftLabel, fmtDateLong, fmtTime, methodLabel } from './format'
import type { BootstrapData, MasterData, SchedulingState } from './types'
import { Badge, Button, Field, Input, Modal, Select, Textarea } from './ui'
import OverviewPage from './pages/OverviewPage'
import MaterialsPage from './pages/MaterialsPage'
import SchedulePage from './pages/SchedulePage'
import ExecutionPage from './pages/ExecutionPage'
import QualityPage from './pages/QualityPage'
import ExperimentsPage from './pages/ExperimentsPage'
import MasterPage from './pages/MasterPage'
import LabHomePage from './pages/LabHomePage'
import LabImportPage from './pages/LabImportPage'
import LabWorkspacePage from './pages/LabWorkspacePage'
import LabAgentPage from './pages/LabAgentPage'

interface ToastItem { id: number; message: string; tone: 'success' | 'error' | 'info' }

const NAV = [
  { to: '/', label: '决策工作台', icon: BrainCircuit },
  { to: '/agent', label: 'Agent 决策', icon: Bot },
  { to: '/overview', label: '计划总览', icon: LayoutDashboard },
  { to: '/materials', label: '物料与采购', icon: Boxes },
  { to: '/schedule', label: '排程', icon: CalendarRange },
  { to: '/execution', label: '现场执行', icon: Factory },
  { to: '/quality', label: '质量与追溯', icon: ShieldCheck },
  { to: '/experiments', label: '对照实验', icon: FlaskConical },
  { to: '/master', label: '主数据', icon: Database },
]

export default function App() {
  return (
    <BrowserRouter future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <AppProvider>
        <Routes>
          <Route element={<AppShell />}>
            <Route index element={<LabHomePage />} />
            <Route path="lab/import" element={<LabImportPage />} />
            <Route path="lab/ws/:id" element={<LabWorkspacePage />} />
            <Route path="agent" element={<LabAgentPage />} />
            <Route path="overview" element={<OverviewPage />} />
            <Route path="materials" element={<MaterialsPage />} />
            <Route path="schedule" element={<SchedulePage />} />
            <Route path="execution" element={<ExecutionPage />} />
            <Route path="quality" element={<QualityPage />} />
            <Route path="experiments" element={<ExperimentsPage />} />
            <Route path="master" element={<MasterPage />} />
            <Route path="*" element={<NotFound />} />
          </Route>
        </Routes>
      </AppProvider>
    </BrowserRouter>
  )
}

function AppProvider({ children }: { children: React.ReactNode }) {
  const [bootstrap, setBootstrap] = useState<BootstrapData | null>(null)
  const [loading, setLoading] = useState(true)
  const [bootError, setBootError] = useState<string | null>(null)
  const [refreshKey, setRefreshKey] = useState(0)
  const [toasts, setToasts] = useState<ToastItem[]>([])

  const pushToast = useCallback((message: string, tone: ToastItem['tone']) => {
    const id = Date.now() + Math.floor(Math.random() * 1e6)
    setToasts((old) => [...old.slice(-3), { id, message, tone }])
    window.setTimeout(() => setToasts((old) => old.filter((t) => t.id !== id)), tone === 'error' ? 7000 : 4000)
  }, [])

  const toast = useMemo<AppToast>(() => ({
    success: (message) => pushToast(message, 'success'),
    error: (error) => pushToast(errorText(error), 'error'),
    info: (message) => pushToast(message, 'info'),
  }), [pushToast])

  const refresh = useCallback(async () => {
    try {
      const data = await api<BootstrapData>('/api/bootstrap')
      setBootstrap(data)
      setBootError(null)
      setRefreshKey((n) => n + 1)
    } catch (e) {
      setBootError(errorText(e))
    }
  }, [])

  useEffect(() => {
    let alive = true
    ;(async () => {
      try {
        const data = await api<BootstrapData>('/api/bootstrap')
        if (alive) {
          setBootstrap(data)
          setBootError(null)
          setRefreshKey((n) => n + 1)
        }
      } catch (e) {
        if (alive) setBootError(errorText(e))
      } finally {
        if (alive) setLoading(false)
      }
    })()
    return () => { alive = false }
  }, [])

  useEffect(() => {
    if (!bootstrap || typeof EventSource === 'undefined') return
    let source: EventSource | null = null
    let timer: number | undefined
    let opened = false
    const trigger = () => {
      if (timer) window.clearTimeout(timer)
      timer = window.setTimeout(() => { void refresh() }, 180)
    }
    try {
      source = new EventSource('/api/events')
      source.addEventListener('change', trigger)
      source.addEventListener('scenario', trigger)
      source.onopen = () => {
        if (opened) trigger()
        opened = true
      }
    } catch {
      // Polling via the manual refresh button remains available if EventSource is unavailable.
    }
    return () => {
      if (timer) window.clearTimeout(timer)
      source?.close()
    }
  }, [bootstrap !== null, refresh])

  const can = useCallback((permission: string) => {
    if (!bootstrap) return false
    if (permission === 'read') return true
    return bootstrap.user.permissions?.includes(permission) ?? false
  }, [bootstrap])

  const context = useMemo<AppContextValue>(() => ({ bootstrap, loading, bootError, refresh, refreshKey, can, toast }), [bootstrap, loading, bootError, refresh, refreshKey, can, toast])

  return (
    <AppContext.Provider value={context}>
      {children}
      <div className="toast-stack" aria-live="polite">
        {toasts.map((t) => (
          <div key={t.id} className={`toast toast-${t.tone}`}>
            {t.tone === 'success' ? <CheckCircle2 size={17} /> : t.tone === 'error' ? <AlertTriangle size={17} /> : <Info size={17} />}
            <span>{t.message}</span>
            <button className="toast-x" aria-label="关闭提示" onClick={() => setToasts((old) => old.filter((x) => x.id !== t.id))}><X size={14} /></button>
          </div>
        ))}
      </div>
    </AppContext.Provider>
  )
}

function NotFound() {
  return (
    <div className="page">
      <div className="empty-block">
        <strong>页面不存在</strong>
        <p>返回 <a href="/">计划总览</a>。</p>
      </div>
    </div>
  )
}

function BrandMark() {
  return (
    <svg className="brand-mark" viewBox="0 0 38 38" aria-hidden>
      <rect x="1.5" y="1.5" width="35" height="35" rx="9" fill="none" stroke="currentColor" strokeWidth="1.4" opacity=".38" />
      <path d="M8 12.5h12M8 19h8M8 25.5h13" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" />
      <path d="M22 8v17l5-3 5 4" fill="none" stroke="#62d2c7" strokeWidth="2.1" strokeLinecap="round" strokeLinejoin="round" />
      <circle cx="27" cy="22" r="2.4" fill="#62d2c7" />
    </svg>
  )
}

function AppShell() {
  const { bootstrap, loading, bootError, refresh, can, toast } = useApp()
  if (loading && !bootstrap) {
    return <div className="boot-screen"><div className="boot-card"><BrandMark /><div><strong>LinePilot</strong><span>正在装载合成场景与已发布计划…</span></div></div></div>
  }
  if (!bootstrap) {
    return (
      <div className="boot-screen">
        <div className="boot-card boot-error">
          <AlertTriangle size={22} /><div><strong>无法连接 LinePilot 服务</strong><span>{bootError || '请确认本地 Go 服务正在运行。'}</span></div>
          <Button variant="primary" onClick={() => void refresh()}>重试</Button>
        </div>
      </div>
    )
  }
  return <AppShellInner />
}

function AppShellInner() {
  const location = useLocation()
  const lab = location.pathname === '/' || location.pathname.startsWith('/lab') || location.pathname.startsWith('/agent')
  return (
    <div className="app-shell">
      <Sidebar />
      <div className="main-shell">
        {lab ? <LabTopbar /> : <Topbar />}
        <main className="main-content"><Outlet /></main>
      </div>
    </div>
  )
}

function LabTopbar() {
  const { bootstrap, refresh, toast } = useApp()
  const b = bootstrap!
  const switchUser = async (id: string) => {
    if (id === b.user.id) return
    try { await post('/api/session', { user_id: id }); await refresh(); toast.success(`演示身份已切换为「${b.users.find((u) => u.id === id)?.title || id}」`) } catch (e) { toast.error(e) }
  }
  return (
    <header className="topbar lab-topbar">
      <div className="topbar-context"><div><div className="topbar-label">企业运营仿真 · 智能决策实验室</div><div className="lab-topbar-title"><strong>LinePilot V5</strong><span>本地离线 · 固定输入/种子 · 无真实模型调用</span></div></div></div>
      <div className="topbar-right"><NavLink to="/overview" className="lab-topbar-link">进入 V1 运营仿真</NavLink><div className="identity-control"><div className="topbar-label">演示身份</div><Select aria-label="切换演示身份" value={b.user.id} onChange={(e) => void switchUser(e.target.value)}>{b.users.map((u) => <option key={u.id} value={u.id}>{u.name} · {u.title}</option>)}</Select></div></div>
    </header>
  )
}

function Sidebar() {
  const { bootstrap } = useApp()
  return (
    <aside className="sidebar">
      <div className="brand">
        <BrandMark />
        <div>
          <strong>LinePilot</strong>
          <span>企业运营仿真 · 智能决策</span>
        </div>
      </div>
      <nav className="nav" aria-label="主导航">
        {NAV.map(({ to, label, icon: Icon }) => (
          <NavLink key={to} to={to} end={to === '/'} className={({ isActive }) => `nav-item ${isActive ? 'active' : ''}`} title={label}>
            <Icon size={18} strokeWidth={1.9} />
            <span>{label}</span>
          </NavLink>
        ))}
      </nav>
      <div className="sidebar-foot">
        <div className="sidebar-chip"><span className="dot dot-teal" /> 本地合成数据</div>
        <p>工作区 · 版本 · 可回放<br />无外部模型 / 无云服务</p>
        <div className="sidebar-version">LinePilot 5.0 · 本地候选</div>
        <div className="sidebar-user">{bootstrap?.user.name} · {bootstrap?.user.title}</div>
      </div>
    </aside>
  )
}

function Topbar() {
  const { bootstrap, refresh, can, toast } = useApp()
  const navigate = useNavigate()
  const location = useLocation()
  const b = bootstrap!
  const { data: scheduling } = useLoad<SchedulingState>(() => api('/api/scheduling'), [])
  const { data: master } = useLoad<MasterData>(() => api('/api/master-data'), [])
  const [scenarioModal, setScenarioModal] = useState(false)
  const [scenarioName, setScenarioName] = useState('')
  const [busy, setBusy] = useState(false)
  const [clockModal, setClockModal] = useState(false)
  const [clockMinutes, setClockMinutes] = useState('60')
  const [clockNote, setClockNote] = useState('')

  const state = b.state
  const plan = scheduling?.current_plan
  const planStale = plan ? plan.summary.state_version !== state.state_version : false
  const shift = master ? currentShiftLabel(state.clock_at, state.timezone, master.shifts) : '—'

  const switchScenario = async (id: string) => {
    if (id === b.current_scenario_id) return
    try {
      await post(`/api/scenarios/${id}/activate`)
      await refresh()
      navigate('/overview')
      toast.success('已切换独立场景')
    } catch (e) { toast.error(e) }
  }

  const switchUser = async (id: string) => {
    if (id === b.user.id) return
    try {
      await post('/api/session', { user_id: id })
      await refresh()
      toast.success(`演示身份已切换为「${b.users.find((u) => u.id === id)?.title || id}」`)
    } catch (e) { toast.error(e) }
  }

  const createScenario = async () => {
    setBusy(true)
    try {
      await post('/api/scenarios', { name: scenarioName.trim() || '新的独立演示场景' })
      await refresh()
      setScenarioModal(false)
      setScenarioName('')
      navigate('/overview')
      toast.success('新的独立场景已创建，旧场景数据保留')
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }

  const advanceClock = async () => {
    const minutes = Number(clockMinutes)
    if (!Number.isFinite(minutes) || minutes <= 0) {
      toast.error(new Error('请填写正整数分钟'))
      return
    }
    setBusy(true)
    try {
      await post('/api/clock/advance', { minutes, note: clockNote.trim() })
      await refresh()
      setClockModal(false)
      setClockNote('')
      toast.success(`模拟业务时钟已推进 ${minutes} 分钟`)
    } catch (e) { toast.error(e) } finally { setBusy(false) }
  }

  const pageTitle = NAV.find((n) => n.to === location.pathname)?.label || ''

  return (
    <>
      <header className="topbar">
        <div className="topbar-context">
          <div className="topbar-label">场景</div>
          <div className="scenario-control">
            <Select aria-label="选择场景" value={b.current_scenario_id} onChange={(e) => void switchScenario(e.target.value)} disabled={!can('scenario:write')} title={can('scenario:write') ? '切换场景' : '当前身份无权切换场景'}>
              {b.scenarios.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
            </Select>
            <button className="square-btn" onClick={() => setScenarioModal(true)} disabled={!can('scenario:write')} title={can('scenario:write') ? '新建独立场景（保留旧场景）' : '当前身份无权新建场景'} aria-label="新建独立场景"><Plus size={16} /></button>
          </div>
        </div>
        <div className="topbar-date">
          <CalendarClock size={17} />
          <div>
            <div className="topbar-label">业务时钟 · 不随系统日期变化</div>
            <div className="clock-line"><strong>{fmtDateLong(state.clock_at, state.timezone)}</strong><span>{fmtTime(state.clock_at, state.timezone)}</span><span className="shift-tag">{shift}</span></div>
          </div>
          <button className="clock-advance" onClick={() => setClockModal(true)} disabled={!can('clock:advance')} title={can('clock:advance') ? '推进模拟业务时钟' : '当前身份无权推进模拟时钟'}><Clock3 size={14} /> 推进</button>
        </div>
        <div className="topbar-right">
          <NavLink to="/schedule" className={`plan-chip ${planStale ? 'plan-chip-warn' : ''}`} title={plan ? '打开当前计划版本' : '打开排程页'}>
            <Activity size={14} />
            {plan ? <><span>当前计划 V{String(plan.summary.version_no).padStart(2, '0')}</span><small>{methodLabel(plan.summary.method)}</small></> : <span>尚无已发布计划</span>}
            {planStale && <i>已落后现场</i>}
          </NavLink>
          <div className="identity-control">
            <div className="topbar-label">演示身份</div>
            <Select aria-label="切换演示身份" value={b.user.id} onChange={(e) => void switchUser(e.target.value)}>
              {b.users.map((u) => <option key={u.id} value={u.id}>{u.name} · {u.title}</option>)}
            </Select>
          </div>
        </div>
      </header>
      <div className="subbar">
        <span className="subbar-page">{pageTitle}</span>
        <span>数据版本 <span className="mono">v{state.state_version}</span></span>
        {b.user.role === 'manager' && <Badge tone="info">只读分析身份</Badge>}
        {!can('read') && <Badge tone="danger">未认证</Badge>}
        <span className="subbar-note">所有企业与人员均为虚构 · 本地回环运行</span>
      </div>
      {scenarioModal && (
        <Modal title="新建独立演示场景" subtitle="从同一套合成基线新建场景；不会清空或修改任何旧场景。" onClose={() => setScenarioModal(false)}
          footer={<><Button onClick={() => setScenarioModal(false)} disabled={busy}>取消</Button><Button variant="primary" loading={busy} onClick={() => void createScenario()}>创建并进入</Button></>}>
          <Field label="场景名称" hint="最多 40 个字符；系统会创建独立 SQLite 文件并重新跑通 MRP → 排程基线。">
            <Input autoFocus value={scenarioName} maxLength={40} onChange={(e) => setScenarioName(e.target.value)} placeholder="例如：三月急单对照" />
          </Field>
          <div className="modal-hint"><Info size={15} /> 新场景包含相同的虚构基础数据、2 张已确认订单和一份已发布基线计划；旧场景保持不变。</div>
        </Modal>
      )}
      {clockModal && (
        <Modal title="推进模拟业务时钟" subtitle="时钟只向前走；订单交期、班次、发货和看板日期都由场景业务时钟解释。" onClose={() => setClockModal(false)}
          footer={<><Button onClick={() => setClockModal(false)} disabled={busy}>取消</Button><Button variant="primary" loading={busy} onClick={() => void advanceClock()}>推进时钟</Button></>}>
          <div className="quick-minute-row">
            {[60, 120, 240, 480, 1440].map((n) => <button type="button" key={n} className="quick-chip" onClick={() => setClockMinutes(String(n))}>{n >= 1440 ? '1 天' : `${n} 分`}</button>)}
          </div>
          <Field label="推进分钟数" hint="1–20160 分钟（最多 14 天）。不会自动推进，刷新页面也不推进。">
            <Input type="number" min={1} max={20160} value={clockMinutes} onChange={(e) => setClockMinutes(e.target.value)} />
          </Field>
          <Field label="原因 / 备注（可选）"><Textarea rows={2} value={clockNote} onChange={(e) => setClockNote(e.target.value)} placeholder="例如：到上午班班前会时点" /></Field>
          <div className="modal-hint"><Info size={15} /> 推进时钟会增加数据版本，已生成的排程候选会标记为过期，需要重新试算后才能发布。</div>
        </Modal>
      )}
    </>
  )
}
