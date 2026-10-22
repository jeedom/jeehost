#!/usr/bin/env bash
# Installe le gestionnaire Jeego uniquement, depuis une release GitHub vérifiée.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077

if ! command -v python3 >/dev/null; then
    if [[ ${1:-} == --help || ${1:-} == -h ]]; then
        echo 'Usage : sudo bash install.sh [--version VERSION] [--token-file FICHIER] [--address IP] [--port PORT]'
        exit 0
    fi
    (( EUID == 0 )) || { echo 'Lancer avec sudo ou root.' >&2; exit 1; }
    # shellcheck source=/etc/os-release
    . /etc/os-release
    [[ ${ID:-} == debian && ${VERSION_ID:-} =~ ^(11|12|13)$ ]] || { echo 'Debian 11/12/13 requis.' >&2; exit 1; }
    apt-get -o DPkg::Lock::Timeout=60 -o APT::Update::Error-Mode=any update
    DEBIAN_FRONTEND=noninteractive apt-get -y --no-remove --no-install-recommends install python3 ca-certificates
fi

exec python3 - "$@" <<'PYTHON'
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.error
import urllib.parse
import urllib.request

API = 'https://api.github.com/repos/jeedom/jeego'
VERSION = re.compile(r'v?([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)\Z')


class HTTPSRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        target = urllib.parse.urlsplit(newurl)
        if target.scheme != 'https':
            raise RuntimeError('Redirection de téléchargement hors HTTPS refusée.')
        redirected = super().redirect_request(req, fp, code, msg, headers, newurl)
        if target.netloc != urllib.parse.urlsplit(req.full_url).netloc:
            redirected.remove_header('Authorization')
        return redirected


def download(url, destination, token='', binary=False, limit=64 << 20):
    headers = {'User-Agent': 'jeego-installer', 'Accept': 'application/octet-stream' if binary else 'application/vnd.github+json'}
    if token:
        headers['Authorization'] = 'Bearer ' + token
    request = urllib.request.Request(url, headers=headers)
    try:
        with urllib.request.build_opener(HTTPSRedirect()).open(request, timeout=120) as response, open(destination, 'wb') as output:
            size = 0
            while True:
                chunk = response.read(1 << 20)
                if not chunk:
                    break
                size += len(chunk)
                if size > limit:
                    raise RuntimeError('Téléchargement trop volumineux, installation interrompue.')
                output.write(chunk)
    except urllib.error.HTTPError as error:
        raise RuntimeError('GitHub répond HTTP %s ; vérifier la release et les droits du token.' % error.code) from None
    except (urllib.error.URLError, TimeoutError):
        raise RuntimeError('Téléchargement GitHub impossible ; vérifier réseau, DNS et certificats.') from None


def read_token(path):
    if path is None:
        token = os.environ.get('GH_TOKEN') or os.environ.get('GITHUB_TOKEN')
        if token:
            return token.strip()
        path = '/etc/jeego/github-token'
        if not Path(path).exists():
            return ''
    file = Path(path)
    if not file.is_file() or file.is_symlink() or file.stat().st_mode & 0o077:
        raise RuntimeError('Le fichier de token doit être un fichier privé (chmod 600).')
    return file.read_text().strip()


def platform_architecture():
    if os.uname().sysname != 'Linux':
        raise RuntimeError('Linux requis.')
    arch = subprocess.check_output(['dpkg', '--print-architecture'], text=True).strip()
    if arch not in ('amd64', 'arm64'):
        raise RuntimeError('Architecture non prise en charge : %s ; amd64/arm64 requis.' % arch)
    return arch


def extract_binary(archive, destination, arch):
    with tarfile.open(archive, 'r:gz') as source:
        members = [member for member in source.getmembers() if member.name == 'jeego']
        if len(members) != 1 or not members[0].isfile() or not 0 < members[0].size <= 64 << 20:
            raise RuntimeError('Archive invalide : un unique binaire Jeego régulier est requis.')
        # Extraction de ce seul fichier : aucun chemin ou lien de l'archive n'est suivi.
        with source.extractfile(members[0]) as input_file, open(destination, 'xb') as output:
            shutil.copyfileobj(input_file, output)
    header = Path(destination).read_bytes()[:20]
    machine = {'amd64': 62, 'arm64': 183}[arch]
    if len(header) != 20 or header[:6] != b'\x7fELF\x02\x01' or int.from_bytes(header[18:20], 'little') != machine:
        raise RuntimeError('Le binaire téléchargé ne correspond pas à linux/%s.' % arch)
    Path(destination).chmod(0o755)


def run_jeego(binary, arguments):
    subprocess.run([str(binary), 'install', 'service', *arguments], check=True)


def version_key(version):
    version = VERSION.fullmatch(version).group(1).split('+', 1)[0]
    core, separator, pre = version.partition('-')
    identifiers = tuple((0, int(value)) if value.isdigit() else (1, value) for value in pre.split('.')) if separator else ()
    return (*map(int, core.split('.')), not separator, identifiers)


