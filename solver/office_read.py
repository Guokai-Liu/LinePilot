#!/usr/bin/env python3
"""Read XLSX/DOCX bytes from stdin and print JSON only. No macros, no formulas.

Usage: python office_read.py xlsx|docx < file
XLSX cells are read data_only=True; formula expressions are never evaluated.
Leading-zero number formats are formatted back to text; dates become ISO dates.
DOCX paragraphs/heading styles are turned into Markdown-like headings so the Go
policy parser can keep section line positions.
"""
import io, json, re, sys, zipfile
from datetime import date, datetime


def scalar(v, cell=None):
    if v is None:
        return ""
    if isinstance(v, bool):
        return "true" if v else "false"
    if isinstance(v, datetime):
        return v.date().isoformat()
    if isinstance(v, date):
        return v.isoformat()
    if isinstance(v, float) and v.is_integer():
        # Excel leading-zero format: preserve via number_format (e.g. 00000).
        fmt = getattr(cell, "number_format", "") if cell is not None else ""
        if fmt and re.fullmatch(r"0+", fmt):
            return str(int(v)).zfill(len(fmt))
        return str(int(v))
    return str(v).strip()


def read_xlsx(raw):
    from openpyxl import load_workbook
    wb = load_workbook(io.BytesIO(raw), read_only=True, data_only=True, keep_links=False)
    sheets = []
    try:
        for ws in wb.worksheets:
            rows = []
            for row in ws.iter_rows(min_row=1, max_row=min(ws.max_row or 0, 50001), values_only=False):
                vals = [scalar(c.value, c) for c in row]
                if any(x != "" for x in vals):
                    rows.append(vals)
            sheets.append({"name": ws.title, "rows": rows})
    finally:
        wb.close()
    return {"sheets": sheets, "sheet_names": [s["name"] for s in sheets]}


def read_docx(raw):
    # Standard library only: read word/document.xml and body paragraphs/tables.
    ns = {"w": "http://schemas.openxmlformats.org/wordprocessingml/2006/main"}
    import xml.etree.ElementTree as ET
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        try:
            xml = z.read("word/document.xml")
        except KeyError:
            raise ValueError("DOCX 缺少 word/document.xml")
        root = ET.fromstring(xml)
    body = root.find("w:body", ns)
    lines = []
    def para_text(p):
        return "".join(t.text or "" for t in p.findall(".//w:t", ns)).strip()
    def walk(el):
        for ch in list(el):
            tag = ch.tag.rsplit("}", 1)[-1]
            if tag == "p":
                text = para_text(ch)
                if not text:
                    lines.append("")
                    continue
                style_el = ch.find("w:pPr/w:pStyle", ns)
                style = style_el.get("{%s}val" % ns["w"]) if style_el is not None else ""
                level = 0
                if style:
                    m = re.search(r"(\d+)", style)
                    if m and ("Heading" in style or "标题" in style or "heading" in style.lower()):
                        level = int(m.group(1))
                    elif "heading" in style.lower() or "标题" in style:
                        level = 1
                if level:
                    lines.append("#" * min(6, level) + " " + text)
                else:
                    lines.append(text)
            elif tag == "tbl":
                # table rows are represented as pipe-separated lines; enough for evidence search.
                for tr in ch.findall("w:tr", ns):
                    cells = [" ".join(para_text(p) for p in tc.findall("w:p", ns)).strip() for tc in tr.findall("w:tc", ns)]
                    lines.append(" | ".join(cells))
            elif tag in ("sectPr",):
                continue
            else:
                walk(ch)
    if body is not None:
        walk(body)
    return {"text": "\n".join(lines), "paragraphs": len(lines)}


def main():
    kind = sys.argv[1].lower() if len(sys.argv) > 1 else ""
    raw = sys.stdin.buffer.read()
    try:
        if kind == "xlsx":
            print(json.dumps(read_xlsx(raw), ensure_ascii=False))
        elif kind == "docx":
            print(json.dumps(read_docx(raw), ensure_ascii=False))
        else:
            raise ValueError("supported kinds: xlsx, docx")
    except Exception as e:  # structured error; Go decides
        print(json.dumps({"error": type(e).__name__ + ": " + str(e)}, ensure_ascii=False))
        sys.exit(2)


if __name__ == "__main__":
    main()
