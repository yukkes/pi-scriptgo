#!/usr/bin/env python3
"""Convert multi-page draw.io (.drawio) XML files into draw.io-compatible .drawio.svg files.

Uses only the Python 3 standard library. Each <diagram name="en|ja"> page in a
.drawio file produces <stem>.<name>.drawio.svg with the diagram's <mxfile> XML
embedded in the root <svg content="..."> attribute so the SVG remains directly
editable in draw.io (diagrams.net / VS Code Draw.io Integration).
"""

from __future__ import annotations

import argparse
import html
import math
import pathlib
import re
import sys
import xml.etree.ElementTree as ET
from dataclasses import dataclass, field


SANS_FONT = (
    "Inter, -apple-system, BlinkMacSystemFont, 'Segoe UI', "
    "'Hiragino Kaku Gothic ProN', 'Hiragino Sans', 'Noto Sans JP', "
    "'Yu Gothic', sans-serif"
)
MONO_FONT = (
    "'JetBrains Mono', ui-monospace, SFMono-Regular, Menlo, Monaco, "
    "Consolas, monospace"
)


@dataclass
class Cell:
    id: str
    parent: str
    value: str
    style: dict[str, str]
    vertex: bool = False
    edge: bool = False
    source: str = ""
    target: str = ""
    x: float = 0.0
    y: float = 0.0
    w: float = 0.0
    h: float = 0.0
    relative: bool = False
    points: list[tuple[float, float]] = field(default_factory=list)
    abs_x: float = 0.0
    abs_y: float = 0.0


def parse_style(raw: str) -> dict[str, str]:
    out: dict[str, str] = {}
    if not raw:
        return out
    for part in raw.split(";"):
        part = part.strip()
        if not part:
            continue
        if "=" in part:
            k, v = part.split("=", 1)
            out[k.strip()] = v.strip()
        else:
            out[part] = "1"
    return out


def esc(text: str) -> str:
    return html.escape(text, quote=True)


def parse_rich_lines(raw_value: str) -> list[list[tuple[str, bool, bool, str | None]]]:
    """Parse simple draw.io HTML labels into lines of (text, bold, mono, color)."""
    if not raw_value:
        return []
    text = raw_value.replace("\r\n", "\n").replace("\r", "\n")
    text = re.sub(r"<br\s*/?>", "\n", text, flags=re.IGNORECASE)
    text = re.sub(r"</?(?:div|p)[^>]*>", "\n", text, flags=re.IGNORECASE)
    # Collapse accidental leading/trailing empty lines created by block tags
    raw_lines = text.split("\n")
    while raw_lines and raw_lines[0] == "":
        raw_lines.pop(0)
    while raw_lines and raw_lines[-1] == "":
        raw_lines.pop()

    token_re = re.compile(r"(<[^>]+>)")
    parsed_lines: list[list[tuple[str, bool, bool, str | None]]] = []
    bold = False
    mono = False
    color_stack: list[str | None] = [None]

    for line in raw_lines:
        spans: list[tuple[str, bool, bool, str | None]] = []
        for tok in token_re.split(line):
            if not tok:
                continue
            if tok.startswith("<") and tok.endswith(">"):
                low = tok.lower()
                if low in ("<b>", "<strong>"):
                    bold = True
                elif low in ("</b>", "</strong>"):
                    bold = False
                elif low == "<code>":
                    mono = True
                elif low == "</code>":
                    mono = False
                elif low.startswith("<font"):
                    m = re.search(r'color\s*=\s*["\']?([^"\'\s>]+)', tok, re.IGNORECASE)
                    color_stack.append(m.group(1) if m else color_stack[-1])
                elif low.startswith("<span"):
                    m = re.search(r"color\s*:\s*([^;\"'>]+)", tok, re.IGNORECASE)
                    color_stack.append(m.group(1).strip() if m else color_stack[-1])
                elif low in ("</font>", "</span>"):
                    if len(color_stack) > 1:
                        color_stack.pop()
                continue
            unescaped = html.unescape(tok)
            if unescaped:
                spans.append((unescaped, bold, mono, color_stack[-1]))
        parsed_lines.append(spans)
    return parsed_lines


