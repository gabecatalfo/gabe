#!/usr/bin/env python3
import base64
import getpass
import hashlib
import os
import re
import secrets
import shutil
import subprocess
import sys
import urllib.error
import urllib.request
import zipfile
from pathlib import Path

NAME = "gabe"
VERSION = re.search(r'const version = "(.+)"', (Path(__file__).parent / "main.go").read_text()).group(1)
SUMMARY = "The package registry for physical objects."
LICENSE = "MIT"
KEYWORDS = ["cad", "step", "parts", "registry", "agents", "cli"]
URLS = {
    "Homepage": "https://gabe.bot",
    "Repository": "https://github.com/gabecatalfo/gabe",
    "Issues": "https://github.com/gabecatalfo/gabe/issues",
}

TARGETS = {
    ("darwin", "arm64"): ["macosx_11_0_arm64"],
    ("darwin", "amd64"): ["macosx_10_12_x86_64"],
    ("linux", "amd64"): ["manylinux_2_17_x86_64", "manylinux2014_x86_64", "musllinux_1_1_x86_64"],
    ("linux", "arm64"): ["manylinux_2_17_aarch64", "manylinux2014_aarch64", "musllinux_1_1_aarch64"],
    ("windows", "amd64"): ["win_amd64"],
    ("windows", "arm64"): ["win_arm64"],
}

ROOT = Path(__file__).resolve().parent
UPLOAD_URL = "https://upload.pypi.org/legacy/"


def find_go() -> str:
    go = shutil.which("go")
    if go:
        return go
    for path in ("/usr/local/go/bin/go", "/opt/homebrew/bin/go"):
        if os.path.exists(path):
            return path
    raise SystemExit("Building gabe needs Go 1.22 or newer: https://go.dev/dl/")


def compile_binary(go: str, goos: str, goarch: str) -> Path:
    name = "gabe.exe" if goos == "windows" else "gabe"
    binary = ROOT / "build" / f"{goos}_{goarch}" / name
    subprocess.run(
        [go, "build", "-trimpath", "-ldflags=-s -w", "-o", str(binary), "."],
        cwd=ROOT,
        check=True,
        env={**os.environ, "GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0"},
    )
    return binary


def metadata() -> str:
    lines = [
        "Metadata-Version: 2.4",
        f"Name: {NAME}",
        f"Version: {VERSION}",
        f"Summary: {SUMMARY}",
        *(f"Project-URL: {label}, {url}" for label, url in URLS.items()),
        f"Keywords: {','.join(KEYWORDS)}",
        f"License-Expression: {LICENSE}",
        "License-File: LICENSE",
        "Description-Content-Type: text/markdown",
    ]
    readme = (ROOT / "README.md").read_text(encoding="utf-8")
    return "\n".join(lines) + "\n\n" + readme


def wheel_info(tags: list[str]) -> str:
    lines = [
        "Wheel-Version: 1.0",
        "Generator: gabe build_wheels.py",
        "Root-Is-Purelib: false",
        *(f"Tag: py3-none-{tag}" for tag in tags),
    ]
    return "\n".join(lines) + "\n"


def record_line(path: str, data: bytes) -> str:
    digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=")
    return f"{path},sha256={digest.decode()},{len(data)}"


def build_wheel(go: str, goos: str, goarch: str, tags: list[str]) -> Path:
    binary = compile_binary(go, goos, goarch)
    info = f"{NAME}-{VERSION}.dist-info"
    script = f"{NAME}-{VERSION}.data/scripts/{binary.name}"
    files = {
        script: binary.read_bytes(),
        f"{info}/METADATA": metadata().encode(),
        f"{info}/WHEEL": wheel_info(tags).encode(),
        f"{info}/licenses/LICENSE": (ROOT / "LICENSE").read_bytes(),
    }
    record = [record_line(path, data) for path, data in files.items()]
    record.append(f"{info}/RECORD,,")
    files[f"{info}/RECORD"] = ("\n".join(record) + "\n").encode()

    wheel = ROOT / "dist" / f"{NAME}-{VERSION}-py3-none-{'.'.join(tags)}.whl"
    with zipfile.ZipFile(wheel, "w", zipfile.ZIP_DEFLATED) as archive:
        for path, data in files.items():
            entry = zipfile.ZipInfo(path, date_time=(2020, 2, 2, 0, 0, 0))
            entry.compress_type = zipfile.ZIP_DEFLATED
            mode = 0o755 if path == script else 0o644
            # Regular file with Unix permissions.
            entry.external_attr = (0o100000 | mode) << 16
            archive.writestr(entry, data)
    return wheel


def upload(wheel: Path, token: str) -> None:
    data = wheel.read_bytes()
    fields = [
        (":action", "file_upload"),
        ("protocol_version", "1"),
        ("metadata_version", "2.4"),
        ("name", NAME),
        ("version", VERSION),
        ("summary", SUMMARY),
        ("description", (ROOT / "README.md").read_text(encoding="utf-8")),
        ("description_content_type", "text/markdown"),
        ("keywords", ",".join(KEYWORDS)),
        ("license_expression", LICENSE),
        ("license_file", "LICENSE"),
        *(("project_urls", f"{label}, {url}") for label, url in URLS.items()),
        ("filetype", "bdist_wheel"),
        ("pyversion", "py3"),
        ("sha256_digest", hashlib.sha256(data).hexdigest()),
    ]
    boundary = secrets.token_hex(16)
    body = b""
    for key, value in fields:
        body += (
            f'--{boundary}\r\nContent-Disposition: form-data; name="{key}"\r\n\r\n{value}\r\n'
        ).encode()
    body += (
        f'--{boundary}\r\nContent-Disposition: form-data; name="content"; '
        f'filename="{wheel.name}"\r\nContent-Type: application/octet-stream\r\n\r\n'
    ).encode()
    body += data + f"\r\n--{boundary}--\r\n".encode()

    credentials = base64.b64encode(f"__token__:{token}".encode()).decode()
    request = urllib.request.Request(
        UPLOAD_URL,
        data=body,
        headers={
            "Content-Type": f"multipart/form-data; boundary={boundary}",
            "Authorization": f"Basic {credentials}",
            "User-Agent": "gabe-build-wheels",
        },
    )
    try:
        urllib.request.urlopen(request)
    except urllib.error.HTTPError as error:
        detail = error.read().decode(errors="replace").strip()[:500]
        raise SystemExit(f"Upload of {wheel.name} failed: {error.code} {error.reason}\n{detail}")


def main() -> None:
    go = find_go()
    dist = ROOT / "dist"
    shutil.rmtree(dist, ignore_errors=True)
    dist.mkdir()
    wheels = [build_wheel(go, goos, goarch, tags) for (goos, goarch), tags in TARGETS.items()]
    for wheel in wheels:
        print(f"built {wheel.name}")

    if "--upload" in sys.argv[1:]:
        # To save the token, add to ~/.zshrc: export PYPI_TOKEN="pypi-..."
        token = os.environ.get("PYPI_TOKEN") or getpass.getpass("PyPI API token: ")
        token = token.strip()
        for wheel in wheels:
            upload(wheel, token)
            print(f"uploaded {wheel.name}")
        print(f"https://pypi.org/project/{NAME}/{VERSION}/")


if __name__ == "__main__":
    main()
