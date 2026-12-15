"""Capture aggregate report data once and render immutable, portable artifacts."""
from __future__ import annotations

import csv
import hashlib
import html
import json
import math
import os
import re
import shutil
import tempfile
from datetime import UTC, date, datetime
from decimal import Decimal
from pathlib import Path
from typing import Any
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit
from uuid import uuid4
from xml.sax.saxutils import escape

import polars as pl
import psycopg
from psycopg.rows import dict_row
from reportlab.graphics.shapes import Drawing, Rect, String
from reportlab.lib import colors
from reportlab.lib.pagesizes import landscape, letter
from reportlab.lib.styles import getSampleStyleSheet
from reportlab.platypus import LongTable, Paragraph, SimpleDocTemplate, Spacer, TableStyle

from .report_queries import REPORTS

METHODOLOGY = "quality-reports-1.0.0"
FORMATS = ("html", "pdf", "csv", "parquet")
META_COLUMNS = ("snapshot_id", "generated_at", "methodology_version", "period_start", "period_end", "source_filter", "source_citations", "row_kind")


def _value(value: Any) -> Any:
    if isinstance(value, (datetime, date)):
        return value.isoformat()
    if isinstance(value, Decimal):
        value = float(value)
    if isinstance(value, float) and not math.isfinite(value):
        return None
    return value


def _citation_url(raw: str) -> str:
    """Keep only safe dataset identifiers in source links."""
    try:
        url = urlsplit(raw)
        if url.scheme not in ("http", "https") or not url.hostname or url.username or url.password:
            return ""
        safe = re.compile(r"^[A-Za-z0-9_.-]+$")
        query = urlencode([(k, v) for k, v in parse_qsl(url.query) if k in ("id", "f") and safe.fullmatch(v)])
        fragment = url.fragment if safe.fullmatch(url.fragment) else ""
        return urlunsplit((url.scheme, url.netloc, url.path, query, fragment))
    except ValueError:
        return ""


def _json(value: Any) -> str:
    return json.dumps(value, sort_keys=True, ensure_ascii=False, allow_nan=False, separators=(",", ":"))


def capture(dsn: str, start: datetime, end: datetime, source: str | None = None) -> dict:
    if start.tzinfo is None or end.tzinfo is None or start >= end:
        raise ValueError("period must contain timezone-aware timestamps with start before end")
    start, end = start.astimezone(UTC), end.astimezone(UTC)
    params = {"start": start, "end": end, "source": source}
    with psycopg.connect(dsn, row_factory=dict_row) as connection:
        connection.execute("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY")
        sources = connection.execute(
            "SELECT id,municipality,metadata_endpoint FROM sources WHERE (%(source)s::text IS NULL OR id=%(source)s) ORDER BY id", params
        ).fetchall()
        if source and not sources:
            raise ValueError("source not found")
        data = {}
        for name, spec in REPORTS.items():
            rows = connection.execute(spec["sql"], params).fetchall()
            data[name] = [
                {key: (int(row[key]) if kind == "int" and row[key] is not None else _value(row[key]))
                 for key, kind in spec["columns"].items()}
                for row in rows
            ]
    return {
        "snapshotId": str(uuid4()), "generatedAt": datetime.now(UTC).isoformat(),
        "methodologyVersion": METHODOLOGY,
        "period": {"start": start.isoformat(), "end": end.isoformat(), "source": source},
        "sources": [{"id": s["id"], "municipality": s["municipality"], "url": _citation_url(s["metadata_endpoint"])} for s in sources],
        "reports": data,
    }


def _label(name: str) -> str:
    return name.replace("_", " ").title()


def _display(value: Any) -> str:
    if value is None:
        return "—"
    if isinstance(value, float):
        return f"{value:.2f}".rstrip("0").rstrip(".")
    return str(value)


def _safe_csv(value: Any) -> Any:
    if value is None:
        return ""
    if isinstance(value, str) and value.lstrip().startswith(("=", "+", "-", "@", "\t", "\r", "\n")):
        return "'" + value
    return value


def _metadata(snapshot: dict) -> dict:
    return dict(zip(META_COLUMNS, (
        snapshot["snapshotId"], snapshot["generatedAt"], snapshot["methodologyVersion"],
        snapshot["period"]["start"], snapshot["period"]["end"], snapshot["period"]["source"],
        _json(snapshot["sources"]), "data",
    ), strict=True))


