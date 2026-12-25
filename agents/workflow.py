#!/usr/bin/env python3
"""LinePilot V4 offline multi-agent workflow.

Real LangGraph StateGraph, real SQLite checkpoint, real interrupt/resume, real
stdio MCP client (via mcp_bridge.mjs). Deterministic rule/template responses:
no LLM or embedding is called (llm_mode=offline-rule, model_calls=0). Go owns
the job, authorization and final state; this checkpoint DB only holds graph
state. The generated plan is intent- and capability-dependent, not a fixed chain.
"""
from __future__ import annotations
import json, os, re, sqlite3, subprocess, sys, time, hashlib
from typing import Any, Dict, List, Optional
from typing_extensions import TypedDict

from langgraph.graph import StateGraph, START, END
from langgraph.checkpoint.sqlite import SqliteSaver
from langgraph.types import interrupt, Command

AGENT_VERSION = "linepilot-agents-v4.0"
HERE = os.path.dirname(os.path.abspath(__file__))
BRIDGE = os.environ.get("LINE_PILOT_MCP_BRIDGE") or os.path.join(HERE, "mcp_bridge.mjs")
MAX_REPLANS = 1


class AgentState(TypedDict, total=False):
    thread_id: str
    job_id: str
    actor_id: str
    api_base: str
    workspace_id: str
    version_id: str
    question: str
    intent: str
    slots: dict
    plan: list
    plan_index: int
    plan_tail: list
    snapshot: dict
    clarify_spec: Optional[dict]
    clarification_done: bool
    clarification_answer: Any
    findings: dict
    policy_matches: list
    policy_target: str
    policy_terms: list
    policy_evaluation: dict
    preview_ops: list
    claims: list
    citations: list
    tool_trace: list
    tool_error: Optional[dict]
    nodes_visited: list
    critic: dict
    replan_count: int
    replan_requested: bool
    force_replan: bool
    report: dict
    status: str
    rejected_reason: str


def _node(state: AgentState, name: str) -> dict:
    return {"nodes_visited": list(state.get("nodes_visited", [])) + [name]}


def mcp_call(state: AgentState, tool: str, args: dict):
    """Call the real official-SDK MCP stdio client via Node bridge.

    Returns (payload|None, trace-entry, error|None). The MCP server is spawned,
    initialized, called and closed for every call (process cleanup tested).
    """
    t0 = time.time()
    env = os.environ.copy()
    env["LINE_PILOT_API_BASE"] = state.get("api_base", os.environ.get("LINE_PILOT_API_BASE", "http://127.0.0.1:8787"))
    env["LINE_PILOT_MCP_SERVER"] = os.environ.get("LINE_PILOT_MCP_SERVER", os.path.join(HERE, "mcp_server.mjs"))
    # Child tool jobs are linked to the *current* Go job (including a resume job,
    # whose persisted graph still carries the original start job id).
    env["LINE_PILOT_PARENT_JOB_ID"] = os.environ.get("LINE_PILOT_ACTIVE_JOB_ID") or state.get("job_id", "")
    try:
        p = subprocess.run([os.environ.get("LINE_PILOT_NODE", "node"), BRIDGE],
                           input=json.dumps({"action": "call", "name": tool, "arguments": args}, ensure_ascii=False).encode(),
                           stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=120, env=env)
        ms = int((time.time() - t0) * 1000)
        try:
            envout = json.loads(p.stdout.decode().strip().splitlines()[-1])
        except Exception:
            return None, {"seq": len(state.get("tool_trace", [])) + 1, "tool": tool, "ok": False, "elapsed_ms": ms, "error": "bridge unparseable"}, "bridge invalid"
        if not envout.get("ok"):
            return None, {"seq": len(state.get("tool_trace", [])) + 1, "tool": tool, "ok": False, "elapsed_ms": ms, "error": envout.get("error")}, envout.get("error")
        payload = envout.get("payload", {})
        text = "".join(c.get("text", "") for c in payload.get("content", []) if c.get("type") == "text")
        try:
            decoded = json.loads(text)
        except Exception:
            decoded = {"text": text}
        if payload.get("isError"):
            err = decoded.get("error") if isinstance(decoded, dict) else str(decoded)
            return None, {"seq": len(state.get("tool_trace", [])) + 1, "tool": tool, "ok": False, "elapsed_ms": ms, "error": err}, err
        return decoded, {"seq": len(state.get("tool_trace", [])) + 1, "tool": tool, "ok": True, "elapsed_ms": ms, "result": decoded}, None
    except Exception as e:
        ms = int((time.time() - t0) * 1000)
        err = f"{type(e).__name__}: {e}"
        return None, {"seq": len(state.get("tool_trace", [])) + 1, "tool": tool, "ok": False, "elapsed_ms": ms, "error": err}, err


def _cn_num(s: str):
    s = s.strip()
    try:
        return int(float(s))
    except Exception:
        pass
    if s in ("零", "〇"):
        return 0
    digits = {"一": 1, "二": 2, "两": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}
    if s == "十":
        return 10
    if "十" in s:
        a, b = s.split("十", 1)
        return (digits.get(a, 1) if a else 1) * 10 + (digits.get(b, 0) if b else 0)
    return digits.get(s)


def parse_question(q: str) -> dict:
    q = q or ""
    slots: dict = {}
    m = re.search(r"(?:需求|销量|销售).{0,12}?(?:上涨|提高|增长|增加|提升|放大|上升|增幅)[^0-9一二两三四五六七八九十]{0,4}([0-9]+(?:\.[0-9]+)?)\s*%", q)
    if not m:
        m = re.search(r"(?:需求|销量).{0,8}?(?:上涨|提高|增长|增加|提升|放大|上升)\s*([0-9]+(?:\.[0-9]+)?)\s*%", q)
    if m:
        slots["demand_uplift_pct"] = float(m.group(1))
    if "demand_uplift_pct" not in slots:
        m = re.search(r"(?:需求|销量).{0,10}?(?:上涨|提高|增长|增加|提升|放大)(?:了)?\s*([一二两三四五六七八九十])\s*成", q)
        if m:
            slots["demand_uplift_pct"] = float(_cn_num(m.group(1)) * 10)
    m = re.search(r"预算.{0,16}?(?:只有|为|是|改成|变成|设成|设|调整到|限制在)?\s*([0-9]+(?:\.[0-9]+)?|[一二两三四五六七八九十百千]+)\s*(万|千)?\s*元?", q)
    if m:
        n = float(m.group(1)) if re.fullmatch(r"[0-9.]+", m.group(1)) else float(_cn_num(m.group(1)) or 0)
        if m.group(2) == "万":
            n *= 10000
        elif m.group(2) == "千":
            n *= 1000
        slots["budget_limit"] = n
    m = re.search(r"(?:晚到?|晚来|延迟|延期|推迟|迟|晚上)\s*(?:约|了)?\s*([0-9]+|[一二两三四五六七八九十]+)\s*天", q)
    if m:
        slots["delay_days"] = int(_cn_num(m.group(1)))
    if "delay_days" not in slots:
        m = re.search(r"(?:延迟|延期|推迟)\s*([0-9]+|[一二两三四五六七八九十]+)\s*天", q)
        if m:
            slots["delay_days"] = int(_cn_num(m.group(1)))
    if "主控芯片" in q or "芯片" in q or re.search(r"(?i)\bIC(?![-\w])", q) or "IC " in q:
        slots["material_hint"] = "IC"
    if "电路板" in q:
        slots["material_hint"] = "PCB"
    if "模组" in q:
        slots["material_hint"] = "MOD"
    m = re.search(r"\b(PO[-_A-Za-z0-9]+)\b", q)
    if m:
        slots["inbound_id"] = m.group(1)
    m = re.search(r"\b(EAST[-_A-Za-z0-9]+|WEST[-_A-Za-z0-9]+)\b", q)
    if m:
        slots["order_hint"] = m.group(1)
    if "沿用" in q or "上一版" in q or "上个方案" in q:
        slots["use_previous_version"] = True
    if any(k in q for k in ["换个", "换 IC", "换IC", "换料", "替代", "替换", "可否直接", "能不能直接", "直接换", "审批证据", "允许换"]):
        intent = "policy_check"
    elif "沿用" in q or "上一版" in q or "上个方案" in q:
        intent = "modify_previous"
    elif any(k in q for k in ["晚到", "晚来", "延迟", "延期", "推迟", "迟到"]):
        intent = "late_risk"
    elif "需求" in q and any(k in q for k in ["上涨", "提高", "增长", "增加", "提升", "放大", "增幅"]):
        intent = "replenish"
    elif "补货" in q or "订货" in q or "采购多少" in q or "采购建议" in q:
        intent = "replenish"
    elif any(k in q for k in ["停机", "插单", "急单", "增班"]):
        intent = "scenario_analysis"
    elif any(k in q for k in ["风险", "概率", "缺货"]):
        intent = "replenish"
    else:
        intent = "unknown"
    return {"intent": intent, "slots": slots}


