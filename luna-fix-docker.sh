#!/usr/bin/env bash
# Prépare les dépôts, le réseau et le stockage Docker des Luna à racine OverlayFS.
set -Eeuo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
command -v python3 >/dev/null || { echo 'python3 requis pour ce correctif Luna.' >&2; exit 1; }
exec python3 - "$@" <<'PYTHON'
import argparse
from contextlib import ExitStack
import fcntl
import itertools
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import stat
import subprocess
import sys
import tempfile
import urllib.parse

BASE = Path('/mnt/jeehost-data')
ROOTS = (Path('/var/lib/docker'), Path('/var/lib/containerd'))
FSTAB = Path('/etc/fstab')
UNIT_DIR = Path('/etc/systemd/system')
BEGIN, END = '# BEGIN JEEHOST LUNA STORAGE', '# END JEEHOST LUNA STORAGE'
WMSGD_UNIT = 'wmsgd.service'
WMSGD_FILES = (Path('/etc/init.d/wmsgd'), Path('/usr/bin/wmsgd'))
# Keep this allow-list aligned with internal/network legacyUnits. The standalone
# preparation script must work before Jeehost is installed.
NETWORK_UNITS = (
    'networking.service', 'ifup@.service', 'systemd-networkd.service',
    'systemd-networkd.socket', 'systemd-networkd-wait-online.service',
    'connman.service', 'dhcpcd.service', 'dhcpcd5.service', 'dhcpcd@.service',
    'dhclient.service', 'dhclient@.service', 'wicd.service', 'wmsgd.service',
    'iwd.service', 'wpa_supplicant@.service', 'wpa_supplicant-nl80211@.service',
    'wpa_supplicant-wired@.service',
)
NET_CLASS = Path('/sys/class/net')
NETWORK_SETUP = Path('/var/lib/jeehost/network-setup.json')
NETWORK_PENDING = Path('/var/lib/jeehost/network-pending.json')
NETWORK_LINKS = Path('/run/systemd/netif/links')
NETWORK_PROFILE_DIRS = (Path('/etc/NetworkManager/system-connections'), Path('/usr/lib/NetworkManager/system-connections'))


def say(message):
    print(message, flush=True)


def command(*arguments, check=True):
    result = subprocess.run([str(argument) for argument in arguments], text=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env={**os.environ, 'LC_ALL': 'C', 'LANG': 'C', 'SYSTEMD_COLORS': '0'})
    if check and result.returncode:
        raise RuntimeError('%s a échoué : %s' % (arguments[0], result.stderr.strip() or result.stdout.strip()))
    return result.stdout.strip() if check else result


def archived_uri(uri, suite):
    parsed = urllib.parse.urlsplit(uri)
    official = parsed.hostname and re.fullmatch(r'(?:deb|security|archive|ftp(?:\.[a-z]{2})?)\.debian\.org', parsed.hostname)
    if parsed.scheme not in ('http', 'https') or not official or parsed.username or suite not in ('bullseye', 'bullseye-updates', 'bullseye-security', 'bullseye-backports'):
        return None
    if parsed.path.rstrip('/') not in ('', '/debian', '/debian-security'):
        return None
    return 'https://archive.debian.org/' + ('debian-security' if suite == 'bullseye-security' else 'debian')


def transform_list(text):
    result = []
    pattern = re.compile(r'^(\s*deb(?:-src)?\s+)(?:\[([^\]]*)\]\s+)?(\S+)\s+(\S+)(.*)$')
    for line in text.splitlines(keepends=True):
        match = pattern.match(line.rstrip('\n'))
        if not match or archived_uri(match[3], match[4]) is None:
            result.append(line)
            continue
        if match[4] == 'bullseye-backports':
            result.append('# Désactivé par Jeehost (Bullseye Backports) : ' + line)
            continue
        options = re.sub(r'\bcheck-valid-until=\S+', '', match[2] or '').split()
        options.append('check-valid-until=no')
        result.append(match[1] + '[' + ' '.join(options) + '] ' + archived_uri(match[3], match[4]) + ' ' + match[4] + match[5] + ('\n' if line.endswith('\n') else ''))
    return ''.join(result)


def field(block, name):
    match = re.search(r'^' + re.escape(name) + r':[ \t]*(.*(?:\n[ \t]+[^\n]*)*)', block, re.M | re.I)
    return ' '.join(match[1].split()) if match else ''


def set_field(block, name, value):
    pattern = re.compile(r'^' + re.escape(name) + r':[ \t]*.*(?:\n[ \t]+[^\n]*)*', re.M | re.I)
    if pattern.search(block):
        return pattern.sub(lambda _: name + ': ' + value, block)
    return block.rstrip('\n') + '\n' + name + ': ' + value