def resolve_positions(cells: dict[str, Cell]) -> None:
    resolved: dict[str, tuple[float, float]] = {}

    def get_pos(cid: str) -> tuple[float, float]:
        if cid in resolved:
            return resolved[cid]
        c = cells.get(cid)
        if c is None or cid in ("0", "1"):
            resolved[cid] = (0.0, 0.0)
            return (0.0, 0.0)
        if c.relative:
            resolved[cid] = (c.x, c.y)
            return (c.x, c.y)
        px, py = get_pos(c.parent)
        ax, ay = px + c.x, py + c.y
        c.abs_x, c.abs_y = ax, ay
        resolved[cid] = (ax, ay)
        return (ax, ay)

    for cid in cells:
        get_pos(cid)


def anchor_point(cell: Cell, fx: float | None, fy: float | None, other: Cell | None) -> tuple[float, float]:
    cx = cell.abs_x + cell.w / 2.0
    cy = cell.abs_y + cell.h / 2.0
    if fx is not None and fy is not None:
        return (cell.abs_x + cell.w * fx, cell.abs_y + cell.h * fy)
    if other is None:
        return (cx, cy)
    ocx = other.abs_x + other.w / 2.0
    ocy = other.abs_y + other.h / 2.0
    dx = ocx - cx
    dy = ocy - cy
    if abs(dx) >= abs(dy):
        return (cell.abs_x + (cell.w if dx >= 0 else 0.0), cy)
    return (cx, cell.abs_y + (cell.h if dy >= 0 else 0.0))


def rounded_polyline_path(pts: list[tuple[float, float]], radius: float = 8.0) -> str:
    if len(pts) < 2:
        return ""
    if len(pts) == 2:
        return f"M {pts[0][0]:.1f} {pts[0][1]:.1f} L {pts[1][0]:.1f} {pts[1][1]:.1f}"
    parts = [f"M {pts[0][0]:.1f} {pts[0][1]:.1f}"]
    for i in range(1, len(pts) - 1):
        p0, p1, p2 = pts[i - 1], pts[i], pts[i + 1]
        v1x, v1y = p0[0] - p1[0], p0[1] - p1[1]
        v2x, v2y = p2[0] - p1[0], p2[1] - p1[1]
        l1 = math.hypot(v1x, v1y)
        l2 = math.hypot(v2x, v2y)
        if l1 < 1e-3 or l2 < 1e-3:
            continue
        r = min(radius, l1 * 0.45, l2 * 0.45)
        ax = p1[0] + (v1x / l1) * r
        ay = p1[1] + (v1y / l1) * r
        bx = p1[0] + (v2x / l2) * r
        by = p1[1] + (v2y / l2) * r
        parts.append(f"L {ax:.1f} {ay:.1f} Q {p1[0]:.1f} {p1[1]:.1f} {bx:.1f} {by:.1f}")
    parts.append(f"L {pts[-1][0]:.1f} {pts[-1][1]:.1f}")
    return " ".join(parts)


def visual_char_width(ch: str) -> float:
    code = ord(ch)
    if (
        0x1100 <= code <= 0x115F
        or 0x2E80 <= code <= 0xA4CF
        or 0xAC00 <= code <= 0xD7A3
        or 0xF900 <= code <= 0xFAFF
        or 0xFE10 <= code <= 0xFE6F
        or 0xFF00 <= code <= 0xFF60
    ):
        return 1.0
    if ch in "ilI1.,:;|!'\" ":
        return 0.34
    if ch in "mwMW@":
        return 0.78
    return 0.56


def estimate_line_px(spans: list[tuple[str, bool, bool, str | None]], font_size: float) -> float:
    total = 0.0
    for text, bold, mono, _ in spans:
        scale = 1.06 if bold else 1.0
        for ch in text:
            w = 0.62 if (mono and ord(ch) < 0x1100) else visual_char_width(ch)
            total += w * font_size * scale
    return total