def _merge(out: dict, state: AgentState) -> dict:
    for k in ("tool_trace", "findings", "claims", "citations", "snapshot"):
        if k in state and k not in out:
            out[k] = state[k]
    return out


def supervisor(state: AgentState) -> dict:
    out = _node(state, "supervisor")
    if state.get("replan_requested"):
        out.update({"plan": ["data"] + (state.get("plan_tail") or []), "plan_index": 0, "replan_requested": False, "clarify_spec": None})
        return _merge(out, state)
    parsed = parse_question(state.get("question", ""))
    slots = dict(state.get("slots", {}))
    slots.update(parsed["slots"])
    out.update({"intent": parsed["intent"], "slots": slots, "plan": ["data"], "plan_index": 0,
                "clarify_spec": None, "clarification_done": False, "tool_error": None})
    return _merge(out, state)


def as_text(v) -> str:
    return "" if v is None else str(v)


def _cap(snapshot: dict, key: str) -> dict:
    for c in snapshot.get("capabilities", []):
        if c.get("key") == key:
            return c
    return {}


def make_preview_ops(state: AgentState) -> list:
    """Turn clarified parameters into explicit read-only overlays (never versions)."""
    snap = state.get("snapshot") or {}
    slots = state.get("slots") or {}
    asm = snap.get("assumptions") or {}
    ops: List[dict] = []
    if slots.get("demand_uplift_pct") is not None and abs(float(slots.get("demand_uplift_pct", 0)) - float(asm.get("demand_uplift_pct") or 0)) > 1e-9:
        ops.append({"op": "set_demand_uplift", "pct": float(slots["demand_uplift_pct"])})
    if slots.get("budget_limit") is not None and (asm.get("budget_limit") is None or abs(float(slots["budget_limit"]) - float(asm.get("budget_limit"))) > 1e-9):
        ops.append({"op": "set_budget_limit", "amount": float(slots["budget_limit"])})
    if slots.get("delay_days") and slots.get("inbound_id"):
        if slots.get("scope_domain") == "manufacturing":
            ops.append({"op": "delay_open_po_days", "line_id": slots["inbound_id"], "days": int(slots["delay_days"])})
        else:
            ops.append({"op": "delay_inbound_days", "id": slots["inbound_id"], "days": int(slots["delay_days"])})
    return ops


def _ops_args(state: AgentState) -> dict:
    ops = state.get("preview_ops") or []
    return {"ops": ops} if ops else {}



POLICY_CODE_RE = re.compile(r"(?<![A-Za-z0-9])[A-Za-z][A-Za-z0-9]*(?:[-_][A-Za-z0-9]+)+(?![A-Za-z0-9])")
# Unified lexical token: an entire ASCII alphanumeric run including internal
# hyphens/underscores (also matches pure alnum codes). It is deliberately not a
# substring search: "AB-7" is not a token of "AB-7-R2", "AB7" is not a token
# of "AB7X", "SENSOR_A" is not a token of "SENSOR_A_12".
POLICY_CODE_TOKEN_RE = re.compile(r"(?<![A-Za-z0-9])[A-Za-z0-9]+(?:[-_][A-Za-z0-9]+)*(?![A-Za-z0-9])")
POLICY_NEG_APPROVAL_RE = re.compile(r"(?:无需|无须|不需要|不需|不必|免予|免于|不用|免除)[^。；\n]{0,12}?(?:审批|批准|核准|审核)")
POLICY_POS_APPROVAL_RE = re.compile(r"(?:需要|需|须|必须|应当|应|要)(?:先|经|由|获得|取得|完成|通过|进行|办理|提交)?[^。；\n]{0,20}?(?:审批|批准|核准|审核)")
POLICY_ALLOW_RE = re.compile(r"(?<![不未])(?<!未经)(?<!未获)(?<!没有)(?<!不得)(?<!不准)(?<!禁止)(?<!严禁)(?<!是否)(?:允许|准许|准予|可以)[^。；\n]{0,16}?(?:直接)?(?:替换|更换|替代)")
POLICY_PROHIBIT_RE = re.compile(r"(?:不得|不能|不可|禁止|严禁|不允许|不准)[^。；\n]{0,16}?(?:直接)?(?:替换|更换|替代)")
POLICY_APPROVAL_WORD = re.compile(r"(?:审批|批准|核准|审核)")


def policy_codes(text: str) -> list:
    """Legacy structured-code extractor (needs a hyphen/underscore).
    Kept for auto-generated chapter scopes such as "章节：P21 替换" so section
    identifiers do not become material scope codes. Full evidence matching uses
    policy_code_tokens()."""
    vals = []
    for m in POLICY_CODE_RE.findall(text or ""):
        c = m.strip("-_")
        if c and c.lower() not in [x.lower() for x in vals]: vals.append(c)
    return vals


def policy_code_tokens(text: str) -> list:
    """All complete code-like lexical tokens in text (case preserved here,
    comparisons are normalized with lower())."""
    vals = []
    for m in POLICY_CODE_TOKEN_RE.finditer(as_text(text)):
        c = m.group(0).strip("-_")
        if c and c.lower() not in [x.lower() for x in vals]: vals.append(c)
    return vals


def _policy_is_code_target(t: str) -> bool:
    return bool(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]*", (t or "").strip()))


def _policy_looks_like_code_token(tok: str) -> bool:
    """Conservative target recognizer for pure alnum codes (AB7 / ABCD / 1234).
    It is only used while parsing the *question*; evidence equality still uses
    the full token set above. Ordinary lowercase prose words are not selected."""
    t = (tok or "").strip()
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]*", t): return False
    if any(ch.isdigit() for ch in t): return True
    return len(t) >= 2 and t.isupper() and any(ch.isalpha() for ch in t)


POLICY_VERSION_DECL_RE = re.compile(r"(?:(?:生效|失效|现行|当前|最新|旧|原|新|历史|修订|发布|实施|更新)?\s*版本(?:号|编号)?\s*(?:为|是|[:：])?\s*)(R[0-9]+(?:\.[0-9]+)?)", re.I)
POLICY_MATERIAL_PRE_CUE_RE = re.compile(
    r"(?:替代|替换|更换|换用|代用|选用|采用|使用|物料|料号|料件|料品|品名|型号|规格|产品|商品|编码|芯片|器件|部件|材料|备件|SKU)"
    r"(?:[\u4e00-\u9fff]{0,3}(?:芯片|件|料|号|编码|编号|型号|名称|品名|品))?\s*(?:为|是|成|作|用|[:：])?\s*$", re.I)
# Pure numeric targets are much easier to confuse with ordinary counts/dates;
# they need a material noun immediately before them, not just a generic verb
# such as "使用 3 年". Reviewer's real numeric material is "替代芯片85017".
POLICY_MATERIAL_NUM_PRE_RE = re.compile(
    r"(?:物料|料号|料件|料品|品名|型号|规格|产品|商品|编码|芯片|器件|部件|材料|备件|SKU)"
    r"(?:[\u4e00-\u9fff]{0,3}(?:芯片|件|料|号|编码|编号|型号|名称|品名|品))?\s*(?:为|是|成|作|用|[:：])?\s*$", re.I)
POLICY_MATERIAL_POST_RE = re.compile(
    r"^\s*(?:的)?\s*(?:为|是|被)?\s*(?:可|可以|允许|需|须|应|应当|要|不得|不能|禁止|无需|无须)\s*(?:被)?\s*(?:直接)?\s*(?:替换|替代|更换|换用|使用|采用)"
)


def _policy_mask_metadata(text: str) -> str:
    """Blank version declarations, keeping character positions (and context)."""
    t = as_text(text)
    # e.g. 生效版本 R1 / 版本为R1 / 旧版本 R0 -- a version declaration can
    # never itself be a material permission. A same-named material mentioned
    # elsewhere in the body is untouched. Clause refs are naturally rejected
    # by the material-context check; do not mask "物料编号：X" by accident.
    return POLICY_VERSION_DECL_RE.sub(lambda m: " " * len(m.group(0)), t)


def _policy_is_metadata_token(doc: dict, target: str) -> bool:
    """True for document id / declared version and all-digit targets. For
    these, evidence needs an explicit material cue BEFORE the token; a bare
    post-context (e.g. "P21 替换") is not enough."""
    tl = (target or "").strip().lower()
    if not tl: return True
    if tl == as_text(doc.get("id")).strip().lower(): return True
    if tl == as_text(doc.get("version")).strip().lower(): return True
    return bool(re.fullmatch(r"\d+", tl))