def transform_deb822(text):
    pieces = re.split(r'(\n[ \t]*\n)', text)
    for index in range(0, len(pieces), 2):
        block = pieces[index]
        uris, suites = field(block, 'URIs').split(), field(block, 'Suites').split()
        if field(block, 'Enabled').lower() == 'no' or not uris or not suites:
            continue
        pairs = list(itertools.product(uris, suites))
        targets = [archived_uri(uri, suite) for uri, suite in pairs]
        if not any(targets):
            continue
        if not all(targets):
            raise RuntimeError('Strophe .sources mêlant Bullseye et d’autres sources : séparer cette strophe avant de relancer.')
        blocks, seen = [], set()
        for (_, suite), target in zip(pairs, targets):
            if (target, suite) in seen:
                continue
            seen.add((target, suite))
            updated = set_field(set_field(block, 'URIs', target), 'Suites', suite)
            updated = set_field(updated, 'Enabled', 'no') if suite == 'bullseye-backports' else set_field(updated, 'Check-Valid-Until', 'no')
            blocks.append(updated)
        pieces[index] = '\n\n'.join(block.rstrip('\n') for block in blocks) + ('\n' if block.endswith('\n') else '')
    return ''.join(pieces)


class SavedFiles:
    def __init__(self, backup_parent=Path('/root')):
        self.parent, self.directory, self.originals = backup_parent, None, {}
        self.symlinks = {}

    def backup(self, path, allow_symlink=False):
        path = Path(path)
        link = path.is_symlink()
        if link and not allow_symlink:
            raise RuntimeError('Configuration symbolique refusée : %s' % path)
        if path in self.originals:
            return
        original = path.read_bytes() if not link and path.exists() else None
        metadata = path.lstat() if link or original is not None else None
        self.originals[path] = (original, metadata)
        if self.directory is None:
            self.directory = Path(tempfile.mkdtemp(prefix='jeehost-luna-fix-', dir=self.parent))
        backup = self.directory / str(path).lstrip('/')
        backup.parent.mkdir(parents=True, exist_ok=True)
        if link:
            self.symlinks[path] = os.readlink(path)
            backup.symlink_to(self.symlinks[path])
        elif original is not None:
            shutil.copy2(path, backup)
        else:
            backup.with_name(backup.name + '.absent').touch()

    def save(self, path, text):
        path = Path(path)
        content = text.encode()
        if not path.is_symlink() and path.exists() and path.read_bytes() == content:
            return False
        self.backup(path)
        self.write(path, content, self.originals[path][1])
        return True

    def remove(self, path, allow_symlink=False):
        path = Path(path)
        if not path.exists() and not path.is_symlink():
            return False
        self.backup(path, allow_symlink=allow_symlink)
        path.unlink()
        return True

    @staticmethod
    def write(path, content, metadata=None):
        path.parent.mkdir(parents=True, exist_ok=True)
        fd, temporary = tempfile.mkstemp(prefix='.' + path.name + '-', dir=path.parent)
        try:
            with os.fdopen(fd, 'wb') as output:
                output.write(content)
                os.fchmod(output.fileno(), stat.S_IMODE(metadata.st_mode) if metadata else 0o644)
                if metadata:
                    os.fchown(output.fileno(), metadata.st_uid, metadata.st_gid)
                output.flush()
                os.fsync(output.fileno())
            os.replace(temporary, path)
        finally:
            if os.path.exists(temporary):
                os.unlink(temporary)

    def restore(self, paths):
        for path in reversed(paths):
            original, metadata = self.originals[path]
            if path in self.symlinks:
                path.unlink(missing_ok=True)
                path.symlink_to(self.symlinks[path])
            elif original is None:
                path.unlink(missing_ok=True)
            else:
                self.write(path, original, metadata)


def apt_changes(directory):
    files = [directory / 'sources.list', *sorted((directory / 'sources.list.d').glob('*.list')), *sorted((directory / 'sources.list.d').glob('*.sources'))]
    changes = {}
    for file in files:
        if not file.exists():
            continue
        if file.is_symlink() or not file.is_file():
            raise RuntimeError('Source APT non régulière : %s' % file)
        original = file.read_text()
        updated = transform_deb822(original) if file.suffix == '.sources' else transform_list(original)
        if updated != original:
            changes[file] = updated
    return changes