def _bars(rows: list[dict], metric: str) -> list[tuple[str, float]]:
    available = [r for r in rows if isinstance(r.get(metric), (int, float)) and r[metric] >= 0]
    available.sort(key=lambda r: (-r[metric], _json(r)))
    return [(" / ".join(str(v) for k, v in sorted(r.items()) if k != metric and isinstance(v, str))[:55] or "Total", float(r[metric])) for r in available[:8]]


def _html(snapshot: dict, name: str, spec: dict, rows: list[dict]) -> str:
    esc = lambda x: html.escape(str(x), quote=True)
    columns = list(spec["columns"])
    bars = _bars(rows, spec["metric"])
    maximum = max((value for _, value in bars), default=0) or 1
    chart = "".join(
        f'<div class="bar"><span>{esc(label)}</span><i style="width:{value / maximum * 100:.2f}%"></i><b>{esc(_display(value))}</b></div>'
        for label, value in bars
    )
    headers = "".join(f"<th>{esc(_label(c))}</th>" for c in columns)
    body = "".join("<tr>" + "".join(f"<td>{esc(_display(row.get(c)))}</td>" for c in columns) + "</tr>" for row in rows)
    sources = "".join(
        f'<li>{esc(s["id"])} · {esc(s["municipality"])}' + (f' · <a href="{esc(s["url"])}">Source metadata</a>' if s["url"] else "") + "</li>"
        for s in snapshot["sources"]
    )
    period = snapshot["period"]
    return f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{esc(spec["title"])}</title><style>