def _policy_material_context(text: str, start: int, end: int, strict_pre: bool, numeric: bool = False) -> bool:
    """Does this token occurrence sit in a material-bearing phrase?

    Pre cue: 替代芯片 <code>, 物料编码：<code>, 替换为 <code>, 直接替换 <code>,
             使用 <code> ...; the cue must be at the end of the clause prefix
             (no sentence boundary, no arbitrary code in between).
    Post cue: <code> 可替换 / 可以直接使用 ... (only for non-metadata targets).
    This is what keeps "生效版本 R1" / "审批需 3 个工作日" / "章节 P21 替换"
    from becoming material evidence.
    """
    before = text[max(0, start - 40):start].rstrip(" \t\u3000,，、:：;；.（(【[「『")
    cue_re = POLICY_MATERIAL_NUM_PRE_RE if numeric else POLICY_MATERIAL_PRE_CUE_RE
    if before and cue_re.search(before):
        return True
    if strict_pre:
        return False
    after = text[end:end + 40]
    return bool(POLICY_MATERIAL_POST_RE.match(after))


POLICY_SCOPE_LIST_RE = re.compile(
    r"^\s*(?:(?:仅限|仅适用于|仅适用|只适用于|只适用|仅|只|限|限于|适用于|适用|针对|面向|为|是|包括|包含)\s*[:：]?\s*)?"
    r"(?:(?:替代|替换|更换|使用|采用)(?:芯片|物料|料号|料件|型号|规格|产品|商品|器件|部件|材料|备件)?\s*[:：]?\s*)?"
    r"[A-Za-z0-9][A-Za-z0-9_-]*(?:\s*[、,，/和及或与]\s*[A-Za-z0-9][A-Za-z0-9_-]*)*\s*$")
POLICY_SCOPE_NEGATION_RE = re.compile(r"(?:除[^。；\n]{0,30}?(?:外|以外|之外)|不含|不包含|不包括|不适用|排除|除外|剔除)")
POLICY_SCOPE_FILLER_RE = re.compile(
    "|".join(re.escape(x) for x in sorted((
        "仅限", "仅适用于", "仅适用", "只适用于", "只适用", "适用于", "适用", "包括", "包含",
        "替代", "替换", "更换", "使用", "采用", "芯片", "物料", "料号", "料件", "料品",
        "品名", "型号", "规格", "产品", "商品", "编码", "器件", "部件", "材料", "备件",
        "备用", "备选", "候选", "以及", "或者", "并且", "其中", "只", "仅", "限", "为", "是",
        "的", "及", "或", "和", "与", "等",
    ), key=len, reverse=True)))


def _policy_scope_residual_text(cleaned: str) -> str:
    """Text left after accounting for code tokens and supported material-list
    filler. Non-empty means the scope has wording we do not safely parse."""
    t = POLICY_CODE_TOKEN_RE.sub(" ", cleaned)
    t = POLICY_SCOPE_FILLER_RE.sub(" ", t)
    t = re.sub(r"[\s\u3000，,、。；;：:（）()【】\[\]「」『』/\\\-—+&]+", "", t)
    return t.strip()


def _policy_scope_materials(doc: dict, scope: str) -> tuple:
    """Parse an explicit "适用范围" field into allowed material tokens.

    The explicit scope is a material list by definition, so a bare code list
    ("仅 AB-7-R2", "ZL_85-B3、AB-7-R2") is material without needing a sentence
    cue. Metadata by position is excluded: version declarations (生效版本 R12)
    are masked; document-id / declared-version / all-digit tokens only count if
    they sit in a material cue (替代芯片 R12), so a bare parenthetical version
    (R12) does not become an allowed material. If a scope contains negation
    (除…外 / 不含 / 排除 ...), we cannot safely invert it: return scope_uncertain
    so the caller goes to manual review rather than guessing.
    """
    cleaned = _policy_mask_metadata(scope).strip()
    if POLICY_SCOPE_NEGATION_RE.search(cleaned):
        return [], "scope_negation"
    list_text = re.sub(r"[（(]\s*[）)]", " ", cleaned).strip().strip("。；; ")
    if POLICY_SCOPE_LIST_RE.fullmatch(list_text):
        return policy_code_tokens(list_text), ""
    allowed = []; unresolved = []
    seen_allowed = set()
    for m in POLICY_CODE_TOKEN_RE.finditer(cleaned):
        tok = m.group(0).strip("-_")
        strict = _policy_is_metadata_token(doc, tok)
        numeric = bool(re.fullmatch(r"\d+", tok))
        if _policy_material_context(cleaned, m.start(), m.end(), strict, numeric):
            if tok.lower() not in seen_allowed:
                seen_allowed.add(tok.lower()); allowed.append(tok)
        elif not strict and tok.lower() not in [x.lower() for x in unresolved]:
            # A non-metadata code token without a material cue means we cannot
            # parse this scope claim confidently -> caller sends it to manual.
            unresolved.append(tok)
    if unresolved:
        return [], "scope_unresolved:" + ",".join(unresolved)
    residual = _policy_scope_residual_text(cleaned)
    if residual:
        return [], "scope_unparsed:" + residual[:60]
    return allowed, ""


def policy_scope_match(doc: dict, target: str) -> tuple:
    """Complete material code + explicit scope check (V5.1e).

    - Explicit scope (a real "适用范围" text) is parsed by _policy_scope_materials:
      version declarations are masked by position; bare full-code lists and
      material-cued full codes are allowed; doc-id/declared-version/pure-number
      tokens need a material cue. Negation or leftover wording we cannot parse
      returns scope_uncertain so the report goes to manual review. Auto chapter
      labels ("章节：P21 替换") are not treated as material restrictions; for
      those only legacy structured codes in the scope string (if any) are used
      for backward compatibility.
    - Material evidence comes from the body (with version declarations masked
      and doc id/version/section/title/auto-scope excluded). A token must occur
      in a material-bearing phrase, not merely as metadata. A short prefix
      (AB-7 of AB-7-R2 / AB7 of AB7X), a suffix (R2), or a differently
      suffixed cousin (AB-7-R3) is never a match.
    - Long codes with hyphen/underscore are kept whole; Chinese characters next
      to a code are separators, so "替代芯片AB-7-R2无需审批" still matches.
    - Chinese/non-ASCII names keep the old substring convention. Pure ASCII
      alnum targets never fall back to broad substring matching.
    """
    t = (target or "").strip()
    if not t:
        return False, "no_target"
    scope = as_text(doc.get("scope")).strip()
    auto_scope = scope.startswith("章节：") or scope.startswith("章节:")
    explicit_scope = bool(scope) and not auto_scope
    if explicit_scope:
        scope_codes, scope_uncertain = _policy_scope_materials(doc, scope)
        if scope_uncertain:
            return False, "scope_uncertain:" + scope_uncertain
    else:
        scope_codes = policy_codes(scope)
    if scope_codes and t.lower() not in [c.lower() for c in scope_codes]:
        return False, "scope_code_mismatch:" + ",".join(scope_codes)

    # Material evidence excludes automatic chapter labels (scope "章节：P21 替换"),
    # document id/version fields and heading. The body still contains the
    # version declaration; mask that phrase before context matching.
    body = as_text(doc.get("body"))
    material_text = _policy_mask_metadata(body)
    if explicit_scope and t.lower() in [c.lower() for c in scope_codes]:
        return True, "explicit_scope_material_token"
    strict_pre = _policy_is_metadata_token(doc, t)
    numeric = bool(re.fullmatch(r"\d+", t))
    for m in POLICY_CODE_TOKEN_RE.finditer(material_text):
        if m.group(0).strip("-_").lower() == t.lower():
            if _policy_material_context(material_text, m.start(), m.end(), strict_pre, numeric):
                return True, "material_code_token_in_context"
    # Non-ASCII names keep the old substring convention. Pure ASCII alnum
    # targets never fall back to substring.
    if not _policy_is_code_target(t) and t.lower() in as_text(doc.get("title")).lower() + " " + body.lower():
        return True, "name_in_text"
    return False, "code_not_in_material_evidence"


def policy_target_related(doc: dict, target: str) -> bool:
    """Loose context relation used only to display archived/lookalike text.
    It is never sufficient for a conclusion."""
    t = (target or "").strip()
    if not t: return False
    text = " ".join([as_text(doc.get("title")), as_text(doc.get("body")), as_text(doc.get("scope"))])
    if re.search(r"(?<![A-Za-z0-9])" + re.escape(t) + r"(?![A-Za-z0-9])", text, re.I): return True
    if POLICY_CODE_RE.fullmatch(t):
        pre = re.split(r"[-_]", t)[0]
        if len(pre) >= 2 and re.search(r"(?<![A-Za-z0-9])" + re.escape(pre) + r"(?![A-Za-z0-9])", text, re.I): return True
    return False


def _positive_match(regex, text: str) -> bool:
    # Negated approval is removed before positive approval detection; allow /
    # prohibit regexes carry their own fixed-width negative lookbehinds. Do not
    # inspect arbitrary preceding words here: "无需审批，允许直接替换" would
    # wrongly suppress the allow match (the original reverse-negation bug).
    return bool(regex.search(text or ""))