def fix_apt(version, check, saved):
    if version != '11':
        say('APT : la réparation Bullseye ne concerne que Debian 11 ; sources conservées.')
        return
    changes = apt_changes(Path('/etc/apt'))
    for file, content in changes.items():
        say(('À corriger : ' if check else 'Correction : ') + str(file))
        if not check:
            saved.save(file, content)
    if not changes:
        say('APT : aucune source Bullseye à modifier.')
    if not check:
        # Erreur réelle visible ; aucun contournement de signature ou de TLS.
        subprocess.run(['apt-get', '-o', 'DPkg::Lock::Timeout=60', '-o', 'APT::Update::Error-Mode=any', 'update'], check=True)


def mount_info(path, exact=False):
    path = Path(path)
    while not exact and not path.exists():
        path = path.parent
    result = command('findmnt', '--json', '--mountpoint' if exact else '--target', path, '--output', 'TARGET,SOURCE,FSTYPE,FSROOT,UUID', check=False)
    if result.returncode:
        if exact and result.returncode == 1:
            return None
        raise RuntimeError('Impossible de lire le montage de %s.' % path)
    entries = json.loads(result.stdout).get('filesystems', [])
    if len(entries) != 1:
        raise RuntimeError('Montage ambigu pour %s.' % path)
    return entries[0]


def select_userdata(requested):
    if requested:
        device = str(Path(requested).resolve(strict=True))
    else:
        devices = json.loads(command('lsblk', '--json', '--paths', '--output', 'NAME,PARTLABEL,FSTYPE'))['blockdevices']
        def flatten(entries):
            for entry in entries:
                yield entry
                yield from flatten(entry.get('children', []))
        candidates = [entry['name'] for entry in flatten(devices) if entry.get('partlabel') == 'userdata' and entry.get('fstype') == 'ext4']
        if len(candidates) != 1:
            raise RuntimeError('Partition userdata ext4 absente ou ambiguë ; utiliser --device avec la partition vérifiée.')
        device = candidates[0]
    if not stat.S_ISBLK(Path(device).stat().st_mode) or command('blkid', '-s', 'TYPE', '-o', 'value', device) != 'ext4':
        raise RuntimeError('Une partition bloc ext4 existante est requise ; aucun formatage ne sera effectué.')
    uuid = command('blkid', '-s', 'UUID', '-o', 'value', device)
    if not re.fullmatch(r'[0-9a-fA-F-]+', uuid):
        raise RuntimeError('UUID userdata absent ou invalide.')
    return device, uuid


def render_fstab(text, device, uuid):
    expected = {str(BASE): {'UUID=' + uuid, device}}
    expected.update({str(root): {str(BASE / 'jeehost-runtime' / root.name)} for root in ROOTS})
    lines, managed = [], False
    for line in text.splitlines():
        if line == BEGIN:
            if managed:
                raise RuntimeError('Bloc Jeehost fstab imbriqué.')
            managed = True
        elif line == END:
            if not managed:
                raise RuntimeError('Bloc Jeehost fstab incomplet.')
            managed = False
        elif not managed:
            fields = line.split()
            if len(fields) >= 2 and not line.lstrip().startswith('#') and fields[1] in expected:
                if fields[0] not in expected[fields[1]]:
                    raise RuntimeError('Entrée fstab différente déjà présente pour %s.' % fields[1])
            elif line != '# Stockage Docker Jeehost sur la partition userdata':
                lines.append(line)
    if managed:
        raise RuntimeError('Bloc Jeehost fstab incomplet.')
    block = [BEGIN, 'UUID=%s %s ext4 defaults,nofail,x-systemd.device-timeout=15s 0 0' % (uuid, BASE)]
    block += ['%s %s none bind,nofail,x-systemd.requires-mounts-for=%s 0 0' % (BASE / 'jeehost-runtime' / root.name, root, BASE) for root in ROOTS]
    return '\n'.join(lines).rstrip() + '\n\n' + '\n'.join(block + [END]) + '\n'


def service_exists(unit):
    result = command('systemctl', 'show', unit, '--property=LoadState', '--value', check=False)
    return result.returncode == 0 and result.stdout.strip() not in ('', 'not-found', 'masked')


def active(unit):
    return command('systemctl', 'is-active', '--quiet', unit, check=False).returncode == 0


def wmsgd_package():
    result = command('dpkg-query', '--show', '--showformat=${db:Status-Status}', 'wmsgd', check=False)
    if result.returncode == 1:
        return False
    if result.returncode:
        raise RuntimeError('Impossible de vérifier le paquet wmsgd : %s' % result.stderr.strip())
    return result.stdout.strip() not in ('', 'not-installed')


