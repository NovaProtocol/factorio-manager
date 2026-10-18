#!/usr/bin/env python3
"""Package the private converter mod.

Unlike the public mod this is never published: the manager needs the zip, and nothing else
does. Same archive layout Factorio wants: <name>_<version>.zip with one top-level directory
of that name holding info.json.
"""
import json
import shutil
import subprocess
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SHIPPED = ["info.json", "control.lua", "README.md"]


def main():
    info = json.loads((ROOT / "info.json").read_text(encoding="utf-8"))
    stem = f"{info['name']}_{info['version']}"
    out = ROOT / f"{stem}.zip"

    parser = shutil.which("luac5.4") or shutil.which("luac")
    if parser:
        for name in ("control.lua",):
            result = subprocess.run([parser, "-p", str(ROOT / name)], capture_output=True, text=True)
            if result.returncode != 0:
                raise SystemExit(f"{name} does not parse: {result.stderr.strip()}")
        print(f"Lua parses ({parser})")
    else:
        print("no Lua parser on PATH, syntax not checked")

    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as archive:
        for name in SHIPPED:
            source = ROOT / name
            if not source.exists():
                raise SystemExit(f"missing {name}; the mod would be incomplete")
            archive.write(source, f"{stem}/{name}")

    print(f"built {out.name} ({out.stat().st_size} bytes, {len(SHIPPED)} files)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