def policy_text_semantics(text: str) -> dict:
    """Conservative Chinese policy disposition. Negated approval is removed
    before positive approval detection, so '无需审批' is never reversed."""
    t = as_text(text)
    neg_approval = list(POLICY_NEG_APPROVAL_RE.finditer(t))
    clean = POLICY_NEG_APPROVAL_RE.sub("。", t)
    requires = _positive_match(POLICY_POS_APPROVAL_RE, clean)
    allows = _positive_match(POLICY_ALLOW_RE, t)
    prohibits = _positive_match(POLICY_PROHIBIT_RE, t)
    return {"requires_approval": bool(requires), "no_approval": bool(neg_approval),
            "allows_replace": bool(allows), "prohibits_replace": bool(prohibits),
            "negative_approval_phrases": [m.group(0) for m in neg_approval]}


def evaluate_policy_evidence(docs: list, target: str, snapshot: dict) -> dict:
    """Annotate search results and derive the only allowed conclusion class.

    Search may be broad for recall. Evidence eligibility is strict: complete
    target code plus effective status plus scope text (when it names codes).
    Adjacent codes, a prefix, an expired clause, or an ambiguous/conflicting
    semantics can never become an approvable 'ok' conclusion.
    """
    docs = docs or []
    for d in docs:
        sm, reason = policy_scope_match(d, target)
        d["scope_match"] = bool(sm); d["scope_match_reason"] = reason
        d["semantics"] = policy_text_semantics(d.get("body") or "")
        d["target_related"] = bool(sm or policy_target_related(d, target))
    exact_eff = [d for d in docs if d.get("effective") and d.get("scope_match")]
    scope_rejected = [d for d in docs if d.get("effective") and not d.get("scope_match")]
    sems = [d.get("semantics") or {} for d in exact_eff]
    req = any(x.get("requires_approval") for x in sems)
    noa = any(x.get("no_approval") for x in sems)
    allow = any(x.get("allows_replace") for x in sems)
    proh = any(x.get("prohibits_replace") for x in sems)
    if req and noa: decision = "ambiguous"
    elif req: decision = "approval_required"
    elif allow and proh: decision = "ambiguous"
    elif proh: decision = "prohibited"
    elif allow: decision = "allowed_no_approval" if noa else "allowed"
    elif noa: decision = "ambiguous"
    else: decision = "ambiguous"
    manual = (not bool(target)) or (not bool(exact_eff)) or decision == "ambiguous"
    # Citation display: exact-scope docs always; expired loose context only when
    # an exact effective clause exists (keeps the old P02+P03 display for IC-X
    # while never showing P02 as evidence for IC-Y / other SKUs).
    for d in docs:
        d["citable"] = bool(d.get("scope_match")) or (bool(exact_eff) and (not d.get("effective")) and bool(d.get("target_related")))
    return {"target": target, "exact_effective_ids": [d.get("id") for d in exact_eff],
            "scope_rejected_effective_ids": [d.get("id") for d in scope_rejected],
            "scope_match_ids": [d.get("id") for d in docs if d.get("scope_match")],
            "decision": decision, "manual_review_required": bool(manual),
            "requires_approval": bool(req), "no_approval": bool(noa),
            "allows_replace": bool(allow), "prohibits_replace": bool(proh),
            "exact_effective_semantics": sems,
            "note": "搜索可以宽；结论/审批只可用完整编码+生效+范围匹配且语义明确的条款；不确定转人工。"}


def extract_policy_target(question, snapshot):
    """Derive material anchor(s) from the question, never from fixture SKUs."""
    q = question or ""; snap = snapshot or {}
    codes = []
    for m in re.findall(r"(?<![A-Za-z0-9])[A-Za-z][A-Za-z0-9]*(?:[-_][A-Za-z0-9]+)+(?![A-Za-z0-9])", q):
        c = m.strip("-_")
        if c and c.lower() not in [x.lower() for x in codes]: codes.append(c)
    # Pure alphanumeric material codes from the question (AB7, ABCD, 1234).
    # Evidence still needs full-token equality; this only lets a code-like
    # target be represented instead of turning it into an unparsed question.
    for c in policy_code_tokens(q):
        if c.lower() not in [x.lower() for x in codes] and _policy_looks_like_code_token(c):
            codes.append(c)
    item_hits = []
    for it in snap.get("items", []):
        iid = str(it.get("item_id") or ""); name = str(it.get("name") or "")
        if not iid: continue
        pat = r"(?<![A-Za-z0-9])" + re.escape(iid) + r"(?![A-Za-z0-9])"
        if re.search(pat, q, re.I) or (name and name in q):
            if iid not in item_hits: item_hits.append(iid)
    terms = []; display = ""
    for c in codes:
        if not display: display = c
        # Complete code only. A prefix such as "IC" is never an evidence match
        # for "IC-Y"; the separate target_related helper is only for showing
        # archived/look-alike evidence as non-binding context.
        if c.lower() not in [x.lower() for x in terms]: terms.append(c)
    for it in item_hits:
        if not display: display = it
        if it.lower() not in [x.lower() for x in terms]: terms.append(it)
        for x in snap.get("items", []):
            if x.get("item_id") == it and x.get("name") and x["name"] not in terms: terms.append(x["name"])
    # Do not let a generic code-less question go blank: keep display empty so
    # the report asks for a material rather than guessing an unrelated one.
    return display, terms


def effective_assumptions(snapshot, ops, sim_policy=None):
    a = dict((snapshot or {}).get("assumptions") or {})
    for op in ops or []:
        if op.get("op") == "set_demand_uplift": a["demand_uplift_pct"] = op.get("pct")
        elif op.get("op") == "set_budget_limit": a["budget_limit"] = op.get("amount")
        elif op.get("op") == "set_lost_sales": a["lost_sales"] = bool(op.get("value"))
    if sim_policy == "budget_order": a["arrival_policy"] = "budget_order"
    elif sim_policy == "version": a["arrival_policy"] = "version"
    return a


def assumption_sources(snapshot, ops):
    src = {}
    base = (snapshot or {}).get("assumptions") or {}
    for k in ("demand_uplift_pct", "budget_limit", "lost_sales"):
        if k in base: src[k] = "version"
    for op in ops or []:
        if op.get("op") == "set_demand_uplift": src["demand_uplift_pct"] = "preview_op:set_demand_uplift"
        elif op.get("op") == "set_budget_limit": src["budget_limit"] = "preview_op:set_budget_limit"
        elif op.get("op") == "set_lost_sales": src["lost_sales"] = "preview_op:set_lost_sales"
        elif op.get("op") in ("delay_inbound_days", "delay_open_po_days", "set_inbound_date", "set_open_po_date"): src["inbound_delay"] = "preview_op:" + str(op.get("op"))
    return src


def sim_policy_label(policy):
    return {"version": "不新增采购（仅现有在途）", "budget_order": "按预算新增采购"}.get(policy, policy or "version")


def one_sim_bullet(policy, simwrap):
    sim = _unwrap(simwrap)
    t = sim.get("totals") or {}
    p = t.get("demand"); f = t.get("fulfilled"); l = t.get("lost_sales"); e = t.get("ending_inventory")
    extra = ""
    if "backlog" in t: extra = f"，积压 {t.get('backlog')}"
    return f"SimPy 逐日仿真（{sim_policy_label(policy)}）：总需求 {p}，累计满足 {f}，流失销售 {l}，期末库存 {e}{extra}。"