def unowned_wmsgd_files():
    files = []
    for path in WMSGD_FILES:
        if not path.exists() and not path.is_symlink():
            continue
        result = command('dpkg-query', '--search', path, check=False)
        if result.returncode == 1:
            if path.is_symlink() or not path.is_file():
                raise RuntimeError('Fichier wmsgd non régulier : %s ; examen manuel requis.' % path)
            files.append(path)
        elif result.returncode:
            raise RuntimeError('Impossible de vérifier le propriétaire de %s.' % path)
        else:
            say('wmsgd : fichier géré par un paquet, conservé hors purge dédiée : %s (%s).' % (path, result.stdout.strip()))
    return files


def cleanup_wmsgd(check, saved):
    # The vendor daemon runs another dhclient on eth0 alongside NetworkManager.
    # Never stop it or run its package hooks while active: dhclient's STOP hook
    # can flush all IPv4 addresses, including the one used to reach this script.
    unit_file = UNIT_DIR / WMSGD_UNIT
    packaged = wmsgd_package()
    exists = service_exists(WMSGD_UNIT)
    masked = unit_file.is_symlink() and os.readlink(unit_file) == '/dev/null'
    if not packaged and not exists and not any(path.exists() or path.is_symlink() for path in WMSGD_FILES) and not unit_file.exists() and not unit_file.is_symlink():
        say('Réseau : aucun wmsgd à retirer.')
        return
    if unit_file.is_symlink() and not masked:
        raise RuntimeError('Unité wmsgd symbolique personnalisée : examen manuel requis.')
    running = active(WMSGD_UNIT)
    files = unowned_wmsgd_files()
    say('Réseau : wmsgd sera désactivé et masqué pour éviter un second client DHCP.')
    if running:
        say('wmsgd est actif : aucun arrêt ni purge à chaud. Redémarrer la Luna, puis relancer --network-only pour terminer le nettoyage.')
    elif packaged:
        say('Paquet dédié wmsgd présent : purge sans retrait automatique des dépendances.')
        # dpkg refuses reverse dependencies instead of removing other packages.
        command('dpkg', '--no-act', '--purge', 'wmsgd')
    if check:
        for path in files:
            say('Fichier constructeur à retirer après arrêt de wmsgd : %s' % path)
        return
    if exists:
        command('systemctl', 'disable', WMSGD_UNIT)
    if not masked:
        saved.remove(unit_file)
        command('systemctl', 'mask', WMSGD_UNIT)
    command('systemctl', 'daemon-reload')
    if running:
        return
    if packaged:
        command('dpkg', '--purge', 'wmsgd')
    # Recheck ownership after purge, including vendor files left by its scripts.
    for path in unowned_wmsgd_files():
        saved.remove(path)
        say('Fichier constructeur retiré : %s' % path)
    # Package maintainer scripts can remove a mask placed in /etc/systemd/system.
    if not unit_file.is_symlink() or os.readlink(unit_file) != '/dev/null':
        if unit_file.exists():
            saved.remove(unit_file)
        command('systemctl', 'mask', WMSGD_UNIT)
    command('systemctl', 'daemon-reload')
    say('Réseau : wmsgd neutralisé ; paquets NetworkManager et DHCP système conservés.')


def network_unit(name):
    if name in NETWORK_UNITS:
        return True
    return '/' not in name and len(name) <= 128 and any(
        '@.' in unit and name.startswith(unit.split('@.')[0] + '@') and name.endswith('.service')
        for unit in NETWORK_UNITS
    )


def network_inventory():
    patterns = tuple(name.replace('@.', '@*.') for name in ('NetworkManager.service', *NETWORK_UNITS))
    files = command('systemctl', 'list-unit-files', '--full', '--no-pager', '--no-legend', '--type=service,socket', *patterns)
    runtime = command('systemctl', 'list-units', '--all', '--full', '--plain', '--no-pager', '--no-legend', '--type=service,socket', *patterns)
    units = {name: {'enabled': '', 'active': 'inactive'} for name in NETWORK_UNITS}
    manager = {'enabled': '', 'active': 'inactive'}
    for line in files.splitlines():
        fields = line.split()
        if len(fields) < 2:
            continue
        name = fields[0]
        if name == 'NetworkManager.service':
            manager['enabled'] = fields[1]
        elif network_unit(name):
            units.setdefault(name, {'enabled': '', 'active': 'inactive'})['enabled'] = fields[1]
    for line in runtime.splitlines():
        fields = line.split()
        if len(fields) < 4 or '@.' in fields[0]:
            continue
        name = fields[0]
        if name == 'NetworkManager.service':
            manager['active'] = fields[2]
        elif network_unit(name):
            units.setdefault(name, {'enabled': '', 'active': 'inactive'})['active'] = fields[2]
    if len(units) > 64:
        raise RuntimeError('Trop d’instances réseau pour la préparation automatique.')
    for name, state in units.items():
        if state['active'] not in ('inactive', 'failed') and not state['enabled'] and '@.' not in name:
            state['enabled'] = command('systemctl', 'show', name, '--property=UnitFileState', '--value')
            if not state['enabled']:
                raise RuntimeError('Activation de %s indéterminée.' % name)
    return manager, units