def render_text_block(
    lines: list[list[tuple[str, bool, bool, str | None]]],
    x: float,
    y: float,
    w: float,
    h: float,
    style: dict[str, str],
) -> str:
    if not lines:
        return ""
    font_size = float(style.get("fontSize", "12"))
    font_style = int(style.get("fontStyle", "0"))
    base_bold = bool(font_style & 1)
    base_italic = bool(font_style & 2)
    font_color = style.get("fontColor", "#0f172a")
    align = style.get("align", "center")
    valign = style.get("verticalAlign", "middle")
    spacing_top = float(style.get("spacingTop", "0"))
    spacing_left = float(style.get("spacingLeft", "8"))
    spacing_right = float(style.get("spacingRight", "8"))
    is_mono = style.get("fontFamily", "").lower().startswith(("jetbrains", "mono", "courier"))
    base_family = MONO_FONT if is_mono else SANS_FONT

    line_height = font_size * 1.38
    total_h = len(lines) * line_height

    if align == "left":
        tx = x + spacing_left
        anchor = "start"
    elif align == "right":
        tx = x + w - spacing_right
        anchor = "end"
    else:
        tx = x + w / 2.0
        anchor = "middle"

    if valign == "top":
        start_y = y + spacing_top + font_size * 1.05
    elif valign == "bottom":
        start_y = y + h - total_h + font_size * 0.9 - 6.0
    else:
        start_y = y + (h - total_h) / 2.0 + font_size * 0.96

    out: list[str] = []
    for idx, spans in enumerate(lines):
        ly = start_y + idx * line_height
        if not spans:
            continue
        t_attrs = [
            f'x="{tx:.1f}"',
            f'y="{ly:.1f}"',
            f'text-anchor="{anchor}"',
            f'font-family="{esc(base_family)}"',
            f'font-size="{font_size:.1f}"',
            f'fill="{esc(font_color)}"',
        ]
        if base_bold:
            t_attrs.append('font-weight="700"')
        if base_italic:
            t_attrs.append('font-style="italic"')
        inner_parts: list[str] = []
        for seg_text, seg_bold, seg_mono, seg_color in spans:
            sp_attrs: list[str] = []
            if seg_bold and not base_bold:
                sp_attrs.append('font-weight="700"')
            if seg_mono and not is_mono:
                sp_attrs.append(f'font-family="{esc(MONO_FONT)}"')
                sp_attrs.append(f'font-size="{font_size * 0.94:.1f}"')
            if seg_color:
                sp_attrs.append(f'fill="{esc(seg_color)}"')
            if sp_attrs:
                inner_parts.append(f'<tspan {" ".join(sp_attrs)}>{esc(seg_text)}</tspan>')
            else:
                inner_parts.append(esc(seg_text))
        out.append(f'<text {" ".join(t_attrs)}>{"".join(inner_parts)}</text>')
    return "\n  ".join(out)