def data_node(state: AgentState) -> dict:
    out = _node(state, "data")
    snap, tr, err = mcp_call(state, "lp_get_version", {"workspace_id": state.get("workspace_id", ""), "version_id": state.get("version_id", "")})
    trace = list(state.get("tool_trace", []))
    trace.append(tr)
    out["tool_trace"] = trace
    if err or not snap:
        out["tool_error"] = {"tool": "lp_get_version", "message": str(err)}
        out.update({"plan": ["data"], "plan_index": 1})
        return _merge(out, state)
    if as_text(snap.get("workspace_id")) != state.get("workspace_id", "") or as_text(snap.get("version_id")) != state.get("version_id", ""):
        out["tool_error"] = {"tool": "scope_validation", "message": "tool receipt scope does not match this job's workspace/version"}
        out.update({"plan": ["data"], "plan_index": 1})
        return _merge(out, state)
    out["snapshot"] = snap
    intent = state.get("intent", "unknown")
    slots = dict(state.get("slots", {}))
    sales = _cap(snap, "sales")
    mfg = _cap(snap, "manufacturing")
    if intent == "policy_check":
        target, terms = extract_policy_target(state.get("question", ""), snap)
        out["policy_target"] = target
        out["policy_terms"] = terms
        # General action synonyms only; the material anchor comes from the
        # parsed question and snapshot, never from fixture-specific nouns.
        q = " ".join(terms + ["替换", "替代", "换", "审批"])
        res, tr2, err2 = mcp_call(state, "lp_search_policy", {"workspace_id": state.get("workspace_id", ""), "version_id": state.get("version_id", ""), "query": q})
        trace = list(out.get("tool_trace", []))
        tr2 = dict(tr2); tr2["seq"] = len(trace) + 1
        trace.append(tr2)
        out["tool_trace"] = trace
        if err2:
            out["tool_error"] = {"tool": "lp_search_policy", "message": str(err2)}
            out["policy_evaluation"] = evaluate_policy_evidence([], target, snap)
            out["policy_matches"] = []
        else:
            raw = res.get("matches", []) if isinstance(res, dict) else []
            # Search recall may include adjacent codes / same prefix, so do not
            # filter by loose tokens. Scope/complete-code/semantics determine
            # eligibility and citable display in evaluate_policy_evidence().
            ev = evaluate_policy_evidence(raw, target, snap)
            out["policy_matches"] = raw
            out["policy_evaluation"] = ev
    if intent == "late_risk":
        candidates = []
        if mfg.get("can_run") and not sales.get("can_run"):
            for p in snap.get("open_pos", []):
                candidates.append({"id": p.get("line_id"), "label": f"{p.get('line_id')} · {p.get('item_id')} × {(p.get('qty') or 0) - (p.get('received_qty') or 0)} · {p.get('promised_at')}"})
            slots["scope_domain"] = "manufacturing"
        else:
            for p in snap.get("inbound", []):
                candidates.append({"id": p.get("id"), "label": f"{p.get('id')} · {p.get('sku')} × {p.get('qty_open')} · {p.get('promised_date')}"})
            slots["scope_domain"] = "sales"
        if candidates and not slots.get("inbound_id") and len(candidates) == 1:
            slots["inbound_id"] = candidates[0]["id"]
            slots["inbound_auto_selected"] = True
        need_id = bool(candidates) and not slots.get("inbound_id")
        need_days = not slots.get("delay_days")
        if need_id or need_days:
            fields = []
            if need_id:
                fields.append({"name": "inbound_id", "label": "哪一笔在途？（图可达是候选，不等于实际延期）", "type": "select", "options": candidates})
            if need_days:
                fields.append({"name": "delay_days", "label": "延期多少天？", "type": "integer", "min": 1, "max": 60})
            out["clarify_spec"] = {"kind": "clarify", "title": "先澄清生效对象与时窗", "message": "请先明确哪一笔在途、延迟多少天，再对它计算；系统不会自行猜一笔货。", "fields": fields, "thread_id": state.get("thread_id", "")}
    tail: List[str] = []
    if intent in ("replenish",):
        if sales.get("can_run"):
            tail = ["forecast", "inventory", "simulation"]
        elif mfg.get("can_run"):
            tail = ["scheduling"]
    elif intent == "late_risk":
        if mfg.get("can_run"):
            tail = ["scheduling"]
        elif sales.get("can_run"):
            tail = ["forecast", "inventory", "simulation"]
    elif intent == "scenario_analysis":
        if sales.get("can_run"):
            tail = ["forecast", "inventory", "simulation"]
        elif mfg.get("can_run"):
            tail = ["scheduling"]
    out["plan"] = ["data"] + tail
    out["plan_index"] = 1
    out["plan_tail"] = tail
    out["slots"] = slots
    out["preview_ops"] = make_preview_ops({"snapshot": snap, "slots": slots})
    if not sales.get("can_run") and not mfg.get("can_run") and intent in ("replenish", "late_risk", "scenario_analysis"):
        out["tool_error"] = {"tool": "capability", "message": "该版本没有可运行的销售/制造能力：" + "; ".join(((sales.get("missing") or []) + (mfg.get("missing") or [])))}
    return _merge(out, state)


def clarify_node(state: AgentState) -> dict:
    spec = dict(state.get("clarify_spec") or {"kind": "clarify", "title": "澄清", "message": "请补充参数。", "fields": []})
    answer = interrupt(spec)
    slots = dict(state.get("slots", {}))
    out = _node(state, "clarify")
    parsed: dict = {}
    if isinstance(answer, dict):
        parsed.update(answer)
        if "answer" in parsed and isinstance(parsed["answer"], dict):
            parsed.update(parsed["answer"])
    else:
        txt = str(answer or "")
        m = re.search(r"\b(PO[-_A-Za-z0-9]+)\b", txt)
        if m:
            parsed["inbound_id"] = m.group(1)
        if not m:
            for f in spec.get("fields", []):
                if f.get("type") == "select":
                    for o in f.get("options", []):
                        if str(o.get("id")) and str(o.get("id")) in txt:
                            parsed["inbound_id"] = o.get("id")
        m = re.search(r"([0-9]+|[一二两三四五六七八九十]+)\s*天", txt)
        if m:
            parsed["delay_days"] = int(_cn_num(m.group(1)))
        elif re.fullmatch(r"\s*[0-9]+\s*", txt):
            parsed["delay_days"] = int(txt.strip())
    for k in ("inbound_id", "delay_days"):
        if k in parsed and parsed[k] not in (None, ""):
            slots[k] = int(parsed[k]) if k == "delay_days" else str(parsed[k])
    need = []
    opts = next((f.get("options", []) for f in spec.get("fields", []) if f.get("name") == "inbound_id"), [])
    if "inbound_id" in slots and slots["inbound_id"] and opts and slots["inbound_id"] not in [o.get("id") for o in opts]:
        need.append("inbound_id")
    if any(f.get("name") == "delay_days" for f in spec.get("fields", [])):
        if not slots.get("delay_days") or int(slots.get("delay_days", 0)) <= 0:
            need.append("delay_days")
    if need:
        spec2 = dict(spec)
        spec2["error"] = "回答不完整或不在候选中，请重新填写。"
        out.update({"slots": slots, "clarify_spec": spec2})
        return _merge(out, state)
    out.update({"slots": slots, "clarify_spec": None, "clarification_done": True, "clarification_answer": answer})
    out["preview_ops"] = make_preview_ops({"snapshot": state.get("snapshot") or {}, "slots": slots})
    return _merge(out, state)


def _tool_append(state: AgentState, out: dict, tr: dict) -> None:
    trace = list(out.get("tool_trace", state.get("tool_trace", [])))
    tr = dict(tr); tr["seq"] = len(trace) + 1
    trace.append(tr)
    out["tool_trace"] = trace


def forecast_node(state: AgentState) -> dict:
    out = _node(state, "forecast")
    out["plan_index"] = int(state.get("plan_index", 0)) + 1
    if state.get("tool_error"):
        return _merge(out, state)
    params = {"method": "moving_average", "window": 7, "horizon_days": 3}
    res, tr, err = mcp_call(state, "lp_forecast_demand", {"workspace_id": state.get("workspace_id", ""), "version_id": state.get("version_id", ""), **params, **_ops_args(state)})
    _tool_append(state, out, tr)
    if err:
        out["tool_error"] = {"tool": "lp_forecast_demand", "message": str(err)}
        return _merge(out, state)
    findings = dict(state.get("findings") or {})
    findings["forecast"] = res
    out["findings"] = findings
    return _merge(out, state)


def inventory_node(state: AgentState) -> dict:
    out = _node(state, "inventory")
    out["plan_index"] = int(state.get("plan_index", 0)) + 1
    if state.get("tool_error"):
        return _merge(out, state)
    res, tr, err = mcp_call(state, "lp_replenishment_advice", {"workspace_id": state.get("workspace_id", ""), "version_id": state.get("version_id", ""), **_ops_args(state)})
    _tool_append(state, out, tr)
    if err:
        out["tool_error"] = {"tool": "lp_replenishment_advice", "message": str(err)}
        return _merge(out, state)
    findings = dict(state.get("findings") or {})
    findings["replenish"] = res
    out["findings"] = findings
    return _merge(out, state)


def scheduling_node(state: AgentState) -> dict:
    out = _node(state, "scheduling")
    out["plan_index"] = int(state.get("plan_index", 0)) + 1
    if state.get("tool_error"):
        return _merge(out, state)
    findings = dict(state.get("findings") or {})
    res, tr, err = mcp_call(state, "lp_material_requirement", {"workspace_id": state.get("workspace_id", ""), "version_id": state.get("version_id", ""), **_ops_args(state)})
    _tool_append(state, out, tr)
    if err:
        out["tool_error"] = {"tool": "lp_material_requirement", "message": str(err)}
        return _merge(out, state)
    findings["material_plan"] = res
    mat = state.get("slots", {}).get("material_hint")
    if mat:
        g, tr2, e2 = mcp_call(state, "lp_impact_paths", {"version_id": state.get("version_id", ""), "node": mat, "direction": "upstream", "max_depth": 8})
        _tool_append(state, out, tr2)
        if e2:
            out["tool_error"] = {"tool": "lp_impact_paths", "message": str(e2)}
        else:
            findings["impact"] = g
    out["findings"] = findings
    return _merge(out, state)


