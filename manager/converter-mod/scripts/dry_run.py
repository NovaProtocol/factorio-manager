#!/usr/bin/env python3
"""Dry run of the whole fleet conversion, locally, one server at a time.

From the real save it builds:

    nauvisless  -- nauvis stripped; the other planets (and their factories) kept. Slow, once.
    nauvis      -- from the original: keep nauvis, reset the others. Instant.
    vulcanus / fulgora / gleba / aquilo / space
                -- from the nauvisless base: keep one planet, reset the rest. Instant.

Every save is produced with the private converter installed, so it records that mod. Each
one is then loaded again WITHOUT the converter (that is the production mod set), measured,
and re-saved so the delivered save no longer references the converter.

Nothing here is a real deployment: the saves land in ./out and the Factorio install is
deleted at the end unless --keep-work is given.
"""
import argparse
import json
import os
import shutil
import socket
import struct
import subprocess
import sys
import time
from pathlib import Path

FACTORIO_CACHE = Path("/config/local-test/factorio-multiprocess/cache/factorio-2.1.22.tar.xz")
REAL_SAVE = Path("/projects/FactorioMultiServer/temp/_autosave26.zip")
PUBLIC_SRC = Path("/projects/FactorioMultiServer/server-connector-mod")
PRIVATE_SRC = Path("/projects/FactorioMultiServer/converter-mod")

WORK = Path("/config/local-test/fmp-dryrun")
FDIR = WORK / "factorio"
OUT = WORK / "out"

HOST, PORT, PASS = "127.0.0.1", 27015, "testpass"
BASE_MODS = ["base", "elevated-rails", "quality", "recycler", "space-age"]
PUBLIC_MOD = "server-connector-mod"
CONVERTER = "server-connector-converter"

# The six fleet servers, and what each keeps.
SERVERS = ["nauvis", "vulcanus", "fulgora", "gleba", "aquilo", "space"]


def log(message):
    print("[%s] %s" % (time.strftime("%H:%M:%S"), message), flush=True)


def run(command, cwd=None):
    result = subprocess.run(command, cwd=cwd, capture_output=True, text=True)
    if result.returncode != 0:
        raise RuntimeError("%s failed: %s%s" % (command, result.stdout, result.stderr))
    return result.stdout


# ---------------------------------------------------------------------------------
# sandbox
# ---------------------------------------------------------------------------------

def build_mods():
    """Build both mod zips into WORK, from the sources, so the repo is never touched."""
    for label, src, script in (("public", PUBLIC_SRC, "release.py"),
                               ("private", PRIVATE_SRC, "build.py")):
        target = WORK / ("%s-build" % label)
        if target.exists():
            shutil.rmtree(target)
        (target / "scripts").mkdir(parents=True)
        for name in ("info.json", "control.lua", "README.md"):
            if (src / name).exists():
                shutil.copy2(src / name, target / name)
        for name in ("settings.lua", "changelog.txt", "LICENSE"):
            if (src / name).exists():
                shutil.copy2(src / name, target / name)
        if (src / "control").is_dir():
            (target / "control").mkdir()
            for path in (src / "control").glob("*.lua"):
                shutil.copy2(path, target / "control" / path.name)
        shutil.copy2(src / "scripts" / script, target / "scripts" / script)
        run([sys.executable, "scripts/" + script], cwd=target)
        info = json.loads((target / "info.json").read_text())
        zip_path = target / ("%s_%s.zip" % (info["name"], info["version"]))
        if not zip_path.exists():
            raise RuntimeError("build produced no %s" % zip_path.name)
        destination = WORK / ("%s.zip" % label)
        shutil.copy2(zip_path, destination)
        log("built %s mod: %s" % (label, destination.name))


def write_settings():
    (FDIR / "config").mkdir(parents=True, exist_ok=True)
    settings = {
        "name": "fmp-dryrun", "description": "dry run", "tags": [], "max_players": 0,
        "visibility": {"public": False, "lan": True},
        "username": "", "password": "", "token": "", "game_password": "",
        "require_user_verification": False, "allow_commands": "true",
        "autosave_interval": 0, "autosave_slots": 3, "afk_autokick_interval": 0,
        "auto_pause": False, "only_admins_can_pause_the_game": False,
        "autosave_only_on_server": True, "non_blocking_saving": False,
    }
    (FDIR / "config" / "server-settings.json").write_text(json.dumps(settings, indent=2))


