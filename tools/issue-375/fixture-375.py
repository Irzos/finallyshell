#!/usr/bin/env python3
"""From a Finallyshell checkout, pass a trusted, unmodified MyGo v0.11.1 source directory."""
from pathlib import Path
import hashlib
import json
import shutil
import subprocess
import sys
import tarfile
import tempfile

if len(sys.argv) != 2:
    sys.exit('usage: python3 fixture-375.py /path/to/mygo-v0.11.1')
cfg = json.loads(Path('mygo.json').read_text())
if (cfg['name'] != 'Finallyshell' or cfg.get('slug') or cfg.get('linux')
        or 'github.com/egoist/mygo v0.11.1' not in Path('go.mod').read_text()):
    sys.exit('This fixture is for the Finallyshell v0.11.1 MyGo pin and default Linux config.')
source = Path(sys.argv[1]) / 'cmd/mygo/installscript.go'
# The test executes shell fragments by line number. Pin the source before slicing.
raw = source.read_bytes().replace(b'\r\n', b'\n')
if hashlib.sha256(raw).hexdigest() != '8ac748c7eafef90a5bd40ef33ece9e66dd2d86c28bff95d74a6654338929bfe1':
    sys.exit('Expected cmd/mygo/installscript.go from MyGo v0.11.1')
lines = raw.decode().splitlines()

def section(first, last):
    return '\n'.join(lines[first-1:last])

if lines[235] != 'linux() {' or lines[335].strip() != 'if [ -f "$app_dir/$name.desktop" ]; then':
    sys.exit('Unexpected source layout. Use unmodified MyGo v0.11.1.')

# Use only the Linux local-archive path. Exclude downloads, update checks
# and macOS code. This is not the generated release installer.
fragment = '\n'.join([
    '#!/bin/sh', 'set -eu', 'app_name=Finallyshell', 'name=finallyshell',
    "command_names=''", 'version=0.6.0', "releases=''", section(192,195),
    section(236,268).replace('{{if .PublicKey}} and macOS{{end}}',''),
    section(293,357), section(359,362), section(364,364), section(678,747),
    'linux "$@"', ''
])
if '{{' in fragment:
    sys.exit('Unexpanded template field')
with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp).resolve()
    installer = root / 'install-fragment.sh'
    installer.write_text(fragment)
    payload = root / 'payload'
    payload.mkdir()
    # Model only the fields relevant to the test, not localized entries.
    (payload / 'finallyshell.desktop').write_text(
        '[Desktop Entry]\nType=Application\nName=Finallyshell\nExec=finallyshell\n'
        'Icon=finallyshell\nCategories=Utility;\nTerminal=false\nStartupWMClass=finallyshell\n')
    exe = payload / 'finallyshell'
    exe.write_text('#!/bin/sh\nexit 0\n')
    exe.chmod(0o755)
    shutil.copyfile(cfg['icon'], payload / 'finallyshell.png')
    archive = root / 'test.tar.gz'
    with tarfile.open(archive,'w:gz') as tar:
        for path in payload.iterdir():
            tar.add(path,arcname=path.name)
    subprocess.run(['sh',Path(__file__).with_name('repro-375.sh'),installer,archive],check=True)