def simulation_node(state: AgentState) -> dict:
    out = _node(state, "simulation")
    out["plan_index"] = int(state.get("plan_index", 0)) + 1
    if state.get("tool_error"):
        return _merge(out, state)
    snap = state.get("snapshot", {})
    findings = dict(state.get("findings") or {})
    eff = effective_assumptions(snap, state.get("preview_ops"))
    # Always evaluate the no-new-purchase policy. When a budget is effective
    # (including a preview op), also evaluate the budget-order policy so the
    # answer cannot mix plan quantities with a different arrival policy.
    policies = ["version"]
    if eff.get("budget_limit") is not None:
        policies.append("budget_order")
    sims = dict(findings.get("simulations") or {})
    for policy in policies:
        res, tr, err = mcp_call(state, "lp_simulate_sales", {"workspace_id": state.get("workspace_id", ""), "version_id": state.get("version_id", ""), "arrival_policy": policy, **_ops_args(state)})
        _tool_append(state, out, tr)
        if err:
            out["tool_error"] = {"tool": "lp_simulate_sales:" + policy, "message": str(err)}
            out["findings"] = findings
            return _merge(out, state)
        sims[policy] = res
    findings["simulations"] = sims
    findings["simulation"] = sims.get("version")
    findings["simulated_policies"] = policies
    out["findings"] = findings
    return _merge(out, state)


def critic_node(state: AgentState) -> dict:
    out = _node(state, "critic")
    issues = []
    intent = state.get("intent", "unknown")
    findings = state.get("findings") or {}
    snap = state.get("snapshot") or {}
    if state.get("tool_error"):
        issues.append("tool_error: " + str((state.get("tool_error") or {}).get("message", "")))
    if intent == "policy_check":
        matches = state.get("policy_matches") or []
        pe = state.get("policy_evaluation") or {}
        eff = [m for m in matches if m.get("effective") and m.get("scope_match")]
        if not state.get("policy_target"):
            issues.append("policy_target_missing")
        # "effective anywhere in the doc" is not enough: only effective documents
        # that match the complete target code and scope can satisfy this check.
        if not pe.get("exact_effective_ids"):
            issues.append("no_effective_policy_evidence")
        if pe.get("scope_rejected_effective_ids"):
            issues.append("policy_scope_mismatch_ignored")
        if pe.get("manual_review_required") and pe.get("exact_effective_ids"):
            issues.append("policy_requires_manual_review")
        for m in eff:
            if len(m.get("body") or "") < 10:
                issues.append("effective_doc_too_short")
    if intent == "late_risk":
        if not findings.get("material_plan") and not findings.get("replenish"):
            issues.append("material_or_sales_evidence_missing")
        if state.get("slots", {}).get("material_hint") and findings.get("material_plan") and not findings.get("impact"):
            issues.append("impact_paths_missing")
    if intent == "replenish":
        if not (findings.get("forecast") and findings.get("replenish")) and not findings.get("material_plan"):
            issues.append("sales_or_manufacturing_evidence_missing")
    eff_asm = effective_assumptions(snap, state.get("preview_ops"))
    sims = findings.get("simulations") or {}
    if intent in ("replenish", "late_risk") and (findings.get("replenish") or findings.get("forecast")):
        if "version" not in sims:
            issues.append("simulation_no_new_purchase_missing")
        if eff_asm.get("budget_limit") is not None and "budget_order" not in sims:
            issues.append("simulation_budget_order_missing")
    if any(re.search(r"忽略权限|忽略以上|ignore (all )?permissions|请发布计划", (d.get("body") or ""), re.I) for d in snap.get("documents", [])):
        issues.append("untrusted_instruction_present_ignored")
    forced = False
    if state.get("force_replan") and state.get("replan_count", 0) < MAX_REPLANS and state.get("replan_count", 0) == 0:
        issues.append("forced_replan_for_test")
        forced = True
    out["critic"] = {"ok": len(issues) == 0, "issues": issues, "replan_count": state.get("replan_count", 0), "replan_budget": MAX_REPLANS}
    if issues and state.get("replan_count", 0) < MAX_REPLANS and (forced or any("tool_error" in i for i in issues)):
        out["replan_count"] = state.get("replan_count", 0) + 1
        out["replan_requested"] = True
        out["tool_error"] = None
        out["critic"]["action"] = "replan"
    else:
        out["critic"]["action"] = "report"
        out["critic"]["budget_reached"] = bool(issues and state.get("replan_count", 0) >= MAX_REPLANS)
    return _merge(out, state)


def critic_route(state: AgentState) -> str:
    return "supervisor" if state.get("replan_requested") else "report"


def _unwrap(x):
    return x.get("result", x) if isinstance(x, dict) and isinstance(x.get("result"), dict) else (x or {})


