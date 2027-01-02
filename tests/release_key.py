#!/usr/bin/env python3
"""scripts/move-release-key.sh: only the approved key, only through safe folders."""
import base64, hashlib, os, pathlib, subprocess, sys, tempfile

SCRIPT = pathlib.Path(__file__).resolve().parent.parent / 'scripts/move-release-key.sh'
SPKI = bytes.fromhex('302a300506032b6570032100')


def key(fill):
    der = SPKI + bytes([fill]) * 32
    pem = f'-----BEGIN PUBLIC KEY-----\n{base64.b64encode(der).decode()}\n-----END PUBLIC KEY-----\n'
    return pem, hashlib.sha256(der).hexdigest()


def run(*args, says):
    done = subprocess.run(['sh', str(SCRIPT), *map(str, args)], capture_output=True, text=True)
    said = done.stdout + done.stderr
    assert says in said, f'{says!r} not in {said!r}'
    assert (done.returncode == 0) == says.startswith(('Copied', 'The approved')), said


def private_parent():
    # Every folder above the fixture must be closed to others. A macOS runner's home
    # is under /Users/Shared, so use the account's own temporary folder there.
    if sys.platform == 'darwin':
        return subprocess.check_output(['getconf', 'DARWIN_USER_TEMP_DIR'], text=True).strip()
    return pathlib.Path.home()


with tempfile.TemporaryDirectory(prefix='.hd-release-key-', dir=private_parent()) as made:
    root = pathlib.Path(made).resolve()
    good, approved = key(1)
    other, _ = key(2)
    old = root / 'old.pub'
    old.write_text(good)
    old.chmod(0o644)
    trust = root / 'ac.zeo/trust'
    new = trust / 'release-trust.pub'

    run('0' * 64, old, trust, says='is not the approved one')
    assert not new.exists() and not list(trust.iterdir()), 'a refused key leaves nothing'
    old.chmod(0o666)
    run(approved, old, trust, says='unsafe owner or mode')
    old.chmod(0o644)
    trust.chmod(0o777)
    run(approved, old, trust, says='unsafe owner or mode')
    trust.chmod(0o755)
    link = root / 'link.pub'
    link.symlink_to(old)
    run(approved, link, trust, says='no key file')
    linked = root / 'linked'
    linked.symlink_to(trust)
    run(approved, old, linked, says='is not a folder')
    bad = root / 'bad.pub'
    bad.write_text('-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n')
    run(approved, bad, trust, says='is not an Ed25519 public key')
    cut = root / 'cut.pub'
    cut.write_text(good.replace('-----END PUBLIC KEY-----\n', ''))
    cut.chmod(0o644)
    run(approved, cut, trust, says='is not written as openssl')
    assert not new.exists()

    run(approved, old, trust, says='Copied the approved key')
    assert new.read_text() == good and old.read_text() == good
    assert new.stat().st_mode & 0o777 == 0o644 and list(trust.iterdir()) == [new]
    run(approved, old, trust, says='The approved key is already')
    new.write_text(cut.read_text())
    run(approved, old, trust, says='is not written as openssl')
    new.write_text(other)
    run(approved, old, trust, says='is not the approved one')
    assert new.read_text() == other, 'a different key is never replaced'
print('release key move: ok')