def verify_network_manager(manager):
    if NETWORK_PENDING.exists():
        raise RuntimeError('Un changement réseau Jeehost attend sa validation ou son retour ; le terminer avant cette préparation.')
    if NETWORK_SETUP.exists() and json.loads(NETWORK_SETUP.read_text()).get('phase') not in ('complete', 'rolled-back'):
        raise RuntimeError('Une migration réseau Jeehost est déjà préparée ; la terminer ou l’annuler depuis Jeehost.')
    if manager['active'] != 'active' or not manager['enabled'] or manager['enabled'].startswith('masked'):
        raise RuntimeError('NetworkManager doit être installé, actif et non masqué ; utiliser la préparation réseau de Jeehost pour migrer un autre gestionnaire.')
    config = command('NetworkManager', '--print-config')
    if re.search(r'^\s*wifi\.backend\s*=\s*iwd\s*(?:[#;].*)?$', config, re.M):
        raise RuntimeError('NetworkManager utilise iwd ; migrer son backend Wi-Fi avant de désactiver iwd.')
    raw = command('nmcli', '--wait', '15', '--terse', '--escape', 'no', '--mode', 'multiline', '--fields', 'GENERAL.DEVICE,GENERAL.TYPE,GENERAL.STATE,GENERAL.CON-UUID', 'device', 'show')
    devices, current = {}, None
    for line in raw.splitlines():
        key, separator, value = line.partition(':')
        if not separator:
            continue
        if key == 'GENERAL.DEVICE':
            current = devices.setdefault(value.strip(), {})
        elif current is not None:
            current[key] = value.strip()
    persistent = set()
    profiles = command('nmcli', '--wait', '15', '--terse', '--escape', 'no', '--get-values', 'UUID,TYPE,FILENAME', 'connection', 'show')
    for line in profiles.splitlines():
        fields = line.split(':', 2)
        if len(fields) != 3:
            raise RuntimeError('Inventaire des profils NetworkManager persistants invalide.')
        path = Path(fields[2])
        if path.parent in NETWORK_PROFILE_DIRS and path.is_file() and not path.is_symlink():
            persistent.add(fields[0])
    links = json.loads(command('ip', '-j', 'address', 'show'))
    if not isinstance(links, list):
        raise RuntimeError('Inventaire des adresses réseau invalide.')
    with_address = {link.get('ifname') for link in links if any(address.get('scope') == 'global' for address in link.get('addr_info', []))}
    physical = [path for path in NET_CLASS.iterdir() if (path / 'device').exists()]
    if not physical:
        raise RuntimeError('Aucune interface physique détectée ; préparation réseau refusée.')

    def verify_device(name, require_connection=False):
        device = devices.get(name, {})
        state = device.get('GENERAL.STATE', '')
        code = state.split()[0] if state else ''
        if not code.isdigit() or int(code) < 20 or 'externally' in state or require_connection and code != '100':
            raise RuntimeError('%s n’est pas pilotée par NetworkManager ; migrer cette interface depuis Jeehost avant de désactiver les autres gestionnaires.' % name)
        if code == '100':
            uuid = device.get('GENERAL.CON-UUID', '')
            if not re.fullmatch(r'[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}', uuid):
                raise RuntimeError('Profil NetworkManager actif indéterminé pour %s.' % name)
            if uuid not in persistent:
                raise RuntimeError('Le profil actif de %s doit être enregistré durablement ; effectuer la migration depuis Jeehost avant cette préparation.' % name)
            if command('nmcli', '--wait', '15', '--get-values', 'connection.autoconnect', 'connection', 'show', 'uuid', uuid) != 'yes':
                raise RuntimeError('Le profil actif de %s doit être en connexion automatique avant cette préparation.' % name)

    for path in physical:
        if path.name.startswith('wwan') or devices.get(path.name, {}).get('GENERAL.TYPE') in ('gsm', 'cdma'):
            continue
        verify_device(path.name, path.name in with_address)
    # Keep Docker/veth interfaces outside this preparation, but never ignore
    # a bridge with physical ports or a networkd-owned virtual interface.
    physical_names = {path.name for path in physical}
    for link in links:
        name = link.get('ifname', '')
        if name == 'lo' or name in physical_names:
            continue
        if not re.fullmatch(r'[a-zA-Z0-9_.:-]{1,15}', name):
            raise RuntimeError('Nom d’interface réseau invalide.')
        path = NET_CLASS / name
        bridge = path / 'brif'
        physical_ports = bridge.is_dir() and any(port.name in physical_names for port in bridge.iterdir())
        index = str(link.get('ifindex', ''))
        state_file = NETWORK_LINKS / index if index.isdigit() else None
        networkd = state_file is not None and state_file.is_file() and re.search(r'^NETWORK_FILE=.+', state_file.read_text(), re.M)
        if physical_ports or networkd:
            verify_device(name, True)