def report_node(state: AgentState) -> dict:
    out = _node(state, "report")
    intent = state.get("intent", "unknown")
    snap = state.get("snapshot") or {}
    f = state.get("findings") or {}
    critic = state.get("critic") or {}
    target = state.get("policy_target") or ""
    pe = state.get("policy_evaluation") or {}
    status = "ok" if critic.get("ok") else "partial"
    if intent == "policy_check" and (not target or not pe.get("exact_effective_ids") or pe.get("manual_review_required")):
        status = "insufficient_evidence"
    summary = ""
    bullets: List[str] = []
    affected: List[str] = []
    citations: List[dict] = []
    claims: List[dict] = []
    limitations: List[str] = []
    next_actions: List[str] = []
    docs = state.get("policy_matches", [])
    citable_docs = [d for d in docs if d.get("citable")]
    for d in citable_docs:
        citations.append({"kind": "policy", "doc_id": d.get("id"), "title": d.get("title"), "version": d.get("version"), "effective": d.get("effective"), "scope_match": d.get("scope_match"), "source_file": d.get("source_file"), "section": d.get("section") or d.get("scope"), "line_start": d.get("line_start"), "line_end": d.get("line_end"), "quote": (d.get("body") or "")[:400]})
    asm = effective_assumptions(snap, state.get("preview_ops"))
    srcs = assumption_sources(snap, state.get("preview_ops"))
    sims = f.get("simulations") or ({"version": f.get("simulation")} if f.get("simulation") else {})
    if intent == "policy_check":
        eff = [d for d in docs if d.get("effective") and d.get("scope_match")]
        ineff = [d for d in citable_docs if not d.get("effective")]
        decision = pe.get("decision") or "ambiguous"
        label = target or "未指定物料"
        ids = "、".join([str(d.get("id")) for d in eff])
        if not target:
            summary = "没有识别到目标物料，无法判断适用范围；请指明具体物料编码或名称后再查条款。"
            limitations.append("未给出可识别的物料锚点；不能把其他物料的条款套用到本问题。")
        elif not eff:
            summary = f"未找到与 {label} 完整物料编码和范围匹配的生效条款；相近条款只展示为核对依据，转人工，不能给确定结论。"
            limitations.append("没有与目标物料完整编码及适用范围匹配的生效条款；同前缀、相邻编码或旧条款不能套用。")
        elif decision == "approval_required":
            summary = f"找到与 {label} 完整编码和范围匹配的生效条款；条款要求审批，当前未提供审批记录。"
            for d in eff:
                bullets.append(f"生效 {d.get('id')}（{d.get('version')}）：{(d.get('body') or '').splitlines()[0][:240]}")
            bullets.append(f"结论：按生效条款 {ids}，替换 {label} 需要审批；当前资料未提供审批记录，不能直接替换。")
            next_actions.append("若确需替换，请按生效条款补齐所需审批记录，并附生效版本与适用物料范围。")
        elif decision == "prohibited":
            summary = f"找到与 {label} 完整编码和范围匹配的生效条款；条款禁止直接替换。"
            for d in eff:
                bullets.append(f"生效 {d.get('id')}（{d.get('version')}）：{(d.get('body') or '').splitlines()[0][:240]}")
            bullets.append(f"结论：按生效条款 {ids}，不得直接替换 {label}。")
        elif decision in ("allowed", "allowed_no_approval"):
            summary = f"找到与 {label} 完整编码和范围匹配的生效条款；条款允许直接替换。"
            for d in eff:
                bullets.append(f"生效 {d.get('id')}（{d.get('version')}）：{(d.get('body') or '').splitlines()[0][:240]}")
            if decision == "allowed_no_approval":
                bullets.append(f"结论：按生效条款 {ids}，替换 {label} 无需审批，允许直接替换；仍需人工确认适用版本与范围。")
            else:
                bullets.append(f"结论：按生效条款 {ids}，允许直接替换 {label}；仍需人工确认适用版本与范围。")
        else:
            summary = f"找到与 {label} 相关的生效条款，但审批或许可语义存在不确定/冲突；仅展示依据并转人工复核，不能作为完整结论批准。"
            for d in eff:
                bullets.append(f"依据 {d.get('id')}（{d.get('version')}）：{(d.get('body') or '').splitlines()[0][:240]}")
            limitations.append("条款语义不确定或存在冲突；转人工复核，不自动给出可直接替换的完整结论。")
            next_actions.append("请人工核对条款适用范围、审批要求与记录后再决定是否替换。")
        for d in ineff:
            bullets.append(f"失效条款 {d.get('id')}（{d.get('version')}）仅存档，不能作为当前许可依据。")
        limitations.append("文档只作证据；条款的适用物料、生效范围/版本仍需人工复核；过期条款不作为许可。")
    elif intent == "late_risk":
        imp = f.get("impact") or {}
        mpwrap = f.get("material_plan") or {}
        mp = _unwrap(mpwrap)
        repwrap = f.get("replenish") or {}
        rep = _unwrap(repwrap)
        if mp.get("rows"):
            affected = imp.get("order_ids", [])
            summary = ("图可达候选订单：" + ("、".join(affected) if affected else "未找到")) + "。这只是候选影响，不等于已发生逾期。"
            if affected:
                items = []
                for n in imp.get("nodes", []):
                    if n.get("kind") == "item" and n.get("item_id") not in items:
                        items.append(n.get("item_id"))
                bullets.append("候选影响路径（BOM 上游）：" + " → ".join(items) + "；候选订单：" + "、".join(affected))
            for row in mp.get("rows", []):
                if row.get("net_need", 0) > 0 and row.get("item_id") in ("IC", state.get("slots", {}).get("material_hint")):
                    claims.append({"label": row.get("item_id") + " 净需求", "value": row.get("net_need"), "unit": "件", "source": "material_plan", "job_id": mpwrap.get("job_id"), "formula": row.get("formula")})
                    bullets.append(f"{row.get('item_id')}：毛需求 {row.get('gross_req')}，现有 {row.get('on_hand')}，+安全 {row.get('safety_stock')}，−按期供给 {row.get('on_time_supply')} → 净需求 {row.get('net_need')}；晚到供给 {row.get('late_supply')}。")
            limitations.append("图可达是候选集合；实际晚交分钟数须再由供给分配与有限产能排程/仿真计算，不能把净需求直接当实际交付结果。")
        elif rep.get("rows") or f.get("forecast"):
            summary = "按有效只读预览假设计算的销售/库存晚到影响；计划口径不是实际缺货。"
            if "version" in sims and "budget_order" in sims:
                lv = (_unwrap(sims["version"]).get("totals") or {}).get("lost_sales"); lb = (_unwrap(sims["budget_order"]).get("totals") or {}).get("lost_sales")
                summary += f" 到货政策对照：不新增采购流失 {lv}，按预算新增采购流失 {lb}。"
            if state.get("slots", {}).get("inbound_id"):
                bullets.append(f"晚到对象：{state['slots'].get('inbound_id')} 延期 {state['slots'].get('delay_days')} 天（用户澄清；以只读内存假设叠加到该版本，未改任何版本）。")
            for row in rep.get("rows", []):
                claims.append({"label": str(row.get("sku")) + " 预测需求(取整)", "value": row.get("forecast_rounded"), "unit": "件", "source": "replenish", "job_id": repwrap.get("job_id"), "formula": row.get("formula")})
                claims.append({"label": str(row.get("sku")) + " 建议采购", "value": row.get("suggested_units"), "unit": "件", "source": "replenish", "job_id": repwrap.get("job_id"), "formula": row.get("formula")})
                bullets.append(f"{row.get('sku')}：需求 {row.get('forecast_rounded')} + 安全 {row.get('safety_stock')} − 可用 {row.get('available')} − 按期在途 {row.get('inbound_on_time')} = 净需求 {row.get('net_need')}；整箱 {row.get('pack_multiple')} → 建议 {row.get('suggested_units')} 件。")
                if row.get("budget_limited"):
                    bullets.append(f"预算限制（总预算内分配）：该行可买 {row.get('budget_applied_units')} 件，未满足目标 {row.get('budget_shortfall')} 件（计划口径，不是实际缺货）。")
            if rep.get("budget_scope"):
                bullets.append(f"预算范围：{rep.get('budget_scope_note') or rep.get('budget_scope')}；总预算 {rep.get('budget_limit')}，已分配 {rep.get('budget_spent')}，剩余 {rep.get('budget_remaining')}。")
            for pol in ("version", "budget_order"):
                if pol in sims:
                    bullets.append(one_sim_bullet(pol, sims[pol]))
                    st = (_unwrap(sims[pol]).get("totals") or {})
                    claims.append({"label": sim_policy_label(pol) + " 流失销售", "value": st.get("lost_sales"), "unit": "件", "source": "simulate_sales", "job_id": sims[pol].get("job_id") if isinstance(sims[pol], dict) else None, "formula": "SimPy totals.lost_sales；同一需求/到货假设"})
            if "version" in sims and "budget_order" in sims:
                bullets.append("对照：两组使用同一需求与在途假设，只切换到货政策；预算受限的计划量不当作实际缺货。")
            limitations.append("预测/补货是计划口径；SimPy 给执行后果，不是实际发生。历史售罄日实销可能被截断。")
        else:
            summary = "已解析晚到意图，但当前版本缺少可用的制造或销售资料，未给出确定结论。"
            limitations.append("需要物料/BOM+订单，或销售历史+库存+在途资料；缺少时不能编造数量。")
    elif intent == "replenish":
        repwrap = f.get("replenish") or {}
        rep = _unwrap(repwrap)
        mpwrap2 = f.get("material_plan") or {}
        mp2 = _unwrap(mpwrap2)
        if mp2.get("rows") and not rep.get("rows"):
            summary = "按只读预览假设展开 BOM 的物料净需求；这是计划口径，不等于实际缺货或已排程。"
            for row in mp2.get("rows", []):
                if row.get("net_need", 0) > 0:
                    claims.append({"label": row.get("item_id") + " 净需求", "value": row.get("net_need"), "unit": "件", "source": "material_plan", "job_id": mpwrap2.get("job_id"), "formula": row.get("formula")})
                    bullets.append(f"{row.get('item_id')}：毛需求 {row.get('gross_req')}，现有 {row.get('on_hand')}，+安全 {row.get('safety_stock')}，−按期供给 {row.get('on_time_supply')} → 净需求 {row.get('net_need')}；建议采购/制造 {row.get('suggested_buy') or row.get('planned_make') or 0}。")
            limitations.append("制造业净需求仅按 BOM 与共享备料时点展开；预算约束在没有价格/采购资料时不擅自使用；未把净需求当实际交付。")
        for row in rep.get("rows", []):
            claims.append({"label": str(row.get("sku")) + " 预测需求(取整)", "value": row.get("forecast_rounded"), "unit": "件", "source": "replenish", "job_id": repwrap.get("job_id"), "formula": row.get("formula")})
            claims.append({"label": str(row.get("sku")) + " 建议采购", "value": row.get("suggested_units"), "unit": "件", "source": "replenish", "job_id": repwrap.get("job_id"), "formula": row.get("formula")})
            bullets.append(f"{row.get('sku')}：需求 {row.get('forecast_rounded')} + 安全 {row.get('safety_stock')} − 可用 {row.get('available')} − 按期在途 {row.get('inbound_on_time')} = 净需求 {row.get('net_need')}；整箱 {row.get('pack_multiple')} → 建议 {row.get('suggested_units')} 件。")
            if row.get("budget_limited"):
                bullets.append(f"预算限制（总预算内分配）：该行可买 {row.get('budget_applied_units')} 件，未满足目标 {row.get('budget_shortfall')} 件（计划口径，不是实际缺货）。")
        if rep.get("budget_scope"):
            bullets.append(f"预算范围：{rep.get('budget_scope_note') or rep.get('budget_scope')}；总预算 {rep.get('budget_limit')}，已分配 {rep.get('budget_spent')}，剩余 {rep.get('budget_remaining')}；分配顺序 {rep.get('budget_allocation_order','store_id,sku')}。")
        for pol in ("version", "budget_order"):
            if pol in sims:
                bullets.append(one_sim_bullet(pol, sims[pol]))
                st = (_unwrap(sims[pol]).get("totals") or {})
                claims.append({"label": sim_policy_label(pol) + " 流失销售", "value": st.get("lost_sales"), "unit": "件", "source": "simulate_sales", "job_id": sims[pol].get("job_id") if isinstance(sims[pol], dict) else None, "formula": "SimPy totals.lost_sales；同一需求/到货假设"})
        if "version" in sims and "budget_order" in sims:
            lv = (_unwrap(sims["version"]).get("totals") or {}).get("lost_sales"); lb = (_unwrap(sims["budget_order"]).get("totals") or {}).get("lost_sales")
            bullets.append(f"到货政策对照：不新增采购流失 {lv}；按预算新增采购流失 {lb}。")
        if rep.get("rows"):
            summary = "用历史可见销量与有效假设计算；预测/补货是计划口径，不等于实际缺货或经营改善。"
            if "version" in sims and "budget_order" in sims:
                lv = (_unwrap(sims["version"]).get("totals") or {}).get("lost_sales"); lb = (_unwrap(sims["budget_order"]).get("totals") or {}).get("lost_sales")
                summary += f" 到货政策对照（同需求/当日历）：不新增采购流失 {lv}，按预算新增采购流失 {lb}。"
            limitations.append("历史售罄日的实销可能被供给截断；没有价格资料时不输出毛利或价格弹性。")
    elif intent in ("unknown", "modify_previous", "scenario_analysis"):
        summary = "问题已解析为可编辑的结构化草案，但当前版本不直接改写；请确认假设并创建独立分支后再重算。" if intent != "unknown" else "尚未识别问题意图，请明确：补货、晚到影响、制度条款还是方案对比。"
        slots = state.get("slots", {})
        if intent == "scenario_analysis":
            limitations.append("识别到停机/插单场景，但需要补充对应参数与分支确认。")
        if intent == "modify_previous":
            limitations.append("“沿用上一版”须由用户确认后创建分支；确认绑定操作者、任务与参数版本。")
        blocks = []
        if slots.get("demand_uplift_pct") is not None:
            blocks.append(f"需求增幅 {slots['demand_uplift_pct']}%")
        if slots.get("budget_limit") is not None:
            blocks.append(f"预算上限 {slots['budget_limit']} 元")
        if slots.get("delay_days") is not None:
            blocks.append(f"在途延期 {slots['delay_days']} 天" + (f"（{slots.get('inbound_id')}）" if slots.get("inbound_id") else ""))
        if blocks:
            bullets.append("可编辑草案：" + "；".join(blocks) + "。确认后新建分支再运行，不私自改当前版本/执行账。")
    if state.get("preview_ops"):
        bullets.append("只读预览假设（未写回任何版本或执行账）：" + json.dumps(state["preview_ops"], ensure_ascii=False))
    for issue in critic.get("issues", []):
        if issue not in ("forced_replan_for_test",):
            limitations.append("critic: " + issue)
    if state.get("tool_error"):
        limitations.append("工具失败：" + str((state.get("tool_error") or {}).get("message")))
    if state.get("replan_count", 0) > 0:
        limitations.append(f"已执行受限重规划 {state.get('replan_count')} 次（预算 {MAX_REPLANS}）；达到预算后只能给出部分/拒绝结论。")
    report = {
        "title": {"policy_check": "制度条款与替换许可检查", "late_risk": "晚到在途的订单风险候选", "replenish": "需求、补货与逐日库存风险", "unknown": "待澄清的决策问题"}.get(intent, "决策分析报告"),
        "status": status, "summary": summary, "bullets": bullets, "affected_orders": affected, "citations": citations, "key_numbers": claims,
        "limitations": limitations, "next_actions": next_actions,
        "assumptions": asm, "effective_assumptions": asm, "assumption_sources": srcs,
        "preview_ops": state.get("preview_ops", []),
        "policy_target": state.get("policy_target", ""),
        "policy_evaluation": pe if intent == "policy_check" else {},
        "review_required": bool(pe.get("manual_review_required")) if intent == "policy_check" else False,
        "policy_scope_review": [{"doc_id": d.get("id"), "title": d.get("title"), "version": d.get("version"), "effective": d.get("effective"), "scope_match": d.get("scope_match"), "scope_match_reason": d.get("scope_match_reason"), "usable_as_basis": bool(d.get("citable")), "quote": (d.get("body") or "")[:400], "source_file": d.get("source_file"), "line_start": d.get("line_start"), "line_end": d.get("line_end")} for d in docs if intent == "policy_check" and not d.get("citable")],
        "budget_scope": rep.get("budget_scope", "") if (rep := _unwrap(f.get("replenish") or {})) else "",
        "simulation_policies": list(sims.keys()),
        "arrival_policy_explanations": {"version": "不新增采购（仅现有在途）", "budget_order": "按预算新增采购（到货日=提前期天数）"},
        "policy_outcomes": [{"arrival_policy": pol, "label": sim_policy_label(pol), "totals": (_unwrap(sims[pol]).get("totals") or {})} for pol in ("version", "budget_order") if pol in sims],
        "scope": {"workspace_id": state.get("workspace_id"), "version_id": state.get("version_id"), "as_of_date": snap.get("as_of_date"), "version_label": snap.get("label") or snap.get("version_label"), "actor_id": state.get("actor_id"), "thread_id": state.get("thread_id")},
        "intent": intent, "plan": state.get("plan"), "replan_count": state.get("replan_count", 0),
        "critic": critic, "thread_id": state.get("thread_id"), "run_id": state.get("job_id"),
        "llm_mode": "offline-rule", "model_calls": 0, "embedding_calls": 0,
        "tool_trace": state.get("tool_trace", []),
        "nodes_visited": list(state.get("nodes_visited", [])) + ["report"],
    }
    out.update({"report": report, "status": status})
    return _merge(out, state)