body{{font:16px system-ui,sans-serif;color:#172b3a;background:#f5f7fa;margin:0}}main{{max-width:1100px;margin:auto;padding:32px;background:white}}
h1,h2{{color:#173f55}}.meta{{color:#465968;line-height:1.6}}table{{border-collapse:collapse;width:100%;font-size:14px}}th,td{{text-align:left;border-bottom:1px solid #dbe3e8;padding:9px;overflow-wrap:anywhere}}th{{background:#e8f0f4}}
.bar{{display:grid;grid-template-columns:minmax(120px,32%) 1fr 60px;align-items:center;gap:10px;margin:8px 0;font-size:13px}}.bar i{{display:block;background:#287b9c;height:12px;max-width:100%}}@media print{{main{{padding:0}}}}
</style></head><body><main><p>PermitSignal · Quality reports</p><h1>{esc(spec["title"])}</h1>
<p class="meta">Snapshot {esc(snapshot["snapshotId"])}<br>Generated {esc(snapshot["generatedAt"])} · Methodology {esc(snapshot["methodologyVersion"])}<br>
Period [{esc(period["start"])}, {esc(period["end"])}) · Source {esc(period["source"] or "all")}</p>
<h2>Methodology</h2><p>{esc(spec["method"])}</p>
<h2>{esc(_label(spec["metric"]))} · highest values</h2>{chart or "<p>No observations.</p>"}
<h2>Data</h2><table><thead><tr>{headers}</tr></thead><tbody>{body}</tbody></table>
<h2>Source references</h2><ul>{sources or "<li>No registered sources.</li>"}</ul>
</main></body></html>
"""


def _pdf(path: Path, snapshot: dict, spec: dict, rows: list[dict]) -> None:
    styles = getSampleStyleSheet()
    styles["BodyText"].fontSize = 9
    styles["BodyText"].leading = 12
    columns = list(spec["columns"])
    period = snapshot["period"]
    para = lambda text, style="BodyText": Paragraph(escape(str(text)), styles[style])
    doc = SimpleDocTemplate(str(path), pagesize=landscape(letter), rightMargin=32, leftMargin=32, topMargin=30, bottomMargin=30,
                            title=spec["title"], author="PermitSignal", invariant=1)
    story = [para(spec["title"], "Title"),
             para(f'Snapshot {snapshot["snapshotId"]} · Generated {snapshot["generatedAt"]}'),
             para(f'Methodology {snapshot["methodologyVersion"]} · Period [{period["start"]}, {period["end"]}) · Source {period["source"] or "all"}'),
             Spacer(1, 10), para("Methodology", "Heading2"), para(spec["method"]), Spacer(1, 8)]
    bars = _bars(rows, spec["metric"])
    if bars:
        story.append(para(f'{_label(spec["metric"])} · highest values', "Heading2"))
        drawing = Drawing(680, 18 * len(bars))
        maximum = max(v for _, v in bars) or 1
        for i, (label, value) in enumerate(bars):
            y = 18 * (len(bars) - i - 1)
            drawing.add(String(0, y + 3, label[:45], fontSize=8))
            drawing.add(Rect(275, y + 2, 330 * value / maximum, 11, fillColor=colors.HexColor("#287b9c"), strokeColor=None))
            drawing.add(String(612, y + 3, _display(value), fontSize=8))
        story.append(drawing)
    story.append(para("Data", "Heading2"))
    if rows:
        cells = [[para(_label(c)) for c in columns]] + [[para(_display(row.get(c))) for c in columns] for row in rows]
        table = LongTable(cells, colWidths=[710 / len(columns)] * len(columns), repeatRows=1, hAlign="LEFT")
        table.setStyle(TableStyle([("BACKGROUND", (0, 0), (-1, 0), colors.HexColor("#e8f0f4")),
                                   ("VALIGN", (0, 0), (-1, -1), "TOP"),
                                   ("LINEBELOW", (0, 0), (-1, -1), .3, colors.lightgrey)]))
        story.append(table)
    else:
        story.append(para("No observations in the selected period."))
    story.append(para("Source references", "Heading2"))
    story.extend(para(f'{s["id"]} · {s["municipality"]} · {s["url"]}') for s in snapshot["sources"])
    doc.build(story)


def _hash(path: Path) -> str:
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def render(snapshot: dict, root: Path) -> Path:
    """Render from stored data without accessing the operational database."""
    from uuid import UUID
    if snapshot["methodologyVersion"] != METHODOLOGY:
        raise ValueError("unsupported report methodology version")
    snapshot_id = str(UUID(snapshot["snapshotId"]))
    if snapshot_id != snapshot["snapshotId"] or set(snapshot["reports"]) != set(REPORTS):
        raise ValueError("invalid report snapshot")
    root.mkdir(parents=True, exist_ok=True)
    destination = root / snapshot_id
    if destination.exists():
        raise FileExistsError(f"snapshot already exists: {destination}")
    temporary = Path(tempfile.mkdtemp(prefix=f".{snapshot_id}-", dir=root))
    try:
        (temporary / "snapshot.json").write_text(_json(snapshot) + "\n", encoding="utf-8")
        meta = _metadata(snapshot)
        for name, spec in REPORTS.items():
            rows = snapshot["reports"][name]
            (temporary / f"{name}.html").write_text(_html(snapshot, name, spec, rows), encoding="utf-8")
            _pdf(temporary / f"{name}.pdf", snapshot, spec, rows)
            columns = list(spec["columns"])
            with (temporary / f"{name}.csv").open("w", encoding="utf-8", newline="") as f:
                writer = csv.writer(f)
                writer.writerow(columns + list(META_COLUMNS))
                for row in rows or [None]:
                    row_meta = meta if row is not None else {**meta, "row_kind": "metadata"}
                    writer.writerow([_safe_csv((row or {}).get(c)) for c in columns] + [_safe_csv(row_meta[c]) for c in META_COLUMNS])
            types = {"str": pl.String, "int": pl.Int64, "float": pl.Float64}
            schema = {**{k: types[v] for k, v in spec["columns"].items()}, **dict.fromkeys(META_COLUMNS, pl.String)}
            portable = [{**row, **meta} for row in rows] or [{**dict.fromkeys(columns), **meta, "row_kind": "metadata"}]
            frame = pl.DataFrame(portable, schema=schema, strict=False)
            frame.write_parquet(temporary / f"{name}.parquet", compression="zstd")
        artifacts = {p.name: {"sha256": _hash(p), "bytes": p.stat().st_size} for p in sorted(temporary.iterdir())}
        manifest = {"snapshotId": snapshot_id, "generatedAt": snapshot["generatedAt"],
                    "methodologyVersion": METHODOLOGY, "period": snapshot["period"],
                    "reports": list(REPORTS), "formats": list(FORMATS), "artifacts": artifacts}
        (temporary / "manifest.json").write_text(_json(manifest) + "\n", encoding="utf-8")
        os.replace(temporary, destination)
        return destination
    except Exception:
        shutil.rmtree(temporary, ignore_errors=True)
        raise
