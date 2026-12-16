"""Remove published snapshots that predate the current privacy revision."""
import json
import re
import shutil
from pathlib import Path

import psycopg

SNAPSHOT_NAME = re.compile(r"^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{8}$")


def purge(dsn: str, root: Path, apply: bool = False) -> list[str]:
    with psycopg.connect(dsn) as connection:
        row = connection.execute("SELECT revision FROM privacy_policy WHERE singleton").fetchone()
        if row is None:
            raise RuntimeError("privacy policy unavailable")
        revision = row[0]
    stale = []
    if not root.exists():
        return stale
    for directory in sorted(root.iterdir()):
        if not SNAPSHOT_NAME.fullmatch(directory.name) or directory.is_symlink() or not directory.is_dir():
            continue
        manifest = directory / "manifest.json"
        if manifest.is_symlink():
            continue
        try:
            data = json.loads(manifest.read_text())
        except (OSError, ValueError):
            continue
        if data.get("snapshotId") != directory.name or data.get("privacyRevision") == revision:
            continue
        stale.append(directory.name)
        if apply:
            shutil.rmtree(directory)
    return stale