def fix_network(check, saved):
    manager, units = network_inventory()
    verify_network_manager(manager)
    for name in units:
        path = UNIT_DIR / name
        if path.exists() and not path.is_symlink() and not path.is_file():
            raise RuntimeError('Unité réseau non régulière : %s.' % path)
    running = [name for name, state in units.items() if state['active'] not in ('inactive', 'failed')]
    say('Réseau : NetworkManager sera le seul gestionnaire réseau activé au démarrage.')
    say('Redémarrage nécessaire ; les gestionnaires actifs restent en cours jusqu’au reboot : %s.' % ', '.join(sorted(running)) if running else 'Réseau : aucun redémarrage nécessaire pour cette préparation.')
    if check:
        for name in sorted(units):
            say('À désactiver et masquer : %s' % name)
        cleanup_wmsgd(True, saved)
        return
    changed = manager['enabled'] != 'enabled' or any(not (UNIT_DIR / name).is_symlink() or os.readlink(UNIT_DIR / name) != '/dev/null' for name in units)
    if changed:
        for name in units:
            saved.backup(UNIT_DIR / name, allow_symlink=True)
        states = saved.directory / 'network-units.json'
        states.write_text(json.dumps({'NetworkManager.service': manager, **units}, indent=2) + '\n')
        states.chmod(0o600)
    command('systemctl', 'enable', 'NetworkManager.service')
    cleanup_wmsgd(False, saved)
    for name, state in sorted(units.items()):
        path = UNIT_DIR / name
        if path.is_symlink() and os.readlink(path) == '/dev/null':
            continue
        if state['enabled'] in ('enabled', 'enabled-runtime'):
            command('systemctl', 'disable', name)
        saved.remove(path, allow_symlink=True)
        command('systemctl', 'mask', name)
    command('systemctl', 'daemon-reload')
    manager_after, after = network_inventory()
    if manager_after['active'] != 'active' or manager_after['enabled'] != 'enabled':
        raise RuntimeError('NetworkManager actif et activé au démarrage non confirmé ; examiner la sauvegarde.')
    for name in units:
        if after[name]['enabled'] != 'masked':
            raise RuntimeError('Le masque persistant de %s n’est pas confirmé ; examiner la sauvegarde et relancer.' % name)
    say('Réseau préparé : NetworkManager activé, gestionnaires concurrents désactivés et masqués.')
    if running:
        say('Redémarrer la Luna pour terminer la préparation réseau ; aucun arrêt réseau à chaud effectué.')


def verify_default_roots():
    daemon = Path('/etc/docker/daemon.json')
    if daemon.exists() and json.loads(daemon.read_text()).get('data-root', '/var/lib/docker') != '/var/lib/docker':
        raise RuntimeError('Docker utilise un data-root personnalisé : correction manuelle requise.')
    config = Path('/etc/containerd/config.toml')
    if config.exists():
        top = re.split(r'^\s*\[', config.read_text(), maxsplit=1, flags=re.M)[0]
        match = re.search(r'^\s*root\s*=\s*[\"\']([^\"\']+)[\"\']', top, re.M)
        if match and match[1] != '/var/lib/containerd':
            raise RuntimeError('containerd utilise une racine personnalisée : correction manuelle requise.')
    for unit in ('docker.service', 'containerd.service'):
        if service_exists(unit):
            flags = command('systemctl', 'show', unit, '--property=ExecStart', '--value')
            if re.search(r'--(?:data-root|root|config-file|config)(?:=|\s)', flags):
                raise RuntimeError('Chemins personnalisés dans %s : correction manuelle requise.' % unit)