def installed_version():
    binary = Path('/usr/local/bin/jeego')
    if not binary.is_file():
        return None
    result = subprocess.run([str(binary), '--version'], text=True, capture_output=True, timeout=15)
    match = re.match(r'jeego (\S+)', result.stdout)
    return match[1] if result.returncode == 0 and match and VERSION.fullmatch(match[1]) else None


def install_release(arch, version, token, arguments):
    tag = None
    if version:
        match = VERSION.fullmatch(version)
        if not match:
            raise RuntimeError('Version invalide ; exemple : 0.3.2 ou v0.3.2.')
        tag = 'v' + match.group(1)
    with tempfile.TemporaryDirectory(prefix='jeego-install-') as directory:
        work = Path(directory)
        download(API + ('/releases/tags/' + urllib.parse.quote(tag, safe='') if tag else '/releases/latest'), work / 'release.json', token, limit=2 << 20)
        release = json.loads((work / 'release.json').read_text())
        release_tag = release.get('tag_name', '')
        if release.get('draft') or not VERSION.fullmatch(release_tag) or (tag and release_tag != tag) or (not tag and release.get('prerelease')):
            raise RuntimeError('La release demandée n’est pas publiée sur le canal attendu.')
        current = installed_version()
        if current and not tag and version_key(current) > version_key(release_tag):
            raise RuntimeError('Jeego %s est plus récent que la dernière stable ; utiliser jeego update ou demander une --version explicite.' % current)
        archive_name = 'jeego_linux_%s.tar.gz' % arch
        assets = {}
        for asset in release.get('assets', []):
            if asset.get('name') in (archive_name, 'SHA256SUMS'):
                if asset['name'] in assets or asset.get('state') != 'uploaded' or type(asset.get('id')) is not int or asset['id'] <= 0:
                    raise RuntimeError('Assets de release invalides ou incomplets.')
                assets[asset['name']] = asset['id']
        if set(assets) != {archive_name, 'SHA256SUMS'}:
            raise RuntimeError('Archive %s ou SHA256SUMS absent de la release.' % archive_name)
        print('Jeego %s — linux/%s : téléchargement et vérification.' % (release_tag, arch), flush=True)
        for name, asset_id in assets.items():
            download(API + '/releases/assets/' + str(asset_id), work / name, token, binary=True, limit=(1 << 16) if name == 'SHA256SUMS' else (64 << 20))
        checksums = []
        for line in (work / 'SHA256SUMS').read_text().splitlines():
            match = re.fullmatch(r'([0-9a-fA-F]{64})[ \t]+\*?(.+)', line)
            if match and match.group(2) == archive_name:
                checksums.append(match.group(1).lower())
        if len(checksums) != 1 or hashlib.sha256((work / archive_name).read_bytes()).hexdigest() != checksums[0]:
            raise RuntimeError('Somme SHA-256 absente, ambiguë ou incorrecte ; aucun binaire exécuté.')
        binary = work / 'jeego'
        extract_binary(work / archive_name, binary, arch)
        run_jeego(binary, arguments)


def main():
    parser = argparse.ArgumentParser(prog='install.sh', description='Télécharge la dernière stable adaptée et lance jeego install service. Docker et Jeedom sont installés ensuite depuis Jeego.')
    parser.add_argument('--version', help='Version exacte, y compris une préversion ; dernière stable par défaut.')
    parser.add_argument('--token-file', help='Token GitHub Contents en lecture ; sinon GH_TOKEN/GITHUB_TOKEN ou /etc/jeego/github-token.')
    parser.add_argument('--address', help='Adresse initiale du serveur web ; configuration existante conservée.')
    parser.add_argument('--port', type=int, help='Port initial du serveur web ; 81 par défaut.')
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise RuntimeError('Lancer avec sudo ou root.')
    release = {}
    for line in Path('/etc/os-release').read_text().splitlines():
        key, separator, value = line.partition('=')
        if separator and key in ('ID', 'VERSION_ID'):
            release[key] = shlex.split(value)[0]
    if release.get('ID') != 'debian' or release.get('VERSION_ID') not in ('11', '12', '13') or not Path('/run/systemd/system').is_dir():
        raise RuntimeError('Debian 11/12/13 avec systemd actif requis.')
    arguments = []
    if args.address is not None:
        arguments += ['--address', args.address]
    if args.port is not None:
        if not 1 <= args.port <= 65535:
            raise RuntimeError('Port invalide ; valeur attendue entre 1 et 65535.')
        arguments += ['--port', str(args.port)]
    token = read_token(args.token_file)
    if any(character.isspace() for character in token):
        raise RuntimeError('Token GitHub invalide.')
    install_release(platform_architecture(), args.version, token, arguments)


if __name__ == '__main__':
    try:
        main()
    except (RuntimeError, OSError, ValueError, tarfile.TarError, subprocess.CalledProcessError) as error:
        print('ERREUR : %s' % error, file=sys.stderr)
        sys.exit(1)
PYTHON
