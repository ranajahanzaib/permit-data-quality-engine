from __future__ import annotations

import argparse
import json
import os
from datetime import UTC, datetime
from pathlib import Path

from permitsignal_analytics.telemetry import initialize
from permitsignal_analytics.publisher import publish
from permitsignal_analytics.privacy import purge
from permitsignal_analytics.reports import capture, render, _hash


def timestamp(value: str) -> datetime:
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
        if len(value) == 10:
            parsed = parsed.replace(tzinfo=UTC)
        if parsed.tzinfo is None:
            raise ValueError
        return parsed.astimezone(UTC)
    except ValueError as exc:
        raise argparse.ArgumentTypeError("use a UTC date or timezone-aware ISO timestamp") from exc


def main() -> None:
    initialize()
    parser = argparse.ArgumentParser(prog="permitsignal-analytics")
    sub = parser.add_subparsers(dest="command", required=True)
    export = sub.add_parser("publish", help="publish an immutable Parquet snapshot")
    export.add_argument("--output", type=Path, default=Path("../../data/published"))
    cleanup = sub.add_parser("purge", help="remove snapshots with obsolete privacy revisions")
    cleanup.add_argument("--output", type=Path, default=Path("../../data/published"))
    cleanup.add_argument("--apply", action="store_true")
    reports = sub.add_parser("reports", help="capture and render all quality reports")
    reports.add_argument("--from", dest="start", type=timestamp, required=True)
    reports.add_argument("--to", dest="end", type=timestamp, required=True)
    reports.add_argument("--source")
    reports.add_argument("--output", type=Path, default=Path("../../data/reports"))
    rerender = sub.add_parser("render-reports", help="render a verified existing report snapshot")
    rerender.add_argument("--snapshot", type=Path, required=True)
    rerender.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if args.command == "render-reports":
        manifest = json.loads((args.snapshot.parent / "manifest.json").read_text())
        if manifest["artifacts"]["snapshot.json"]["sha256"] != _hash(args.snapshot):
            parser.error("snapshot checksum does not match its manifest")
        print(render(json.loads(args.snapshot.read_text()), args.output.resolve()))
        return
    dsn = os.environ.get("DATABASE_URL")
    if not dsn:
        parser.error("DATABASE_URL is required")
    if args.command == "purge":
        print(json.dumps({"applied": args.apply, "snapshots": purge(dsn, args.output.resolve(), args.apply)}))
        return
    if args.command == "reports":
        try:
            path = render(capture(dsn, args.start, args.end, args.source), args.output.resolve())
        except ValueError as exc:
            parser.error(str(exc))
    else:
        path = publish(dsn, args.output.resolve())
    print(path)


if __name__ == "__main__":
    main()
