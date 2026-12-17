#!/usr/bin/env python3
"""Reproduce the pinned terminal assets; not needed when building Jeehost."""
import base64
import hashlib
import io
from pathlib import Path
import re
import tarfile
import urllib.request

ROOT = Path(__file__).resolve().parents[1] / 'internal/web/static'
PACKAGES = [
    ('https://registry.npmjs.org/@xterm/xterm/-/xterm-6.0.0.tgz',
     'sha512-TQwDdQGtwwDt+2cgKDLn0IRaSxYu1tSUjgKarSDkUM0ZNiSRXFpjxEsvc/Zgc5kq5omJ+V0a8/kIM2WD3sMOYg==',
     {'package/lib/xterm.js': 'xterm.js', 'package/css/xterm.css': 'xterm.css', 'package/LICENSE': 'xterm-LICENSE.txt'}),
    ('https://registry.npmjs.org/@xterm/addon-fit/-/addon-fit-0.11.0.tgz',
     'sha512-jYcgT6xtVYhnhgxh3QgYDnnNMYTcf8ElbxxFzX0IZo+vabQqSPAjC3c1wJrKB5E19VwQei89QCiZZP86DCPF7g==',
     {'package/lib/addon-fit.js': 'xterm-fit.js', 'package/LICENSE': 'xterm-fit-LICENSE.txt'}),
]

def csp_nonce(source):
    # xterm creates renderer/accessibility/scrollbar styles dynamically. Add the
    # nonce supplied by the HTML response without allowing unsafe-inline in CSP.
    def patch(match):
        return '(e=>{e.nonce=document.querySelector(\'meta[name="csp-nonce"]\')?.content||"";return e})(' + match[0] + ')'
    result, count = re.subn(r'[\w.$]+\.createElement\("style"\)', patch, source)
    if count != 4:
        raise RuntimeError(f'Unexpected xterm style creation count: {count}')
    return result

if __name__ == '__main__':
    for url, integrity, files in PACKAGES:
        with urllib.request.urlopen(url, timeout=60) as response:
            data = response.read(8 * 1024 * 1024)
        actual = 'sha512-' + base64.b64encode(hashlib.sha512(data).digest()).decode()
        if actual != integrity:
            raise RuntimeError('Terminal package integrity mismatch')
        with tarfile.open(fileobj=io.BytesIO(data)) as archive:
            for source, target in files.items():
                content = archive.extractfile(source).read()
                if target == 'xterm.js':
                    content = csp_nonce(content.decode()).encode()
                (ROOT / target).write_bytes(content)
        print(url.rsplit('/', 1)[-1] + ': verified')