def render_diagram(diagram_el: ET.Element, source_name: str) -> str:
    model = diagram_el.find("mxGraphModel")
    if model is None:
        raise ValueError(f"diagram {diagram_el.attrib.get('name')} missing mxGraphModel")

    page_w = float(model.attrib.get("pageWidth", "960"))
    page_h = float(model.attrib.get("pageHeight", "540"))

    root = model.find("root")
    if root is None:
        raise ValueError("mxGraphModel missing root")

    cells: dict[str, Cell] = {}
    order: list[str] = []
    for elem in root.findall("mxCell"):
        cid = elem.attrib["id"]
        geom = elem.find("mxGeometry")
        cell = Cell(
            id=cid,
            parent=elem.attrib.get("parent", ""),
            value=elem.attrib.get("value", ""),
            style=parse_style(elem.attrib.get("style", "")),
            vertex=elem.attrib.get("vertex") == "1",
            edge=elem.attrib.get("edge") == "1",
            source=elem.attrib.get("source", ""),
            target=elem.attrib.get("target", ""),
        )
        if geom is not None:
            cell.x = float(geom.attrib.get("x", "0"))
            cell.y = float(geom.attrib.get("y", "0"))
            cell.w = float(geom.attrib.get("width", "0"))
            cell.h = float(geom.attrib.get("height", "0"))
            cell.relative = geom.attrib.get("relative") == "1"
            for arr in geom.findall("Array"):
                if arr.attrib.get("as") == "points":
                    for pt in arr.findall("mxPoint"):
                        cell.points.append(
                            (float(pt.attrib.get("x", "0")), float(pt.attrib.get("y", "0")))
                        )
        cells[cid] = cell
        order.append(cid)

    resolve_positions(cells)

    # Collect edge-label children so they render on top of edges cleanly
    edge_labels: dict[str, list[Cell]] = {}
    for cid in order:
        c = cells[cid]
        if c.vertex and c.parent in cells and cells[c.parent].edge:
            edge_labels.setdefault(c.parent, []).append(c)

    markers: dict[str, str] = {}

    def marker_id(color: str, kind: str) -> str:
        key = f"{kind}_{color.lstrip('#').lower()}"
        if key not in markers:
            if kind == "open":
                markers[key] = (
                    f'<marker id="m_{key}" viewBox="0 0 10 10" refX="8.5" refY="5" '
                    f'markerWidth="7" markerHeight="7" orient="auto-start-reverse">'
                    f'<path d="M 1.5 1.5 L 8.5 5 L 1.5 8.5" fill="none" '
                    f'stroke="{esc(color)}" stroke-width="1.6" stroke-linecap="round" '
                    f'stroke-linejoin="round"/></marker>'
                )
            else:
                markers[key] = (
                    f'<marker id="m_{key}" viewBox="0 0 10 10" refX="8.5" refY="5" '
                    f'markerWidth="7" markerHeight="7" orient="auto-start-reverse">'
                    f'<path d="M 1 1.5 L 9 5 L 1 8.5 z" fill="{esc(color)}"/></marker>'
                )
        return f"m_{key}"

    vertex_svgs: list[str] = []
    edge_svgs: list[str] = []

    for cid in order:
        c = cells[cid]
        if cid in ("0", "1"):
            continue
        if c.vertex and c.parent in cells and cells[c.parent].edge:
            continue  # handled with parent edge

        if c.vertex:
            st = c.style
            fill = st.get("fillColor", "#ffffff")
            stroke = st.get("strokeColor", "#cbd5e1")
            stroke_w = float(st.get("strokeWidth", "1.4"))
            dashed = st.get("dashed") == "1"
            dash_attr = ' stroke-dasharray="5 4"' if dashed else ""
            shadow_attr = ' filter="url(#cardShadow)"' if st.get("shadow") == "1" else ""
            is_text_only = st.get("text") == "1" or (fill == "none" and stroke == "none")

            parts: list[str] = []
            if not is_text_only:
                fill_val = "none" if fill == "none" else fill
                stroke_val = "none" if stroke == "none" else stroke
                if st.get("swimlane") == "1":
                    hdr_h = float(st.get("startSize", "30"))
                    body_fill = st.get("bodyFillColor", "#ffffff")
                    rx = 10.0
                    parts.append(
                        f'<rect x="{c.abs_x:.1f}" y="{c.abs_y:.1f}" width="{c.w:.1f}" '
                        f'height="{c.h:.1f}" rx="{rx:.1f}" fill="{esc(body_fill)}" '
                        f'stroke="{esc(stroke_val)}" stroke-width="{stroke_w:.1f}"{dash_attr}{shadow_attr}/>'
                    )
                    parts.append(
                        f'<path d="M {c.abs_x + rx:.1f} {c.abs_y:.1f} '
                        f'H {c.abs_x + c.w - rx:.1f} '
                        f'Q {c.abs_x + c.w:.1f} {c.abs_y:.1f} {c.abs_x + c.w:.1f} {c.abs_y + rx:.1f} '
                        f'V {c.abs_y + hdr_h:.1f} H {c.abs_x:.1f} V {c.abs_y + rx:.1f} '
                        f'Q {c.abs_x:.1f} {c.abs_y:.1f} {c.abs_x + rx:.1f} {c.abs_y:.1f} Z" '
                        f'fill="{esc(fill_val)}" stroke="{esc(stroke_val)}" stroke-width="{stroke_w:.1f}"/>'
                    )
                    lines = parse_rich_lines(c.value)
                    hdr_style = dict(st)
                    hdr_style.setdefault("verticalAlign", "middle")
                    parts.append(render_text_block(lines, c.abs_x, c.abs_y, c.w, hdr_h, hdr_style))
                elif st.get("ellipse") == "1":
                    parts.append(
                        f'<ellipse cx="{c.abs_x + c.w/2:.1f}" cy="{c.abs_y + c.h/2:.1f}" '
                        f'rx="{c.w/2:.1f}" ry="{c.h/2:.1f}" fill="{esc(fill_val)}" '
                        f'stroke="{esc(stroke_val)}" stroke-width="{stroke_w:.1f}"{dash_attr}{shadow_attr}/>'
                    )
                    parts.append(render_text_block(parse_rich_lines(c.value), c.abs_x, c.abs_y, c.w, c.h, st))
                else:
                    if st.get("rounded") == "1":
                        arc = float(st.get("arcSize", "12"))
                        rx = min(c.h / 2.0, max(6.0, min(c.w, c.h) * arc / 100.0)) if arc >= 40 else min(12.0, arc)
                    else:
                        rx = 0.0
                    parts.append(
                        f'<rect x="{c.abs_x:.1f}" y="{c.abs_y:.1f}" width="{c.w:.1f}" '
                        f'height="{c.h:.1f}" rx="{rx:.1f}" fill="{esc(fill_val)}" '
                        f'stroke="{esc(stroke_val)}" stroke-width="{stroke_w:.1f}"{dash_attr}{shadow_attr}/>'
                    )
                    parts.append(render_text_block(parse_rich_lines(c.value), c.abs_x, c.abs_y, c.w, c.h, st))
            else:
                parts.append(render_text_block(parse_rich_lines(c.value), c.abs_x, c.abs_y, c.w, c.h, st))

            vertex_svgs.append("\n  ".join(p for p in parts if p))

        elif c.edge:
            st = c.style
            stroke = st.get("strokeColor", "#475569")
            stroke_w = float(st.get("strokeWidth", "1.7"))
            dashed = st.get("dashed") == "1"
            dash_attr = ' stroke-dasharray="5 4"' if dashed else ""
            src = cells.get(c.source)
            tgt = cells.get(c.target)
            if src is None or tgt is None:
                continue

            exit_x = float(st["exitX"]) if "exitX" in st else None
            exit_y = float(st["exitY"]) if "exitY" in st else None
            entry_x = float(st["entryX"]) if "entryX" in st else None
            entry_y = float(st["entryY"]) if "entryY" in st else None

            p_start = anchor_point(src, exit_x, exit_y, tgt)
            p_end = anchor_point(tgt, entry_x, entry_y, src)

            pts: list[tuple[float, float]] = [p_start]
            if c.points:
                pts.extend(c.points)
            elif st.get("edgeStyle") == "orthogonalEdgeStyle":
                # Create a clean 2-bend orthogonal elbow when misaligned
                dx = abs(p_end[0] - p_start[0])
                dy = abs(p_end[1] - p_start[1])
                if dx > 4 and dy > 4:
                    horiz_exit = exit_x in (0.0, 1.0) or (exit_x is None and dx >= dy)
                    if horiz_exit:
                        mid_x = (p_start[0] + p_end[0]) / 2.0
                        pts.append((mid_x, p_start[1]))
                        pts.append((mid_x, p_end[1]))
                    else:
                        mid_y = (p_start[1] + p_end[1]) / 2.0
                        pts.append((p_start[0], mid_y))
                        pts.append((p_end[0], mid_y))
            pts.append(p_end)

            end_arrow = st.get("endArrow", "block")
            start_arrow = st.get("startArrow", "none")
            m_attrs = ""
            if end_arrow != "none":
                mid = marker_id(stroke, "open" if end_arrow == "open" else "block")
                m_attrs += f' marker-end="url(#{mid})"'
            if start_arrow != "none":
                mid = marker_id(stroke, "open" if start_arrow == "open" else "block")
                m_attrs += f' marker-start="url(#{mid})"'

            d = rounded_polyline_path(pts, radius=8.0)
            edge_svgs.append(
                f'<path d="{d}" fill="none" stroke="{esc(stroke)}" '
                f'stroke-width="{stroke_w:.1f}" stroke-linecap="round" '
                f'stroke-linejoin="round"{dash_attr}{m_attrs}/>'
            )

            # Render edge label if present on the edge itself or as a child cell
            label_texts: list[tuple[str, dict[str, str], tuple[float, float]]] = []
            # Compute midpoint along polyline
            seg_lens = [
                math.hypot(pts[i + 1][0] - pts[i][0], pts[i + 1][1] - pts[i][1])
                for i in range(len(pts) - 1)
            ]
            total_len = sum(seg_lens) or 1.0
            half = total_len / 2.0
            acc = 0.0
            mid_pt = pts[0]
            for i, sl in enumerate(seg_lens):
                if acc + sl >= half:
                    t = (half - acc) / (sl or 1.0)
                    mid_pt = (
                        pts[i][0] + (pts[i + 1][0] - pts[i][0]) * t,
                        pts[i][1] + (pts[i + 1][1] - pts[i][1]) * t,
                    )
                    break
                acc += sl

            if c.value:
                lx = mid_pt[0] + float(st.get("labelOffsetX", "0"))
                ly = mid_pt[1] + float(st.get("labelOffsetY", "0"))
                label_texts.append((c.value, st, (lx, ly)))
            for child in edge_labels.get(cid, []):
                if child.value:
                    lx = mid_pt[0] + child.x
                    ly = mid_pt[1] + child.y
                    label_texts.append((child.value, child.style, (lx, ly)))

            for lval, lst, (lx, ly) in label_texts:
                lines = parse_rich_lines(lval)
                fsize = float(lst.get("fontSize", "10.5"))
                bg = lst.get("labelBackgroundColor", "#ffffff")
                max_w = max((estimate_line_px(ln, fsize) for ln in lines), default=24.0)
                box_w = max_w + 12.0
                box_h = len(lines) * fsize * 1.38 + 6.0
                bx = lx - box_w / 2.0
                by = ly - box_h / 2.0
                if bg != "none":
                    edge_svgs.append(
                        f'<rect x="{bx:.1f}" y="{by:.1f}" width="{box_w:.1f}" '
                        f'height="{box_h:.1f}" rx="4" fill="{esc(bg)}" fill-opacity="0.94"/>'
                    )
                lst_copy = dict(lst)
                lst_copy.setdefault("fontSize", str(fsize))
                lst_copy.setdefault("fontColor", "#334155")
                lst_copy["align"] = "center"
                lst_copy["verticalAlign"] = "middle"
                edge_svgs.append(render_text_block(lines, bx, by, box_w, box_h, lst_copy))

    # Build embedded single-page <mxfile> XML for draw.io round-trip editing
    embedded_root = ET.Element(
        "mxfile",
        {
            "host": "pi-scriptgo",
            "modified": "2026-12-05T00:00:00.000Z",
            "agent": "drawio_to_svg.py",
            "version": "24.7.0",
            "type": "device",
        },
    )
    embedded_root.append(diagram_el)
    embedded_xml = ET.tostring(embedded_root, encoding="unicode")

    defs_block = [
        '<filter id="cardShadow" x="-8%" y="-8%" width="116%" height="122%">',
        '  <feDropShadow dx="0" dy="2" stdDeviation="3" flood-color="#0f172a" flood-opacity="0.08"/>',
        "</filter>",
    ]
    defs_block.extend(markers.values())

    svg = (
        f'<?xml version="1.0" encoding="UTF-8"?>\n'
        f'<!-- Generated from {esc(source_name)} ({esc(diagram_el.attrib.get("name", ""))}) '
        f'by docs/scripts/drawio_to_svg.py. Open in draw.io to edit. -->\n'
        f'<svg xmlns="http://www.w3.org/2000/svg" '
        f'viewBox="0 0 {page_w:.0f} {page_h:.0f}" '
        f'width="{page_w:.0f}" height="{page_h:.0f}" '
        f'role="img" aria-label="{esc(diagram_el.attrib.get("name", source_name))}" '
        f'content="{esc(embedded_xml)}">\n'
        f'  <defs>\n    ' + "\n    ".join(defs_block) + "\n  </defs>\n"
        f'  <rect x="0.5" y="0.5" width="{page_w - 1:.0f}" height="{page_h - 1:.0f}" '
        f'rx="14" fill="#ffffff" stroke="#e2e8f0" stroke-width="1"/>\n'
        f'  <g id="vertices">\n  ' + "\n  ".join(vertex_svgs) + "\n  </g>\n"
        f'  <g id="edges">\n  ' + "\n  ".join(edge_svgs) + "\n  </g>\n"
        f"</svg>\n"
    )
    return svg