def install_mods(with_converter):
    """The production mod set, optionally plus the private converter."""
    mods = FDIR / "mods"
    if mods.exists():
        shutil.rmtree(mods)
    mods.mkdir(parents=True)
    public = json.loads((PUBLIC_SRC / "info.json").read_text())
    shutil.copy2(WORK / "public.zip", mods / f"{public['name']}_{public['version']}.zip")
    enabled = list(BASE_MODS) + [PUBLIC_MOD]
    if with_converter:
        private = json.loads((PRIVATE_SRC / "info.json").read_text())
        shutil.copy2(WORK / "private.zip", mods / f"{private['name']}_{private['version']}.zip")
        enabled.append(CONVERTER)
    (mods / "mod-list.json").write_text(
        json.dumps({"mods": [{"name": name, "enabled": True} for name in enabled]}, indent=2))


def setup(keep_work):
    if keep_work and (FDIR / "bin" / "x64" / "factorio").exists():
        log("reusing the existing Factorio install")
    else:
        if FDIR.exists():
            shutil.rmtree(FDIR)
        FDIR.mkdir(parents=True)
        log("extracting Factorio")
        run(["tar", "-xJf", str(FACTORIO_CACHE), "-C", str(FDIR), "--strip-components=1"])
    OUT.mkdir(parents=True, exist_ok=True)
    (FDIR / "saves").mkdir(parents=True, exist_ok=True)
    build_mods()
    write_settings()


# ---------------------------------------------------------------------------------
# process + rcon
# ---------------------------------------------------------------------------------

def wait_log(path, marker, timeout):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            if marker in path.read_text(errors="replace"):
                return True
        except OSError:
            pass
        time.sleep(0.5)
    return False


