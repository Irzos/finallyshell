"""Build a diagnostic-only Windows x64 package from the tracked checkout."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import zipfile

source = Path(__file__).resolve().parents[2]
target = Path(sys.argv[1]).resolve()
target.mkdir(parents=True, exist_ok=True)
env = os.environ.copy()
env.pop("MYGO_UPDATER_PRIVATE_KEY", None)
library = "53e8e2dd979702e8f2c48107af19be5a76efc2e88eb7cf1097218e899665da41"

with tempfile.TemporaryDirectory(prefix="diag357-") as tmp:
    work = Path(tmp)
    files = subprocess.check_output(["git", "ls-files", "-z"], cwd=source).decode().split("\0")
    for name in files:
        if name:
            dest = work / name
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source / name, dest)
    profile = work / "tools/issue357/mygo.json"
    cfg = json.loads(profile.read_text(encoding="utf-8"))
    assert cfg["identifier"] == "dev.finallyshell.diagnostic357"
    assert cfg["name"] == "Finallyshell357" and "updates" not in cfg
    shutil.copy2(profile, work / "mygo.json")
    shutil.copy2(work / "LICENSE", work / "resources/LICENSE.txt")
    with (work / "resources/THIRD_PARTY_LICENSES.txt").open("wb") as out:
        subprocess.run(["go", "run", "./tools/release", "licenses"], stdout=out, cwd=work, env=env, check=True)
    subprocess.run(["go", "tool", "mygo", "build", "-platform", "windows/amd64",
                    "-skip-installer", "-o", "dist"], cwd=work, env=env, check=True)
    dist = work / "dist/windows-amd64"
    exe = dist / "Finallyshell357.exe"
    assert hashlib.sha256((dist / "ghostty-vt.dll").read_bytes()).hexdigest() == library
    assert b"FS357_CONTROL" not in exe.read_bytes()
    subprocess.run(["go", "version", "-m", str(exe)], env=env, check=True)
    text = (work / "tools/issue357/README.txt").read_text(encoding="utf-8")
    (dist / "README.txt").write_bytes(text.replace("\n", "\r\n").encode("utf-8-sig"))
    archive = target / "Finallyshell-357.3-Windows-x64.zip"
    with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
        for name in (exe.name, "ghostty-vt.dll", "README.txt", "LICENSE.txt", "THIRD_PARTY_LICENSES.txt"):
            z.write(dist / name, name)
    with zipfile.ZipFile(archive) as z:
        assert z.testzip() is None
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    sums = f"{digest}  {archive.name}\n"
    (target / "SHA256SUMS.txt").write_text(sums, encoding="ascii")
    print(sums, end="")
