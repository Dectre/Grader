"""Build desktop archives from the current Git commit."""

import argparse
import hashlib
import io
import os
import re
from pathlib import Path
import stat
import subprocess
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[1]
TARGETS = {"windows": "Grader.exe", "linux": "grader", "darwin": "grader"}


def add_entry(archive, name, data, executable=False):
    entry = zipfile.ZipInfo(name)
    entry.create_system = 3
    permissions = 0o755 if executable else 0o644
    entry.external_attr = (stat.S_IFREG | permissions) << 16
    archive.writestr(entry, data, compress_type=zipfile.ZIP_DEFLATED)


def oauth_build_flags():
    client_id = os.environ.get("GRADER_GOOGLE_OAUTH_CLIENT_ID", "")
    client_secret = os.environ.get("GRADER_GOOGLE_OAUTH_CLIENT_SECRET", "")
    if not client_id and not client_secret:
        return []
    if not re.fullmatch(r"[A-Za-z0-9_-]+\.apps\.googleusercontent\.com", client_id) or not re.fullmatch(r"[A-Za-z0-9_-]+", client_secret):
        raise SystemExit("Set both Google Desktop OAuth client values or leave both blank.")
    return ["-ldflags", f"-X grader/internal/sheets.EmbeddedClientID={client_id} -X grader/internal/sheets.EmbeddedClientSecret={client_secret}"]


def package(output):
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    snapshot = subprocess.check_output(["git", "archive", "--format=zip", revision], cwd=ROOT)
    output.mkdir(parents=True, exist_ok=True)
    env = {**os.environ, "GOARCH": "amd64", "GOAMD64": "v1", "CGO_ENABLED": "0", "GOFLAGS": ""}
    manifest = []
    oauth_flags = oauth_build_flags()
    with tempfile.TemporaryDirectory(prefix=".grader-build-", dir=output) as temp:
        staging = Path(temp)
        source = staging / "source"
        with zipfile.ZipFile(io.BytesIO(snapshot)) as committed:
            committed.extractall(source)
        toolchain = subprocess.check_output(["go", "env", "GOVERSION"], cwd=source, env=env, text=True).strip()
        documents = [source / name for name in ("README.md", "LICENSE")]
        documents.extend((source / "docs").glob("*.md"))
        documents.extend(path for path in (source / "licenses").rglob("*") if path.is_file())
        documents.extend(path for path in (source / "viewer").rglob("LICENSE*") if path.is_file())
        binary_dir = staging / "bin"
        binary_dir.mkdir()
        for platform, binary_name in TARGETS.items():
            binary = binary_dir / binary_name
            build = subprocess.run(
                ["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", *oauth_flags, "-o", str(binary), "."],
                cwd=source, env={**env, "GOOS": platform},
            )
            if build.returncode:
                raise SystemExit(f"Grader build failed for {platform}.")
            name = f"Grader-{platform}-amd64"
            bundle = staging / f"{name}.zip"
            with zipfile.ZipFile(bundle, "w") as archive:
                add_entry(archive, f"{name}/{binary_name}", binary.read_bytes(), executable=True)
                add_entry(archive, f"{name}/BUILD.txt", f"{revision}\n{toolchain}\n{platform}/amd64\n".encode())
                for document in sorted(documents):
                    relative = document.relative_to(source).as_posix()
                    add_entry(archive, f"{name}/{relative}", document.read_bytes())
            with bundle.open("rb") as stream:
                checksum = hashlib.file_digest(stream, "sha256").hexdigest()
            manifest.append(f"{checksum}  {bundle.name}\n")
            print(f"{bundle.name}  {bundle.stat().st_size:,} bytes  {checksum}", flush=True)

        listing = staging / "SHA256SUMS.txt"
        listing.write_bytes("".join(manifest).encode("ascii"))
        for bundle in staging.glob("Grader-*.zip"):
            bundle.replace(output / bundle.name)
        listing.replace(output / listing.name)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    package(args.output.resolve())
