"""Generate an overlay for a native GUI test. Leave the checkout untouched."""
import json
import pathlib
import sys
import secrets

out = pathlib.Path(sys.argv[1]).resolve()
out.mkdir(exist_ok=True, parents=True)
changes = {}

def rewrite(source, patches):
    f = pathlib.Path(source).resolve()
    text = f.read_text(encoding="utf-8")
    for old, new in patches:
        assert text.count(old) == 1, old
        text = text.replace(old, new)
    target = out / f.name
    target.write_text(text, encoding="utf-8")
    changes[str(f)] = str(target)

rewrite("main.go", [
    ("useUpdater() // updates.go", "// No update check in the disposable fixture."),
    ("plat.watchUpdates()", "a.Probe357()"),
])
rewrite("internal/sshx/proxy.go", [
    ('return ssh.Dial("tcp", addr, cfg)', 'return dial357(addr, cfg)'),
])
rewrite("internal/sshtest/sshtest.go", [
    ('const Password = "secret"', f'const Password = "{secrets.token_hex(24)}"'),
])
(out / "overlay.json").write_text(json.dumps({"Replace": changes}), encoding="utf-8")