def convert_file(src_path: pathlib.Path, out_dir: pathlib.Path) -> list[pathlib.Path]:
    tree = ET.parse(src_path)
    root = tree.getroot()
    if root.tag != "mxfile":
        raise ValueError(f"{src_path}: expected <mxfile> root, got <{root.tag}>")
    written: list[pathlib.Path] = []
    for diag in root.findall("diagram"):
        page_name = diag.attrib.get("name", "page").strip().lower()
        svg_text = render_diagram(diag, src_path.name)
        out_path = out_dir / f"{src_path.stem}.{page_name}.drawio.svg"
        out_path.write_text(svg_text, encoding="utf-8")
        written.append(out_path)
    return written


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--src",
        type=pathlib.Path,
        default=pathlib.Path(__file__).resolve().parent.parent / "diagrams" / "src",
        help="Directory containing .drawio source files",
    )
    parser.add_argument(
        "--out",
        type=pathlib.Path,
        default=pathlib.Path(__file__).resolve().parent.parent / "diagrams",
        help="Output directory for .drawio.svg files",
    )
    args = parser.parse_args(argv)
    args.out.mkdir(parents=True, exist_ok=True)
    drawio_files = sorted(args.src.glob("*.drawio"))
    if not drawio_files:
        print(f"No .drawio files found in {args.src}", file=sys.stderr)
        return 1
    total = 0
    for src in drawio_files:
        outputs = convert_file(src, args.out)
        for p in outputs:
            print(f"wrote {p.relative_to(args.out.parent)}")
            total += 1
    print(f"done: {total} SVG files generated from {len(drawio_files)} .drawio sources")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