def fix_storage(args, saved):
    for path in (BASE, *ROOTS):
        if path.resolve() != path:
            raise RuntimeError('Chemin de stockage symbolique refusé : %s' % path)
    inherited = [mount_info(root)['fstype'] for root in ROOTS]
    managed_roots = [mount_info(root, exact=True) for root in ROOTS]
    if 'overlay' not in inherited and not any(info and info.get('fsroot') == '/jeehost-runtime/' + root.name for root, info in zip(ROOTS, managed_roots)):
        say('Docker : les emplacements de stockage sont hors OverlayFS ; aucune correction nécessaire.')
        return
    verify_default_roots()
    device, uuid = select_userdata(args.device)
    pending = []
    for root, info in zip(ROOTS, managed_roots):
        if info:
            if info.get('fstype') != 'ext4' or info.get('uuid') != uuid or info.get('fsroot') != '/jeehost-runtime/' + root.name:
                raise RuntimeError('Montage existant différent pour %s ; aucune migration automatique.' % root)
        else:
            pending.append(root)
    base_info = mount_info(BASE, exact=True)
    if base_info and (base_info.get('fstype') != 'ext4' or base_info.get('uuid') != uuid or base_info.get('fsroot') != '/'):
        raise RuntimeError('Le point %s est déjà utilisé par un autre montage.' % BASE)
    if not base_info and BASE.exists() and any(BASE.iterdir()):
        raise RuntimeError('Le point %s contient déjà des fichiers ; aucun montage ne les masquera.' % BASE)
    fstab = FSTAB
    updated_fstab = render_fstab(fstab.read_text(), device, uuid)
    if pending:
        if active('docker.service'):
            if command('docker', '--host', 'unix:///var/run/docker.sock', 'info', '--format', '{{.DockerRootDir}}') != '/var/lib/docker':
                raise RuntimeError('Racine Docker effective personnalisée ; correction manuelle requise.')
            if command('docker', '--host', 'unix:///var/run/docker.sock', 'ps', '-aq'):
                raise RuntimeError('Des conteneurs existent : cette préparation Luna est réservée à un moteur sans conteneur.')
        elif any((ROOTS[0] / 'containers').glob('*/config.v2.json')):
            raise RuntimeError('Conteneurs Docker enregistrés : démarrer le moteur pour examiner leur état avant migration.')
        for root in pending:
            destination = BASE / 'jeehost-runtime' / root.name
            if base_info and destination.exists():
                raise RuntimeError('Copie existante non montée : %s ; la conserver et examiner la précédente tentative.' % destination)
    say('Docker : %s sera exposée sous %s (ext4), avec les deux stockages dans jeehost-runtime/.' % (device, BASE))
    if args.check:
        return
    created_mounts, changed_configs = [], []
    states, committed = {}, False
    try:
        if not base_info:
            BASE.mkdir(parents=True, exist_ok=True)
            command('mount', '-t', 'ext4', device, BASE)
            created_mounts.append(BASE)
        info = mount_info(BASE, exact=True)
        if not info or info.get('fstype') != 'ext4' or info.get('uuid') != uuid or info.get('fsroot') != '/':
            raise RuntimeError('Le montage direct de userdata ne correspond pas à la partition attendue.')
        if not (BASE / 'upper').is_dir() or not (BASE / 'work').is_dir():
            raise RuntimeError('Structure userdata inattendue : upper/work absents.')
        for root in pending:
            if (BASE / 'jeehost-runtime' / root.name).exists():
                raise RuntimeError('Une copie non montée existe déjà ; aucun écrasement automatique.')
        required = sum(int(command('du', '-sx', '--block-size=1', root).split()[0]) for root in pending if root.exists())
        space = os.statvfs(BASE)
        if pending and space.f_bavail * space.f_frsize < required + (512 << 20):
            raise RuntimeError('Espace insuffisant pour copier les deux stockages en conservant les originaux.')
        if pending:
            states = {unit: active(unit) for unit in ('jeehost.service', 'docker.service', 'docker.socket', 'containerd.service') if service_exists(unit)}
            for unit in ('jeehost.service', 'docker.socket', 'docker.service', 'containerd.service'):
                if unit in states:
                    command('systemctl', 'stop', unit)
            mounts = json.loads(command('findmnt', '--json', '--list', '--output', 'TARGET')).get('filesystems', [])
            if any(str(entry.get('target', '')).startswith(str(root) + '/') for entry in mounts for root in pending):
                raise RuntimeError('Sous-montage encore présent dans le stockage Docker ; copie interrompue.')
            for root in pending:
                destination = BASE / 'jeehost-runtime' / root.name
                destination.mkdir(parents=True, mode=0o700)
                if root.exists():
                    say('Copie de %s vers %s' % (root, destination))
                    command('cp', '--archive', '--sparse=always', str(root) + '/.', destination)
                else:
                    root.mkdir(parents=True, mode=0o700)
                command('mount', '--bind', destination, root)
                created_mounts.append(root)
        configurations = {fstab: updated_fstab}
        dropin = '[Unit]\nRequiresMountsFor=/var/lib/docker /var/lib/containerd\n\n[Service]\nExecStartPre=/usr/bin/mountpoint -q /var/lib/docker\nExecStartPre=/usr/bin/mountpoint -q /var/lib/containerd\n'
        configurations.update({UNIT_DIR / (unit + '.service.d') / '90-jeehost-storage.conf': dropin for unit in ('docker', 'containerd')})
        for path, content in configurations.items():
            if saved.save(path, content):
                changed_configs.append(path)
        command('systemctl', 'daemon-reload')
        for unit in ('containerd.service', 'docker.socket', 'docker.service'):
            if states.get(unit):
                command('systemctl', 'start', unit)
        committed = True
        say('Stockage Docker corrigé ; montages persistants et démarrage protégé par systemd.')
    finally:
        if not committed:
            for unit in ('docker.socket', 'docker.service', 'containerd.service'):
                if unit in states:
                    command('systemctl', 'stop', unit, check=False)
            saved.restore(changed_configs)
            for mount in reversed(created_mounts):
                result = command('umount', mount, check=False)
                if result.returncode:
                    print('Montage à examiner : %s' % mount, file=sys.stderr)
            command('systemctl', 'daemon-reload', check=False)
        failed_services = []
        for unit in ('containerd.service', 'docker.socket', 'docker.service', 'jeehost.service'):
            if states.get(unit) and (unit == 'jeehost.service' or not committed):
                result = command('systemctl', 'start', unit, check=False)
                if result.returncode:
                    print('Service à relancer manuellement : %s' % unit, file=sys.stderr)
                    failed_services.append(unit)
        if committed and failed_services:
            raise RuntimeError('Stockage corrigé, mais services à relancer : %s.' % ', '.join(failed_services))