def start_server(source_save):
    shutil.copyfile(source_save, FDIR / "saves" / "world.zip")
    for name in ("factorio-current.log", "factorio-previous.log"):
        path = FDIR / name
        if path.exists():
            path.unlink()
    logpath = FDIR / "factorio-current.log"

    started = time.time()
    process = subprocess.Popen(
        [str(FDIR / "bin" / "x64" / "factorio"),
         "--server-settings", str(FDIR / "config" / "server-settings.json"),
         "--port", "34197", "--bind", HOST,
         "--rcon-port", str(PORT), "--rcon-password", PASS,
         "--start-server", str(FDIR / "saves" / "world.zip")],
        cwd=str(FDIR), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    if not wait_log(logpath, "Starting RCON interface", 900):
        process.kill()
        raise RuntimeError("server did not come up on %s" % source_save.name)
    return process, time.time() - started, logpath


def memory(pid):
    try:
        status = Path("/proc/%d/status" % pid).read_text()
    except OSError:
        return {}
    out = {}
    for line in status.splitlines():
        if line.startswith(("VmRSS:", "VmHWM:")):
            key, value = line.split(":", 1)
            out[key] = int(value.split()[0]) / 1024.0   # MiB
    return out


class Rcon:
    def __init__(self):
        self.sock = socket.create_connection((HOST, PORT), timeout=10)
        self.sock.sendall(self._packet(1, 3, PASS))
        if self._read(10)[0] == -1:
            raise RuntimeError("rcon auth failed")

    @staticmethod
    def _packet(pid, ptype, body):
        payload = body.encode() + b"\x00\x00"
        return struct.pack("<iii", len(payload) + 8, pid, ptype) + payload

    def _read(self, timeout):
        self.sock.settimeout(timeout)
        header = b""
        while len(header) < 4:
            chunk = self.sock.recv(4 - len(header))
            if not chunk:
                raise ConnectionError("closed")
            header += chunk
        (length,) = struct.unpack("<i", header)
        data = b""
        while len(data) < length:
            chunk = self.sock.recv(length - len(data))
            if not chunk:
                break
            data += chunk
        pid, ptype = struct.unpack("<ii", data[:8])
        return pid, ptype, data[8:].rstrip(b"\x00").decode("utf-8", "replace")

    def command(self, text, first=1800.0):
        self.sock.sendall(self._packet(2, 2, text))
        parts, look = [], first
        while True:
            try:
                _, ptype, body = self._read(look)
            except (socket.timeout, ConnectionError):
                break
            look = 0.6
            if ptype == 0 and body.strip():
                parts.append(body.strip())
        return parts

    def call(self, fn, *args):
        lines = self.command("/%s-call %s" % (CONVERTER, json.dumps({"fn": fn, "args": list(args)})))
        for line in reversed(lines):
            try:
                return json.loads(line)
            except ValueError:
                continue
        return {"_raw": lines}

    def close(self):
        try:
            self.sock.close()
        except OSError:
            pass


def save_and_quit(rcon, logpath, process, save=True):
    if save:
        rcon.command("/save", first=900)
        wait_log(logpath, "Saving finished", 900)
    try:
        rcon.command("/quit", first=60)
    except Exception:
        pass
    try:
        process.wait(timeout=180)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()
    rcon.close()


# ---------------------------------------------------------------------------------
# the two passes
# ---------------------------------------------------------------------------------

def convert(name, source, keep):
    log("build %-9s from %-18s keep=%s" % (name, source.name, keep))
    process, load, logpath = start_server(source)
    rcon = Rcon()

    plan = rcon.call("start", keep)
    log("  plan: %s" % json.dumps(plan))
    if not plan.get("started"):
        raise RuntimeError("%s: converter refused: %s" % (name, plan))

    started = time.time()
    status = {}
    while True:
        status = rcon.call("status")
        if status.get("done"):
            break
        if time.time() - started > 4 * 3600:
            raise RuntimeError("%s: conversion did not finish" % name)
        time.sleep(5)

    log("  done: %d/%d entities, %d chunks, %d ticks (%.0fs wall)" % (
        status.get("entities", 0), status.get("total", 0), status.get("chunks", 0),
        status.get("elapsed_ticks", 0), time.time() - started))

    audit = rcon.call("audit", keep)
    log("  audit: %s" % json.dumps(audit)[:2500])

    save_and_quit(rcon, logpath, process)

    raw = OUT / ("raw-%s.zip" % name)
    shutil.copyfile(FDIR / "saves" / "world.zip", raw)
    return raw, load, status


def measure(name, raw):
    """Load the raw save in the production mod set (no converter), measure, re-save it clean."""
    log("soft launch %-9s (%d bytes, raw)" % (name, raw.stat().st_size))
    install_mods(with_converter=False)
    try:
        process, load, logpath = start_server(raw)
        with_converter = False
    except RuntimeError:
        log("  ! did not load without the converter; keeping it for this save")
        install_mods(with_converter=True)
        process, load, logpath = start_server(raw)
        with_converter = True

    time.sleep(12)                      # let the world settle before reading memory
    mem = memory(process.pid)
    rcon = Rcon()
    save_and_quit(rcon, logpath, process)

    final = OUT / ("%s.zip" % name)
    shutil.copyfile(FDIR / "saves" / "world.zip", final)
    result = {
        "name": name,
        "raw_bytes": raw.stat().st_size,
        "bytes": final.stat().st_size,
        "load_seconds": round(load, 1),
        "rss_mib": round(mem.get("VmRSS", 0), 1),
        "peak_mib": round(mem.get("VmHWM", 0), 1),
        "converter_still_in_save": with_converter,
    }
    log("  size %.1f MiB, load %.1fs, RSS %.0f MiB, peak %.0f MiB" % (
        result["bytes"] / 1048576, result["load_seconds"], result["rss_mib"], result["peak_mib"]))
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--keep-work", action="store_true",
                        help="leave the Factorio install in place for a rerun")
    parser.add_argument("--skip-builds", action="store_true",
                        help="measure the saves already in ./out")
    args = parser.parse_args()

    setup(args.keep_work)
    report = {"builds": {}, "saves": []}

    if not args.skip_builds:
        install_mods(with_converter=True)

        # 1. the base: nauvis gone, the other planets and their factories kept
        base, _, _ = convert("nauvisless", REAL_SAVE,
                             ["vulcanus", "fulgora", "gleba", "aquilo"])
        report["builds"]["nauvisless"] = base.stat().st_size

        # 2. nauvis, from the original
        convert("nauvis", REAL_SAVE, ["nauvis"])

        # 3. everything else, from the base
        for target in ["vulcanus", "fulgora", "gleba", "aquilo"]:
            convert(target, base, [target])
        convert("space", base, [])

    for name in ["nauvisless"] + SERVERS:
        raw = OUT / ("raw-%s.zip" % name)
        if not raw.exists():
            log("missing %s, skipping" % raw.name)
            continue
        report["saves"].append(measure(name, raw))

    print()
    print("%-10s %12s %12s %8s %10s %10s" % (
        "server", "raw (MiB)", "final (MiB)", "load s", "RSS MiB", "peak MiB"))
    for row in report["saves"]:
        print("%-10s %12.1f %12.1f %8.1f %10.0f %10.0f%s" % (
            row["name"], row["raw_bytes"] / 1048576, row["bytes"] / 1048576,
            row["load_seconds"], row["rss_mib"], row["peak_mib"],
            "  (converter kept)" if row["converter_still_in_save"] else ""))

    (OUT / "report.json").write_text(json.dumps(report, indent=2))
    log("wrote %s" % (OUT / "report.json"))

    if not args.keep_work:
        log("removing the Factorio install (saves stay in %s)" % OUT)
        shutil.rmtree(FDIR)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
