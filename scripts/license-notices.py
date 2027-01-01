#!/usr/bin/env python3
"""Collect licence texts for the binaries in a ChairLift release."""

import fcntl
import json
import os
from pathlib import Path
import re
import subprocess
import sys


LICENSE = re.compile(r"(?:licen[cs]e|copying|ofl)(?:[._-].+)?", re.IGNORECASE)
BINARIES = ("chairlift", "chairlift-first-run")
REPORT = "THIRD_PARTY_NOTICES.txt"
EXTRA = re.compile(r"(?:notice|copyright|patents)(?:[._-].+)?", re.IGNORECASE)


def go(*args, env):
    return subprocess.check_output([env.get("GO", "go"), *args], env=env)


def packages(output):
    decoder = json.JSONDecoder()
    output = output.decode().strip()
    while output:
        package, end = decoder.raw_decode(output)
        yield package
        output = output[end:].lstrip()


def texts(directory, pattern):
    return {
        path: path.read_bytes()
        for path in directory.iterdir()
        if pattern.fullmatch(path.name) and path.is_file()
    }


def collect(label, root, dirs):
    files = {}
    for directory in sorted(dirs):
        licenses = {path: text for path, text in texts(directory, LICENSE).items() if text.strip()}
        if directory == root and not licenses:
            raise ValueError(f"{label}: no license text at the module root")
        files.update(licenses)
        files.update(texts(directory, EXTRA))
    return b"".join(
        f"\n=== {label}: {path.relative_to(root)} ===\n".encode() + text + b"\n"
        for path, text in sorted(files.items())
    )


def ancestors(directory, root):
    relative = directory.relative_to(root)
    return {root / path for path in (relative, *relative.parents)}


def vendor_inventory(vendor):
    inventory = {}
    for line in (vendor / "modules.txt").read_text().splitlines():
        if line.startswith("# "):
            module, version = line.split()[1:3]
        elif line and not line.startswith("#"):
            inventory[line] = (module, version)
    return inventory


def inventory(binary, groups):
    env = dict(os.environ, GOPROXY="off", GONOPROXY="none", GOSUMDB="off", GOTOOLCHAIN="local", GOWORK="off")
    info = json.loads(go("version", "-m", "-json", str(binary), env=env))
    settings = {item["Key"]: item["Value"] for item in info["Settings"]}
    if settings["CGO_ENABLED"] != "0":
        raise ValueError(f"{binary}: expected a CGO_ENABLED=0 build")
    for key in ("CGO_ENABLED", "GOOS", "GOARCH", "GOAMD64", "GOARM64", "GOEXPERIMENT"):
        if key in settings:
            env[key] = settings[key]
    version = info["GoVersion"]
    if go("env", "GOVERSION", env=env).decode().strip() != version:
        raise ValueError(f"{binary}: use the Go toolchain that built the binary")
    goroot = Path(go("env", "GOROOT", env=env).decode().strip())
    vendor = goroot / "src/vendor"
    vendored = vendor_inventory(vendor)
    args = (f'-tags={settings["-tags"]}',) if "-tags" in settings else ()
    entry = info["Path"]
    if entry == "command-line-arguments" and binary.name == "chairlift-first-run":
        entry = "./cmd/chairlift-first-run/main.go"
    listed = go("list", "-mod=readonly", "-deps", "-json=Dir,ImportPath,Module,Standard,EmbedFiles", *args, entry, env=env)
    modules = set()
    main_modules = set()
    for package in packages(listed):
        directory = Path(package["Dir"])
        if directory.is_relative_to(vendor):
            module, rev = vendored[directory.relative_to(vendor).as_posix()]
            label, root = f"Go toolchain: {module} {rev}", vendor / module
        elif package.get("Standard"):
            label, root = f"Go standard library {version}", goroot
        else:
            if package["ImportPath"] == "command-line-arguments":
                continue
            module = package["Module"]
            if module.get("Main"):
                main_modules.add(module["Path"])
                continue
            key = (module["Path"], module["Version"])
            modules.add(key)
            label, root = " ".join(key), Path(module["Dir"])
        dirs = groups.setdefault((label, root), set())
        dirs.update(ancestors(directory, root))
        for asset in package.get("EmbedFiles", []):
            dirs.update(ancestors((directory / asset).parent, root))

    linked = {(module["Path"], module["Version"]) for module in info.get("Deps", [])}
    # A file-list build puts the project module in Deps, not Main.
    if info["Path"] == "command-line-arguments":
        linked = {key for key in linked if key[0] not in main_modules}
    if linked != modules:
        raise ValueError(f"{binary}: module list differs from binary: {sorted(linked ^ modules)}")
    return version, *(settings.get(key) for key in ("GOOS", "GOARCH", "GOAMD64", "GOARM64"))


def write_report(output, binaries):
    groups = {}
    targets = {inventory(binary, groups) for binary in binaries}
    if len(targets) != 1:
        raise ValueError("expected binaries built for one target with the same Go toolchain")
    report = b"Third-party license notices for ChairLift\n" + b"".join(
        collect(label, root, dirs) for (label, root), dirs in sorted(groups.items())
    )
    output.write_bytes(report)
    output.chmod(0o644)


def after_build(directory, binary):
    if binary.name not in BINARIES:
        raise ValueError(f"unexpected release binary: {binary.name}")
    directory.mkdir(parents=True, exist_ok=True)
    # The two GoReleaser builds can finish in either order. Wait for both
    # post-build hooks, not merely for both output paths to exist.
    with (directory / "lock").open("ab") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        ready = directory / binary.name
        ready.symlink_to(binary.resolve(strict=True))
        binaries = [directory / name for name in BINARIES]
        if all(path.is_symlink() for path in binaries):
            write_report(directory / REPORT, binaries)


def main():
    try:
        if len(sys.argv) == 4 and sys.argv[1] == "--after-build":
            after_build(Path(sys.argv[2]), Path(sys.argv[3]))
        elif len(sys.argv) >= 3:
            write_report(Path(sys.argv[1]), [Path(arg) for arg in sys.argv[2:]])
        else:
            sys.exit(f"usage: {sys.argv[0]} REPORT BINARY [BINARY ...] | --after-build TARGET_DIR BINARY")
    except (KeyError, OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"license notices: {error}")


if __name__ == "__main__":
    main()