def main():
    parser = argparse.ArgumentParser(prog='luna-fix-docker.sh', description='Corrige les dépôts Debian 11 archivés, réserve le réseau à NetworkManager et place le stockage Docker de la Luna directement sur userdata/ext4. Peut être exécuté avant l’installation de Docker.')
    parser.add_argument('--check', action='store_true', help='Vérifier et afficher les corrections, sans modification.')
    scope = parser.add_mutually_exclusive_group()
    scope.add_argument('--apt-only', action='store_true', help='Réparer uniquement les sources APT.')
    scope.add_argument('--docker-only', action='store_true', help='Réparer uniquement le stockage Docker.')
    scope.add_argument('--network-only', action='store_true', help='Préparer uniquement le réseau avec NetworkManager et neutraliser les gestionnaires concurrents.')
    parser.add_argument('--device', help='Partition userdata ext4 explicite ; sinon détection par PARTLABEL.')
    args = parser.parse_args()
    if os.geteuid() != 0:
        raise RuntimeError('Lancer avec sudo ou root.')
    release = dict((key, shlex.split(value)[0]) for line in Path('/etc/os-release').read_text().splitlines() for key, separator, value in [line.partition('=')] if separator and key in ('ID', 'VERSION_ID'))
    if release.get('ID') != 'debian' or release.get('VERSION_ID') not in ('11', '12', '13') or not Path('/run/systemd/system').is_dir():
        raise RuntimeError('Debian 11/12/13 avec systemd actif requis.')
    os.environ.pop('DOCKER_HOST', None)
    os.environ.pop('DOCKER_CONTEXT', None)
    saved = SavedFiles()
    with open('/run/lock/jeehost-luna-fix.lock', 'a') as lock, ExitStack() as resources:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise RuntimeError('Un correctif Luna est déjà en cours.') from None
        operation = Path('/run/jeehost/operation.lock')
        if not args.apt_only and not args.check and operation.exists():
            operation_lock = resources.enter_context(operation.open('r+'))
            try:
                fcntl.flock(operation_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise RuntimeError('Une opération Jeehost est en cours ; attendre sa fin avant la correction.') from None
        try:
            if not args.docker_only and not args.network_only:
                fix_apt(release['VERSION_ID'], args.check, saved)
            if not args.apt_only and not args.docker_only:
                fix_network(args.check, saved)
            if not args.apt_only and not args.network_only:
                fix_storage(args, saved)
        finally:
            if saved.directory:
                say('Configurations originales : %s' % saved.directory)


if __name__ == '__main__':
    try:
        main()
    except (RuntimeError, OSError, ValueError, subprocess.CalledProcessError) as error:
        print('ERREUR : %s' % error, file=sys.stderr)
        sys.exit(1)
PYTHON