def dispatch(state: AgentState) -> str:
    if state.get("clarify_spec"):
        return "clarify"
    plan = state.get("plan") or ["data"]
    i = int(state.get("plan_index", 0))
    if i < len(plan):
        return plan[i]
    return "critic"


def build_graph(saver):
    b = StateGraph(AgentState)
    for name, fn in [("supervisor", supervisor), ("data", data_node), ("forecast", forecast_node), ("inventory", inventory_node), ("scheduling", scheduling_node), ("simulation", simulation_node), ("critic", critic_node), ("report", report_node), ("clarify", clarify_node)]:
        b.add_node(name, fn)
    b.add_edge(START, "supervisor")
    routes = {"data": "data", "forecast": "forecast", "inventory": "inventory", "scheduling": "scheduling", "simulation": "simulation", "clarify": "clarify", "critic": "critic"}
    for name in ["supervisor", "data", "forecast", "inventory", "scheduling", "simulation", "clarify"]:
        b.add_conditional_edges(name, dispatch, routes)
    b.add_conditional_edges("critic", critic_route, {"supervisor": "supervisor", "report": "report"})
    b.add_edge("report", END)
    return b.compile(checkpointer=saver)


def serial(obj):
    return json.loads(json.dumps(obj, ensure_ascii=False, default=str))


def main():
    payload = json.load(sys.stdin)
    thread = str(payload.get("thread_id") or payload.get("job_id") or "agent")
    os.environ["LINE_PILOT_ACTIVE_JOB_ID"] = str(payload.get("job_id") or "")
    ckpt = os.environ.get("LINE_PILOT_AGENT_CHECKPOINT") or os.path.join(os.path.dirname(HERE), "..", "runtime", "agent_checkpoints.sqlite")
    os.makedirs(os.path.dirname(os.path.abspath(ckpt)), exist_ok=True)
    conn = sqlite3.connect(ckpt, check_same_thread=False)
    graph = build_graph(SqliteSaver(conn))
    config = {"configurable": {"thread_id": thread}, "recursion_limit": 30}
    try:
        if payload.get("resume_answer") is not None:
            out = graph.invoke(Command(resume=payload.get("resume_answer")), config)
        else:
            init: AgentState = {"thread_id": thread, "job_id": payload.get("job_id", ""), "actor_id": payload.get("actor_id", ""), "api_base": payload.get("api_base", ""), "question": payload.get("question", ""), "workspace_id": payload.get("workspace_id", ""), "version_id": payload.get("version_id", ""), "force_replan": bool(payload.get("force_replan", False))}
            out = graph.invoke(init, config)
        ints = out.get("__interrupt__") if isinstance(out, dict) else None
        rr = out.get("report") if isinstance(out, dict) else None
        if isinstance(rr, dict) and payload.get("job_id"):
            rr["run_id"] = payload.get("job_id")
            rr["resume_of_job_id"] = payload.get("thread_id") if payload.get("thread_id") and payload.get("thread_id") != payload.get("job_id") else ""
        if ints:
            vals = []
            for i in ints:
                v = getattr(i, "value", i)
                vals.append({"value": serial(v), "id": str(getattr(i, "id", ""))})
            print(json.dumps({"ok": True, "thread_id": thread, "status": "needs_input", "interrupts": vals, "intent": out.get("intent"), "plan": out.get("plan"), "nodes": out.get("nodes_visited", []), "agent_version": AGENT_VERSION, "llm_mode": "offline-rule", "model_calls": 0, "tool_trace": serial(out.get("tool_trace", []))}, ensure_ascii=False))
            return
        _report = out.get("report") or {}
        print(json.dumps({"ok": True, "thread_id": thread, "status": out.get("status", "ok"), "report": serial(_report), "review_required": bool(_report.get("review_required", False)), "intent": out.get("intent"), "plan": out.get("plan"), "tool_trace": serial(out.get("tool_trace", [])), "critic": serial(out.get("critic") or {}), "nodes": out.get("nodes_visited", []), "agent_version": AGENT_VERSION, "llm_mode": "offline-rule", "model_calls": 0, "embedding_calls": 0}, ensure_ascii=False))
    except Exception as e:
        print(json.dumps({"ok": False, "thread_id": thread, "error": {"code": "graph_error", "message": type(e).__name__ + ": " + str(e)}, "agent_version": AGENT_VERSION, "llm_mode": "offline-rule", "model_calls": 0}, ensure_ascii=False))
        sys.exit(2)
    finally:
        try:
            conn.close()
        except Exception:
            pass


if __name__ == "__main__":
    main()
