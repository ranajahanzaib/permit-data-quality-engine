from __future__ import annotations

import argparse
import os
from pathlib import Path

from permitsignal_analytics.publisher import publish


def main() -> None:
    parser = argparse.ArgumentParser(prog="permitsignal-analytics")
    sub = parser.add_subparsers(dest="command", required=True)
    export = sub.add_parser("publish", help="publish an immutable Parquet snapshot")
    export.add_argument("--output", type=Path, default=Path("../../data/published"))
    args = parser.parse_args()
    dsn = os.environ.get("DATABASE_URL")
    if not dsn:
        parser.error("DATABASE_URL is required")
    path = publish(dsn, args.output.resolve())
    print(path)


if __name__ == "__main__":
    main()
