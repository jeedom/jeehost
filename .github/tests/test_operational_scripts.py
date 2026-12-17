import hashlib
import io
import json
import os
import re
from pathlib import Path
import shutil
import shlex
import sys
import subprocess
import tarfile
import tempfile
import types
import tomllib
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]


def load_script(name):
    source = (ROOT / name).read_text().split("<<'PYTHON'\n", 1)[1].rsplit('\nPYTHON', 1)[0]
    module = types.ModuleType(name)
    exec(compile(source, name, 'exec'), module.__dict__)
    return module


class OperationalScripts(unittest.TestCase):
    def setUp(self):
        self.luna = load_script('luna-fix-docker.sh')

    def test_shell_syntax_and_cleanup_protections(self):
        for script in ('clean-old-install.sh', 'luna-fix-docker.sh', 'install.sh'):
            subprocess.run(['bash', '-n', str(ROOT / script)], check=True)
        script = '''
source ./clean-old-install.sh
protected_name linux-image-6.1.0-50-cloud-amd64
protected_name openssh-server
protected_package systemd yes important
protected_package tasksel-data yes important
protected_package tasksel-data no required
! protected_package tasksel-data no important
target_package php8.2-mysql
! target_package docker-ce
! target_package python3
! check_extra_path /var/lib/apt
! check_extra_path /root/../etc
! check_extra_path /var/lib/mysql/../../..
[[ $(check_extra_path /srv/jeedom-data) == /srv/jeedom-data ]]
'''
        subprocess.run(['bash', '-e', '-c', script], cwd=ROOT, check=True)
        with tempfile.TemporaryDirectory() as directory:
            plan = Path(directory) / 'plan'
            plan.write_text('Purg linux-image-6.1.0-50-cloud-amd64\n')
            result = subprocess.run(['bash', '-c', 'source ./clean-old-install.sh; validate_plan "$1"', 'test', str(plan)], cwd=ROOT, capture_output=True)
            self.assertNotEqual(result.returncode, 0)

    def test_cleanup_targets_development_and_requested_host_services(self):
        script = '''
source ./clean-old-install.sh
for package in autoconf automake autotools-dev binutils binutils-common \
    binutils-aarch64-linux-gnu binutils-x86-64-linux-gnu gcc gcc-10 gcc-12 gcc-14 \
    cpp cpp-10 cpp-12 cpp-14 make m4 cargo rustc rust-gdb libstd-rust-dev \
    gdb libc6-dbg libc-devtools dpkg-dev fakeroot pkg-config libtool libtool-bin \
    manpages-dev libc6-dev libc-dev-bin libcrypt-dev libgcc-10-dev libgcc-14-dev \
    linux-libc-dev libcurl4-openssl-dev libexpat1-dev libffi-dev libjansson-dev \
    libjson-c-dev libltdl-dev liblua5.1-0-dev libmosquitto-dev libpaho-mqtt-dev \
    libncurses-dev libncurses5-dev libnsl-dev libtirpc-dev libreadline-dev \
    libssl-dev zlib1g-dev python3-dev python3.9-dev python3.13-dev \
    libpython3-dev libpython3.9-dev libpython3.13-dev mosquitto openvpn easy-rsa \
    exim4-config exim4-daemon-light sox libsox-fmt-alsa libsox-fmt-base \
    libsox-fmt-mp3 libttspico-utils libsox3 libttspico0 libttspico-data \
    libmosquitto1 lua5.1 read-edid qrencode xdg-user-dirs tasksel tasksel-data \
    can-utils minicom lrzsz opensc opensc-pkcs11 pcscd libccid; do
    target_package "$package:arm64"
done
for package in gcc-10-base gcc-14-base libc6 libgcc-s1 libstdc++6 libssl1.1 \
    python3 python3.9 docker-ce docker-ce-cli containerd.io network-manager \
    wpasupplicant hostapd dnsmasq-base modemmanager ppp udev kmod; do
    ! target_package "$package:arm64"
done
'''
        subprocess.run(['bash', '-e', '-c', script], cwd=ROOT, check=True)

    def test_cleanup_selects_present_packages_and_residual_configs_only(self):
        with tempfile.TemporaryDirectory() as directory:
            inventory = Path(directory) / 'packages'
            inventory.write_text(
                'gcc-10:arm64|installed|no|optional\n'
                'gcc-10-base:arm64|installed|no|optional\n'
                'mosquitto|not-installed|no|optional\n'
                'libsox-fmt-mp3:arm64|installed|no|optional\n'
                'libmosquitto1:arm64|installed|no|optional\n'
                'pcscd|installed|no|optional\n'
                'tasksel|installed|no|optional\n'
                'tasksel-data|installed|no|important\n'
                'lua5.1|not-installed|no|optional\n'
                'openvpn|config-files|no|optional\n'
                'make|installed|no|required\n'
                'docker-ce|installed|no|optional\n'
                'old-plugin|installed|no|optional\n')
            script = '''
source ./clean-old-install.sh
EXTRA_PACKAGES=(missing-package old-plugin)
collect_packages "$1"
[[ ${PACKAGES[*]} == 'gcc-10:arm64 libsox-fmt-mp3:arm64 libmosquitto1:arm64 pcscd tasksel tasksel-data openvpn old-plugin' ]]
'''
            subprocess.run(['bash', '-e', '-c', script, 'test', str(inventory)], cwd=ROOT, check=True)

    def test_cleanup_with_no_targets_or_missing_extras_succeeds(self):
        with tempfile.TemporaryDirectory() as directory:
            inventory = Path(directory) / 'packages'
            inventory.write_text('mosquitto|not-installed|no|optional\n')
            script = '''
source ./clean-old-install.sh
EXTRA_PACKAGES=(mosquitto absent-package)
collect_packages "$1"
[[ ${#PACKAGES[@]} == 0 ]]
'''
            subprocess.run(['bash', '-e', '-c', script, 'test', str(inventory)], cwd=ROOT, check=True)
            inventory.write_text('')
            subprocess.run(['bash', '-e', '-c', script, 'test', str(inventory)], cwd=ROOT, check=True)

    def test_cleanup_still_rejects_a_protected_extra_package(self):
        with tempfile.TemporaryDirectory() as directory:
            inventory = Path(directory) / 'packages'
            inventory.write_text('openssh-server|installed|no|important\n')
            script = 'source ./clean-old-install.sh; EXTRA_PACKAGES=(openssh-server); collect_packages "$1"'
            result = subprocess.run(['bash', '-e', '-c', script, 'test', str(inventory)], cwd=ROOT, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('Paquet protege : openssh-server', result.stderr)

    def test_list_sources_are_scoped_and_idempotent(self):
        original = ('deb [arch=arm64 signed-by=/key] https://deb.debian.org/debian bullseye main\n'
                    'deb https://security.debian.org/debian-security bullseye-security main\n'
                    'deb https://deb.debian.org/debian bullseye-backports main\n'
                    'deb https://download.docker.com/linux/debian bullseye stable\n'
                    'deb https://deb.debian.org/debian bookworm main\n')
        updated = self.luna.transform_list(original)
        self.assertIn('arch=arm64 signed-by=/key check-valid-until=no', updated)
        self.assertIn('https://archive.debian.org/debian-security bullseye-security', updated)
        self.assertIn('# Désactivé par Jeehost', updated)
        self.assertTrue(updated.endswith(original.splitlines(keepends=True)[-2] + original.splitlines(keepends=True)[-1]))
        self.assertEqual(updated, self.luna.transform_list(updated))

    def test_deb822_mixed_suites_are_split_without_losing_signed_by(self):
        text = 'Types: deb\nURIs: https://deb.debian.org/debian\nSuites: bullseye bullseye-security bullseye-backports\nComponents: main\nSigned-By: /key\n'
        updated = self.luna.transform_deb822(text)
        self.assertEqual(updated.count('Signed-By: /key'), 3)
        self.assertIn('Enabled: no', updated)
        self.assertIn('URIs: https://archive.debian.org/debian-security', updated)
        self.assertEqual(updated, self.luna.transform_deb822(updated))
        unrelated = '# Third party\nTypes: deb\nURIs: https://example.org/debian\nSuites: bullseye\n\n\n'
        self.assertEqual(unrelated, self.luna.transform_deb822(unrelated))
        with self.assertRaises(RuntimeError):
            self.luna.transform_deb822(text.replace('bullseye-security', 'bookworm'))

    def test_config_backup_and_restore(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            path = directory / 'config'
            path.write_text('original')
            path.chmod(0o640)
            saved = self.luna.SavedFiles(directory)
            self.assertFalse(saved.save(path, 'original'))
            self.assertIsNone(saved.directory)
            saved.save(path, 'updated')
            self.assertEqual(path.stat().st_mode & 0o777, 0o640)
            saved.restore([path])
            self.assertEqual(path.read_text(), 'original')

    def wmsgd_fixture(self, directory, running=False, packaged=False, owner=None, native=False):
        luna = self.luna
        luna.UNIT_DIR = directory / 'systemd'
        luna.UNIT_DIR.mkdir()
        luna.WMSGD_FILES = (directory / 'init.d/wmsgd', directory / 'usr/bin/wmsgd')
        for path in luna.WMSGD_FILES:
            path.parent.mkdir(parents=True)
            path.write_text('vendor ' + path.name)
            path.chmod(0o755)
        unit = luna.UNIT_DIR / luna.WMSGD_UNIT
        if native:
            unit.write_text('[Service]\nExecStart=/usr/bin/wmsgd\n')
        state = {'running': running, 'packaged': packaged, 'owner': 'wmsgd' if packaged else owner}
        commands = []

        def command(*arguments, check=True):
            arguments = tuple(str(value) for value in arguments)
            commands.append(arguments)
            code, output = 0, ''
            if arguments[0] == 'dpkg-query':
                if arguments[1] == '--show':
                    code, output = (0, state['packaged'] if isinstance(state['packaged'], str) else 'installed') if state['packaged'] else (1, '')
                elif arguments[1] == '--search':
                    code, output = (0, state['owner'] + ': ' + arguments[-1]) if state['owner'] else (1, '')
                else:
                    self.fail('Unexpected dpkg-query command: ' + str(arguments))
            elif arguments[:2] == ('dpkg', '--purge'):
                self.assertFalse(state['running'], 'Never run maintainer scripts while the network daemon is active')
                self.assertEqual(arguments, ('dpkg', '--purge', 'wmsgd'))
                state['packaged'], state['owner'] = False, None
                for path in luna.WMSGD_FILES:
                    path.unlink(missing_ok=True)
                # A package postrm may also delete the local mask.
                unit.unlink(missing_ok=True)
            elif arguments[:2] == ('systemctl', 'show'):
                output = 'masked' if unit.is_symlink() else 'loaded' if any(path.exists() for path in luna.WMSGD_FILES) else 'not-found'
            elif arguments[:2] == ('systemctl', 'is-active'):
                code = 0 if state['running'] else 3
            elif arguments[:2] == ('systemctl', 'mask'):
                unit.symlink_to('/dev/null')
            elif arguments not in (('dpkg', '--no-act', '--purge', 'wmsgd'), ('systemctl', 'disable', 'wmsgd.service'), ('systemctl', 'daemon-reload')):
                self.fail('Unexpected command: ' + str(arguments))
            result = types.SimpleNamespace(returncode=code, stdout=output, stderr='')
            if check and code:
                raise RuntimeError('mock command failed')
            return output if check else result

        return command, commands, state, unit

    def test_wmsgd_preview_preserves_files_service_and_package(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state, unit = self.wmsgd_fixture(directory, packaged=True, native=True)
            original = unit.read_text()
            saved = self.luna.SavedFiles(directory)
            with patch.object(self.luna, 'command', command):
                self.luna.cleanup_wmsgd(True, saved)
            self.assertEqual(unit.read_text(), original)
            self.assertTrue(state['packaged'])
            self.assertIsNone(saved.directory)
            self.assertTrue(all(args[0] == 'dpkg-query' or args[:2] == ('systemctl', 'show') or args[:2] == ('systemctl', 'is-active') or args == ('dpkg', '--no-act', '--purge', 'wmsgd') for args in commands))

    def test_active_wmsgd_is_blocked_at_boot_without_running_stop_hooks(self):
        for packaged in (False, True):
            with self.subTest(packaged=packaged), tempfile.TemporaryDirectory() as directory:
                directory = Path(directory)
                command, commands, state, unit = self.wmsgd_fixture(directory, running=True, packaged=packaged, native=True)
                original = unit.read_text()
                saved = self.luna.SavedFiles(directory)
                with patch.object(self.luna, 'command', command):
                    self.luna.cleanup_wmsgd(False, saved)
                    self.luna.cleanup_wmsgd(False, saved)
                self.assertEqual(unit.readlink(), Path('/dev/null'))
                self.assertTrue(state['running'])
                self.assertTrue(all(path.exists() for path in self.luna.WMSGD_FILES))
                self.assertFalse(any(args[0] == 'dpkg' for args in commands))
                backup = saved.directory / str(unit).lstrip('/')
                self.assertEqual(backup.read_text(), original)

    def test_unowned_wmsgd_cleanup_is_backed_up_and_idempotent(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state, unit = self.wmsgd_fixture(directory)
            saved = self.luna.SavedFiles(directory)
            with patch.object(self.luna, 'command', command):
                self.luna.cleanup_wmsgd(False, saved)
                self.luna.cleanup_wmsgd(False, saved)
            self.assertEqual(unit.readlink(), Path('/dev/null'))
            self.assertTrue(all(not path.exists() for path in self.luna.WMSGD_FILES))
            for path in self.luna.WMSGD_FILES:
                backup = saved.directory / str(path).lstrip('/')
                self.assertEqual(backup.read_text(), 'vendor wmsgd')
                self.assertEqual(backup.stat().st_mode & 0o777, 0o755)
            self.assertFalse(any(args[0] == 'dpkg' for args in commands))

    def test_inactive_wmsgd_package_is_purged_and_mask_restored(self):
        for status in ('installed', 'config-files'):
            with self.subTest(status=status), tempfile.TemporaryDirectory() as directory:
                directory = Path(directory)
                command, commands, state, unit = self.wmsgd_fixture(directory, packaged=status)
                with patch.object(self.luna, 'command', command):
                    self.luna.cleanup_wmsgd(False, self.luna.SavedFiles(directory))
                self.assertFalse(state['packaged'])
                self.assertEqual(unit.readlink(), Path('/dev/null'))
                self.assertLess(commands.index(('dpkg', '--no-act', '--purge', 'wmsgd')), commands.index(('dpkg', '--purge', 'wmsgd')))
                self.assertTrue(all(args in (('dpkg', '--no-act', '--purge', 'wmsgd'), ('dpkg', '--purge', 'wmsgd')) for args in commands if args[0] == 'dpkg'))

    def test_wmsgd_files_in_another_vendor_package_are_preserved(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state, unit = self.wmsgd_fixture(directory, owner='vendor-hardware-bundle')
            with patch.object(self.luna, 'command', command):
                self.luna.cleanup_wmsgd(False, self.luna.SavedFiles(directory))
            self.assertTrue(all(path.exists() for path in self.luna.WMSGD_FILES))
            self.assertEqual(unit.readlink(), Path('/dev/null'))
            self.assertFalse(any(args[0] == 'dpkg' for args in commands))

    def test_wmsgd_purge_refusal_and_unknown_ownership_make_no_changes(self):
        for failure in ('purge', 'ownership'):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as directory:
                directory = Path(directory)
                command, commands, state, unit = self.wmsgd_fixture(directory, packaged=True)

                def failing(*arguments, check=True):
                    if failure == 'purge' and arguments[0] == 'dpkg':
                        raise RuntimeError('reverse dependency')
                    if failure == 'ownership' and arguments[:2] == ('dpkg-query', '--search'):
                        return types.SimpleNamespace(returncode=2, stdout='', stderr='unreadable database')
                    return command(*arguments, check=check)

                with patch.object(self.luna, 'command', failing), self.assertRaises(RuntimeError):
                    self.luna.cleanup_wmsgd(False, self.luna.SavedFiles(directory))
                self.assertFalse(unit.is_symlink())
                self.assertTrue(all(path.exists() for path in self.luna.WMSGD_FILES))
                self.assertFalse(any(args[:2] in (('systemctl', 'disable'), ('systemctl', 'mask')) for args in commands))

    def test_absent_wmsgd_is_a_noop(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state, unit = self.wmsgd_fixture(directory)
            for path in self.luna.WMSGD_FILES:
                path.unlink()
            with patch.object(self.luna, 'command', command):
                saved = self.luna.SavedFiles(directory)
                self.luna.cleanup_wmsgd(False, saved)
            self.assertFalse(unit.is_symlink())
            self.assertIsNone(saved.directory)
            self.assertTrue(all(args[0] == 'dpkg-query' or args[:2] == ('systemctl', 'show') for args in commands))

    def network_fixture(self, directory, running=True):
        luna = self.luna
        luna.UNIT_DIR = directory / 'systemd'
        luna.UNIT_DIR.mkdir()
        luna.NET_CLASS = directory / 'net'
        (luna.NET_CLASS / 'eth0/device').mkdir(parents=True)
        luna.NETWORK_PENDING = directory / 'network-pending.json'
        luna.NETWORK_SETUP = directory / 'network-setup.json'
        luna.NETWORK_LINKS = directory / 'networkd-links'
        luna.NETWORK_LINKS.mkdir()
        luna.NETWORK_PROFILE_DIRS = (directory / 'nm-profiles',)
        luna.NETWORK_PROFILE_DIRS[0].mkdir()
        profile = luna.NETWORK_PROFILE_DIRS[0] / 'wired.nmconnection'
        profile.write_text('[connection]\ntype=ethernet\n')
        luna.WMSGD_FILES = (directory / 'init.d/wmsgd', directory / 'usr/bin/wmsgd')
        state = {'nm_active': True, 'nm_enabled': 'enabled', 'backend': 'wpa_supplicant',
                 'device_state': '100 (connected)', 'autoconnect': 'yes', 'profile': str(profile),
                 'units': {'networking.service': {'enabled': 'enabled', 'active': 'active' if running else 'inactive'},
                           'wpa_supplicant@.service': {'enabled': 'disabled', 'active': 'inactive'}},
                 'links': [{'ifname': 'eth0', 'ifindex': 2, 'addr_info': [{'scope': 'global'}]},
                           {'ifname': 'docker0', 'ifindex': 3, 'addr_info': [{'scope': 'global'}]}]}
        commands = []

        def mode(name):
            path = luna.UNIT_DIR / name
            return 'masked' if path.is_symlink() and os.readlink(path) == '/dev/null' else state['units'].get(name, {}).get('enabled', '')

        def command(*arguments, check=True):
            arguments = tuple(str(value) for value in arguments)
            commands.append(arguments)
            code, output = 0, ''
            if arguments[:2] == ('systemctl', 'list-unit-files'):
                self.assertIn('ifup@*.service', arguments)
                self.assertNotIn('docker.service', arguments)
                output = 'NetworkManager.service %s enabled\n' % state['nm_enabled']
                for name in set(state['units']) | set(luna.NETWORK_UNITS):
                    if mode(name):
                        output += '%s %s -\n' % (name, mode(name))
            elif arguments[:2] == ('systemctl', 'list-units'):
                self.assertIn('dhcpcd@*.service', arguments)
                output = 'NetworkManager.service loaded %s running NetworkManager\n' % ('active' if state['nm_active'] else 'inactive')
                for name, unit in state['units'].items():
                    if '@.' not in name:
                        output += '%s loaded %s running service\n' % (name, unit['active'])
            elif arguments[:2] == ('systemctl', 'show'):
                self.assertNotIn('@.', arguments[2], 'Never query a template as a runtime unit')
                output = ('masked' if mode(arguments[2]) == 'masked' else 'loaded' if mode(arguments[2]) else 'not-found') if '--property=LoadState' in arguments else mode(arguments[2])
            elif arguments[:2] == ('systemctl', 'is-active'):
                code = 0 if state['units'].get(arguments[-1], {}).get('active') == 'active' else 3
            elif arguments[:2] == ('systemctl', 'enable'):
                self.assertEqual(arguments[2], 'NetworkManager.service')
                state['nm_enabled'] = 'enabled'
            elif arguments[:2] == ('systemctl', 'disable'):
                state['units'][arguments[2]]['enabled'] = 'disabled'
            elif arguments[:2] == ('systemctl', 'mask'):
                (luna.UNIT_DIR / arguments[2]).symlink_to('/dev/null')
            elif arguments == ('systemctl', 'daemon-reload'):
                pass
            elif arguments == ('NetworkManager', '--print-config'):
                output = '[device]\nwifi.backend=%s\n' % state['backend']
            elif arguments[0] == 'nmcli':
                output = 'yes' if state['autoconnect'] == 'yes' else 'no'
                if 'UUID,TYPE,FILENAME' in arguments:
                    output = '11111111-1111-4111-8111-111111111111:ethernet:%s' % state['profile']
                if arguments[-2:] == ('device', 'show'):
                    output = 'GENERAL.DEVICE:eth0\nGENERAL.TYPE:ethernet\nGENERAL.STATE:%s\nGENERAL.CON-UUID:11111111-1111-4111-8111-111111111111\n' % state['device_state']
            elif arguments[0] == 'ip':
                output = json.dumps(state['links'])
            elif arguments[:2] == ('dpkg-query', '--show'):
                code = 1
            else:
                self.fail('Unexpected command (possibly network mutation): %s' % (arguments,))
            result = types.SimpleNamespace(returncode=code, stdout=output, stderr='')
            if check and code:
                raise RuntimeError('fixture command failed')
            return output if check else result
        return command, commands, state

    def test_luna_preparation_masks_all_jeehost_managers_and_keeps_live_network(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state = self.network_fixture(directory)
            state['units']['dhcpcd@eth0.service'] = {'enabled': 'enabled', 'active': 'active'}
            state['units']['connman.service'] = {'enabled': 'enabled', 'active': 'inactive'}
            native = self.luna.UNIT_DIR / 'connman.service'
            native.write_text('[Service]\nExecStart=/custom/connman\n')
            alias = self.luna.UNIT_DIR / 'dhcpcd5.service'
            alias.symlink_to('/lib/systemd/system/dhcpcd.service')
            saved = self.luna.SavedFiles(directory)
            output = io.StringIO()
            with patch.object(self.luna, 'command', command), patch('sys.stdout', output):
                self.luna.fix_network(False, saved)
            self.assertIn('Redémarrage nécessaire', output.getvalue())
            self.assertEqual(state['units']['networking.service']['active'], 'active')
            self.assertEqual(state['units']['dhcpcd@eth0.service']['active'], 'active')
            self.assertTrue(state['nm_active'])
            for name in (*self.luna.NETWORK_UNITS, 'dhcpcd@eth0.service'):
                self.assertEqual((self.luna.UNIT_DIR / name).readlink(), Path('/dev/null'))
            for name in ('NetworkManager.service', 'wpa_supplicant.service', 'systemd-resolved.service', 'docker.service', 'ModemManager.service'):
                self.assertFalse((self.luna.UNIT_DIR / name).exists())
                self.assertFalse((self.luna.UNIT_DIR / name).is_symlink())
            self.assertFalse(any(args[0] in ('ifdown', 'ifup', 'dhclient') or args[:2] in (('systemctl', 'stop'), ('systemctl', 'restart')) or '--now' in args for args in commands))
            backup = saved.directory / str(native).lstrip('/')
            self.assertIn('/custom/connman', backup.read_text())
            self.assertEqual((saved.directory / str(alias).lstrip('/')).readlink(), Path('/lib/systemd/system/dhcpcd.service'))
            self.assertEqual((saved.directory / 'network-units.json').stat().st_mode & 0o777, 0o600)
            saved.restore([native, alias])
            self.assertIn('/custom/connman', native.read_text())
            self.assertEqual(alias.readlink(), Path('/lib/systemd/system/dhcpcd.service'))

    def test_luna_network_preview_is_read_only_and_after_reboot_is_idempotent(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state = self.network_fixture(directory)
            saved = self.luna.SavedFiles(directory)
            with patch.object(self.luna, 'command', command), patch('sys.stdout', io.StringIO()):
                self.luna.fix_network(True, saved)
                self.assertEqual(list(self.luna.UNIT_DIR.iterdir()), [])
                self.assertIsNone(saved.directory)
                self.assertFalse(any(args[:2] in (('systemctl', 'enable'), ('systemctl', 'disable'), ('systemctl', 'mask')) for args in commands))
                self.luna.fix_network(False, saved)
                for unit in state['units'].values():
                    unit['active'] = 'inactive'  # reboot: blocked units do not start
                fresh = self.luna.SavedFiles(directory)
                out = io.StringIO()
                with patch('sys.stdout', out):
                    self.luna.fix_network(False, fresh)
                self.assertIsNone(fresh.directory)
                self.assertIn('aucun redémarrage nécessaire', out.getvalue())

    def test_luna_network_refuses_unowned_links_inactive_nm_and_pending_jeehost(self):
        for case in ('inactive', 'unmanaged', 'external', 'autoconnect', 'temporary-profile', 'missing-profile', 'iwd', 'pending', 'setup'):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                directory = Path(directory)
                command, commands, state = self.network_fixture(directory)
                if case == 'inactive': state['nm_active'] = False
                if case == 'unmanaged': state['device_state'] = '10 (unmanaged)'
                if case == 'external': state['device_state'] = '100 (connected (externally))'
                if case == 'autoconnect': state['autoconnect'] = 'no'
                if case == 'temporary-profile': state['profile'] = '/run/NetworkManager/system-connections/temporary.nmconnection'
                if case == 'missing-profile': Path(state['profile']).unlink()
                if case == 'iwd': state['backend'] = 'iwd'
                if case == 'pending': self.luna.NETWORK_PENDING.write_text('{}')
                if case == 'setup': self.luna.NETWORK_SETUP.write_text('{"phase":"awaiting-reboot"}')
                saved = self.luna.SavedFiles(directory)
                with patch.object(self.luna, 'command', command), self.assertRaises(RuntimeError):
                    self.luna.fix_network(False, saved)
                self.assertEqual(list(self.luna.UNIT_DIR.iterdir()), [])
                self.assertIsNone(saved.directory)
                self.assertFalse(any(args[:2] in (('systemctl', 'enable'), ('systemctl', 'disable'), ('systemctl', 'mask')) for args in commands))

    def test_luna_network_preserves_active_vendor_daemon_until_reboot(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            command, commands, state = self.network_fixture(directory)
            state['units']['wmsgd.service'] = {'enabled': 'enabled', 'active': 'active'}
            (self.luna.UNIT_DIR / 'wmsgd.service').write_text('[Service]\nExecStart=/usr/bin/wmsgd\n')
            with patch.object(self.luna, 'command', command), patch('sys.stdout', io.StringIO()):
                self.luna.fix_network(False, self.luna.SavedFiles(directory))
            self.assertEqual(state['units']['wmsgd.service']['active'], 'active')
            self.assertEqual((self.luna.UNIT_DIR / 'wmsgd.service').readlink(), Path('/dev/null'))
            self.assertFalse(any(args[0] == 'dpkg' or args[:2] == ('systemctl', 'stop') for args in commands))

    def test_luna_network_refuses_unmanaged_physical_bridge_and_networkd_virtual_link(self):
        for name in ('br0', 'wg0'):
            with self.subTest(interface=name), tempfile.TemporaryDirectory() as directory:
                directory = Path(directory)
                command, commands, state = self.network_fixture(directory)
                state['links'].append({'ifname': name, 'ifindex': 4, 'addr_info': [{'scope': 'global'}]})
                if name == 'br0':
                    (self.luna.NET_CLASS / 'br0/brif/eth0').mkdir(parents=True)
                else:
                    (self.luna.NETWORK_LINKS / '4').write_text('NETWORK_FILE=/etc/systemd/network/wg0.network\n')
                with patch.object(self.luna, 'command', command), self.assertRaisesRegex(RuntimeError, 'pas pilotée'):
                    self.luna.fix_network(False, self.luna.SavedFiles(directory))
                self.assertEqual(list(self.luna.UNIT_DIR.iterdir()), [])

    def test_luna_and_jeehost_share_the_competing_manager_allowlist(self):
        # This is a compatibility contract: the script must prepare every unit
        # that the installed application would otherwise flag as a conflict.
        source = (ROOT / 'internal/network/setup_types.go').read_text()
        units = source.split('var legacyUnits = []string{', 1)[1].split('}', 1)[0]
        self.assertEqual(set(self.luna.NETWORK_UNITS), set(re.findall(r'"([^"]+)"', units)))

    def test_fstab_adopts_manual_fix_and_rejects_conflicts(self):
        initial = '/swapfile none swap defaults 0 0\n'
        updated = self.luna.render_fstab(initial, '/dev/mmcblk1p9', 'abcd-1234')
        self.assertEqual(updated, self.luna.render_fstab(updated, '/dev/mmcblk1p9', 'abcd-1234'))
        self.assertIn(initial.strip(), updated)
        with self.assertRaises(RuntimeError):
            self.luna.render_fstab('/somewhere /var/lib/docker none bind 0 0\n', '/dev/mmcblk1p9', 'abcd-1234')

    def test_storage_preparation_without_docker_and_second_run(self):
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            luna = self.luna
            luna.BASE = directory / 'data'
            luna.ROOTS = (directory / 'var/lib/docker', directory / 'var/lib/containerd')
            luna.FSTAB = directory / 'fstab'
            luna.UNIT_DIR = directory / 'systemd'
            luna.FSTAB.write_text('/swapfile none swap defaults 0 0\n')
            for root in luna.ROOTS:
                root.mkdir(parents=True)
                (root / 'cache').write_text(root.name)
            mounts, commands = {}, []

            def mount_info(path, exact=False):
                return mounts.get(Path(path)) if exact else mounts.get(Path(path), {'fstype': 'overlay'})

            def command(*args, check=True):
                commands.append(args)
                if args[0] == 'mount':
                    target = Path(args[-1])
                    if args[1] == '-t':
                        (target / 'upper').mkdir()
                        (target / 'work').mkdir()
                        fsroot = '/'
                    else:
                        fsroot = '/jeehost-runtime/' + target.name
                    mounts[target] = {'fstype': 'ext4', 'uuid': 'abcd-1234', 'fsroot': fsroot}
                elif args[0] == 'findmnt':
                    return '{"filesystems":[]}'
                elif args[0] == 'du':
                    return '1024 test'
                elif args[0] == 'cp':
                    shutil.copytree(args[-2], args[-1], dirs_exist_ok=True)
                elif args[0] == 'umount':
                    mounts.pop(Path(args[-1]), None)
                    return types.SimpleNamespace(returncode=0)
                return ''

            with patch.object(luna, 'mount_info', mount_info), patch.object(luna, 'command', command), patch.object(luna, 'select_userdata', return_value=('/dev/mmcblk1p9', 'abcd-1234')), patch.object(luna, 'verify_default_roots'), patch.object(luna, 'active', return_value=False), patch.object(luna, 'service_exists', return_value=False):
                saved = luna.SavedFiles(directory)
                args = types.SimpleNamespace(device=None, check=True)
                luna.fix_storage(args, saved)
                self.assertEqual(commands, [])
                args.check = False

                def interrupted(*arguments, check=True):
                    if arguments[0] == 'cp' and Path(arguments[-1]).name == 'containerd':
                        raise RuntimeError('copy interrupted')
                    return command(*arguments, check=check)

                with patch.object(luna, 'command', interrupted), self.assertRaisesRegex(RuntimeError, 'copy interrupted'):
                    luna.fix_storage(args, saved)
                self.assertEqual(mounts, {})
                self.assertEqual(luna.FSTAB.read_text(), '/swapfile none swap defaults 0 0\n')
                for root in luna.ROOTS:
                    self.assertEqual((root / 'cache').read_text(), root.name)
                shutil.rmtree(luna.BASE)
                commands.clear()
                luna.fix_storage(args, saved)
                first_fstab = luna.FSTAB.read_text()
                copy_count = sum(command[0] == 'cp' for command in commands)
                luna.fix_storage(args, saved)
                self.assertEqual(sum(command[0] == 'cp' for command in commands), copy_count)
                self.assertEqual(luna.FSTAB.read_text(), first_fstab)
                for root in luna.ROOTS:
                    self.assertEqual((luna.BASE / 'jeehost-runtime' / root.name / 'cache').read_text(), root.name)
                    self.assertEqual((root / 'cache').read_text(), root.name)


class InstallerShell(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='jeehost-installer-test-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        self.work = self.root / 'work'
        self.work.mkdir()
        # Python is only the test driver; neither Python nor jq is on the installer's PATH.
        for tool in ('bash', 'dpkg', 'tar', 'gzip', 'sha256sum', 'mktemp', 'head',
                     'stat', 'od', 'chmod', 'rm', 'timeout', 'cp'):
            (self.bin / tool).symlink_to(shutil.which(tool))
        curl = self.bin / 'curl'
        curl.write_text('#!' + sys.executable + '\n' + r'''
import json, os, sys
from pathlib import Path
args = sys.argv[1:]
root = Path(os.environ['TEST_FIXTURE'])
with (root / 'curl.jsonl').open('a') as log:
    log.write(json.dumps(args) + '\n')
if os.environ.get('TEST_DOWNLOAD_ERROR'):
    sys.exit(22)
if '--head' in args:
    print(os.environ.get('TEST_LATEST_URL', 'https://github.com/jeedom/jeehost/releases/tag/v0.3.2'), end='')
else:
    sys.stdout.buffer.write((root / args[-1].rsplit('/', 1)[-1]).read_bytes())
''')
        curl.chmod(0o755)
        apt = self.bin / 'apt-get'
        apt.write_text('#!/bin/sh\nexit 99\n')
        apt.chmod(0o755)
        self.env = {**os.environ, 'TEST_BIN': str(self.bin), 'TEST_FIXTURE': str(self.root),
                    'TMPDIR': str(self.work), 'TEST_ARCH': 'amd64', 'TEST_CURRENT': '',
                    'GH_TOKEN': 'must-not-be-used', 'GITHUB_TOKEN': 'must-not-be-used'}
        self.make_release()

    def make_release(self, arch='amd64', binary=None, members=None, checksums=None):
        if binary is None:
            binary = bytearray(64)
            binary[:6] = b'\x7fELF\x02\x01'
            binary[18:20] = {'amd64': 62, 'arm64': 183}[arch].to_bytes(2, 'little')
        self.binary = bytes(binary)
        name = f'jeehost_linux_{arch}.tar.gz'
        stream = io.BytesIO()
        with tarfile.open(fileobj=stream, mode='w:gz') as archive:
            for member_name, kind in members or [('jeehost', tarfile.REGTYPE)]:
                member = tarfile.TarInfo(member_name)
                member.type = kind
                if kind in (tarfile.SYMTYPE, tarfile.LNKTYPE):
                    member.linkname = '/etc/passwd'
                    archive.addfile(member)
                else:
                    member.size = len(binary)
                    archive.addfile(member, io.BytesIO(binary))
        data = stream.getvalue()
        (self.root / name).write_bytes(data)
        digest = hashlib.sha256(data).hexdigest()
        (self.root / 'SHA256SUMS').write_text(
            checksums if checksums is not None else f'{digest}  {name}\n')

    def shell(self, command, *args, mock_binary=True):
        script = '''
source ./install.sh
PATH="$TEST_BIN"
check_host() { :; }
platform_architecture() { echo "$TEST_ARCH"; }
installed_version() { echo "$TEST_CURRENT"; }
'''
        if mock_binary:
            script += '''
run_jeehost() {
    printf '%s\\n' "$@" > "$TEST_FIXTURE/invocation"
    stat -c %a "$1" > "$TEST_FIXTURE/mode"
    cp "$1" "$TEST_FIXTURE/verified-binary"
    return "${TEST_INSTALL_STATUS:-0}"
}
'''
        return subprocess.run(['/bin/bash', '-c', script + command, 'test', *args],
                              cwd=ROOT, env=self.env, capture_output=True, text=True)

    def calls(self):
        log = self.root / 'curl.jsonl'
        return [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []

    def assert_rejected(self, result, message):
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn(message, result.stderr)
        self.assertFalse((self.root / 'invocation').exists())
        self.assertEqual(list(self.work.iterdir()), [])

    def test_public_install_without_python_or_jq_for_each_architecture(self):
        for arch in ('amd64', 'arm64'):
            with self.subTest(arch=arch):
                self.env['TEST_ARCH'] = arch
                self.make_release(arch)
                result = self.shell('if command -v python3 || command -v jq; then exit 98; fi; main "$@"',
                                    '--address', '192.0.2.10', '--port', '0082')
                self.assertEqual(result.returncode, 0, result.stderr)
                invocation = (self.root / 'invocation').read_text().splitlines()
                self.assertEqual(invocation[1:], ['--address', '192.0.2.10', '--port', '82'])
                self.assertEqual(Path(invocation[0]).name, 'jeehost')
                self.assertEqual((self.root / 'verified-binary').read_bytes(), self.binary)
                self.assertEqual((self.root / 'mode').read_text().strip(), '755')
                self.assertEqual(list(self.work.iterdir()), [])
        for call in self.calls():
            self.assertEqual(call[0], '--disable')
            self.assertIn('--proto', call)
            self.assertIn('--proto-redir', call)
            self.assertEqual(call[call.index('--proto-redir') + 1], '=https')
            self.assertNotIn('must-not-be-used', ' '.join(call))
            self.assertNotIn('api.github.com', call[-1])
            if '--head' not in call:
                self.assertIn('/releases/download/v0.3.2/', call[-1])

    def test_explicit_prerelease_bypasses_latest_and_allows_requested_downgrade(self):
        self.env['TEST_CURRENT'] = '0.4.0-beta.1'
        result = self.shell('main "$@"', '--version', 'v0.3.2-beta.1+build.7')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(self.calls()), 2)
        self.assertTrue(all('/download/v0.3.2-beta.1+build.7/' in call[-1] for call in self.calls()))

    def test_equals_options_and_help(self):
        help_result = self.shell('main --help')
        self.assertEqual(help_result.returncode, 0, help_result.stderr)
        self.assertIn('Usage', help_result.stdout)
        self.assertEqual(self.calls(), [])
        result = self.shell('main "$@"', '--version=0.3.2', '--address=192.0.2.10', '--port=82')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / 'invocation').read_text().splitlines()[1:],
                         ['--address', '192.0.2.10', '--port', '82'])

    def test_default_install_does_not_downgrade_newer_beta(self):
        self.env['TEST_CURRENT'] = '0.4.0-beta.1'
        self.assert_rejected(self.shell('main'), 'plus récent')
        self.assertEqual(len(self.calls()), 1)

    def test_semver_comparison(self):
        cases = [('0.4.0-beta.1', '0.3.2', True), ('0.3.2-beta.1', '0.3.2', False),
                 ('0.3.2', '0.3.2-beta.1', True), ('v0.3.2+new', '0.3.2+old', False),
                 ('1.0.0-beta.10', '1.0.0-beta.2', True),
                 ('1.0.0-beta.2', '1.0.0-beta.10', False),
                 ('1.0.0-beta', '1.0.0-alpha', True), ('1.0.0-2', '1.0.0-beta', False),
                 ('1.0.0-beta', '1.0.0-2', True), ('1.0.0-beta.1', '1.0.0-beta', True),
                 ('1.0.0-beta', '1.0.0-beta.1', False), ('1.2.9', '1.10.0', False)]
        commands = [f'if version_newer {shlex.quote(a)} {shlex.quote(b)}; then echo yes; else echo no; fi'
                    for a, b, _ in cases]
        result = self.shell('\n'.join(commands))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout.splitlines(), ['yes' if newer else 'no' for _, _, newer in cases])

    def test_latest_rejects_wrong_origin_bad_version_and_prerelease(self):
        for url in ('https://example.org/releases/tag/v0.3.2',
                    'https://github.com/jeedom/jeehost/releases/tag/bad',
                    'https://github.com/jeedom/jeehost/releases/tag/v0.4.0-beta.1'):
            with self.subTest(url=url):
                self.env['TEST_LATEST_URL'] = url
                self.assert_rejected(self.shell('main'), 'release')

    def test_cli_rejects_invalid_options_before_downloading(self):
        for args in (['--version'], ['--version', '../bad'], ['--address', '--port'], ['--port', '0'],
                     ['--port', '65536'], ['--port', 'abc'], ['--token-file', '/tmp/token']):
            with self.subTest(args=args):
                self.assert_rejected(self.shell('main "$@"', *args), 'ERREUR')
        self.assertEqual(self.calls(), [])

    def test_checksum_absent_ambiguous_or_wrong_never_executes_binary(self):
        name = 'jeehost_linux_amd64.tar.gz'
        digest = hashlib.sha256((self.root / name).read_bytes()).hexdigest()
        for checksums in ('', f'{digest}  other.tar.gz\n', f'{"0" * 64}  {name}\n',
                          f'{digest}  {name}\n{digest}  {name}\n', f'bad  {name}\n'):
            with self.subTest(checksums=checksums):
                (self.root / 'SHA256SUMS').write_text(checksums)
                self.assert_rejected(self.shell('main'), 'SHA-256')

    def test_checksum_accepts_uppercase_and_binary_marker_without_final_newline(self):
        name = 'jeehost_linux_amd64.tar.gz'
        digest = hashlib.sha256((self.root / name).read_bytes()).hexdigest().upper()
        (self.root / 'SHA256SUMS').write_text(f'{digest} *{name}')
        result = self.shell('main')
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_archive_rejects_links_duplicate_missing_or_wrong_binary(self):
        for members in ([('jeehost', tarfile.SYMTYPE)], [('jeehost', tarfile.LNKTYPE)],
                        [('jeehost', tarfile.DIRTYPE)], [('other', tarfile.REGTYPE)],
                        [('jeehost', tarfile.REGTYPE), ('jeehost', tarfile.REGTYPE)]):
            with self.subTest(members=members):
                self.make_release(members=members)
                self.assert_rejected(self.shell('main'), 'Archive invalide')
        for data in (b'not an ELF', b'', b'\x7fELF\x01\x01' + b'\0' * 58):
            with self.subTest(binary=data):
                self.make_release(binary=data)
                self.assert_rejected(self.shell('main'), 'ne correspond pas')
        self.make_release('arm64')
        shutil.copyfile(self.root / 'jeehost_linux_arm64.tar.gz', self.root / 'jeehost_linux_amd64.tar.gz')
        digest = hashlib.sha256((self.root / 'jeehost_linux_amd64.tar.gz').read_bytes()).hexdigest()
        (self.root / 'SHA256SUMS').write_text(f'{digest}  jeehost_linux_amd64.tar.gz\n')
        self.assert_rejected(self.shell('main'), 'linux/amd64')

    def test_archive_only_streams_jeehost_and_never_extracts_other_paths(self):
        self.make_release(members=[('../escaped', tarfile.REGTYPE), ('jeehost', tarfile.REGTYPE)])
        result = self.shell('main')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.root / 'escaped').exists())
        self.assertEqual(list(self.work.iterdir()), [])

    def test_download_failure_and_size_limits_cleanup_without_execution(self):
        self.env['TEST_DOWNLOAD_ERROR'] = '1'
        self.assert_rejected(self.shell('main "$@"', '--version', '0.3.2'), 'Téléchargement')
        del self.env['TEST_DOWNLOAD_ERROR']
        self.assert_rejected(self.shell('MAX_BINARY_SIZE=20; main'), 'volumineux')
        self.make_release(binary=self.binary + b'x' * 256)
        self.assert_rejected(self.shell('MAX_BINARY_SIZE=200; main'), 'volumineux')

    def test_real_binary_receives_install_service_arguments(self):
        arch = subprocess.check_output(['dpkg', '--print-architecture'], text=True).strip()
        self.env['TEST_ARCH'] = arch
        self.make_release(arch, binary=Path('/bin/echo').read_bytes())
        result = self.shell('main "$@"', '--version', '0.3.2', '--port', '82', mock_binary=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('install service --port 82', result.stdout)
        self.assertEqual(list(self.work.iterdir()), [])

    def test_failed_service_install_keeps_failure_status_and_cleans_workdir(self):
        self.env['TEST_INSTALL_STATUS'] = '73'
        result = self.shell('main')
        self.assertEqual(result.returncode, 73, result.stderr)
        self.assertEqual(list(self.work.iterdir()), [])


class LNSService(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.manifest = json.loads((ROOT / 'internal/deploy/testdata/plugin-lns.json').read_text())
        self.command = self.manifest['containers'][0]['command']
        self.data = self.root / 'postgres-data'
        self.data.mkdir()
        self.entrypoint = self.root / 'entrypoint'
        self.entrypoint.write_text('#!/bin/sh\ntest "$1" = postgres\n')
        self.entrypoint.chmod(0o755)

    def bootstrap(self, check=True):
        script = self.command[2].replace('/lns', str(self.root / 'config'))
        script = script.replace('/docker-entrypoint-initdb.d', str(self.root / 'initdb'))
        script = script.replace('/usr/local/bin/docker-entrypoint.sh', str(self.entrypoint))
        # Ownership changes need container users; all other bootstrap operations run for real.
        script = 'chown() { :; }; ' + script
        return subprocess.run(
            [*self.command[:2], script, *self.command[3:]],
            env={**os.environ, 'PGDATA': str(self.data)},
            capture_output=True, text=True, check=check,
        )

    def test_bootstrap_configuration_and_persistence(self):
        self.bootstrap()
        config = self.root / 'config'
        password = (config / 'postgres-password').read_text()
        server_file = config / 'chirpstack/chirpstack.toml'
        server = tomllib.loads(server_file.read_text())
        self.assertRegex(password, r'^[a-f0-9]{64}$')
        self.assertRegex(server['api']['secret'], r'^[a-f0-9]{64}$')
        self.assertNotEqual(password, server['api']['secret'])
        self.assertIn(f':{password}@postgres/chirpstack?', server['postgresql']['dsn'])
        self.assertTrue(server['integration']['mqtt']['json'])
        self.assertEqual(['eu868'], server['network']['enabled_regions'])
        self.assertEqual(0o600, (config / 'postgres-password').stat().st_mode & 0o777)
        self.assertEqual(0o640, server_file.stat().st_mode & 0o777)

        region_file = config / 'chirpstack/region_eu868.toml'
        region = tomllib.loads(region_file.read_text())['regions'][0]
        self.assertEqual('eu868', region['id'])
        self.assertEqual('eu868', region['gateway']['backend']['mqtt']['topic_prefix'])
        self.assertEqual('tcp://mosquitto:1883', region['gateway']['backend']['mqtt']['server'])
        self.assertEqual(869525000, region['network']['rx2_frequency'])
        self.assertEqual(5, len(region['network']['extra_channels']))
        self.assertEqual(10, len(region['gateway']['channels']))
        for name, backend in [('udp', 'semtech_udp'), ('basicstation', 'basic_station')]:
            gateway = tomllib.loads((config / f'gateway/{name}.toml').read_text())
            self.assertEqual(backend, gateway['backend']['type'])
            self.assertEqual('protobuf', gateway['integration']['marshaler'])
            self.assertEqual('eu868/gateway/{{ .GatewayID }}/command/#', gateway['integration']['mqtt']['command_topic_template'])
            self.assertEqual(['tcp://mosquitto:1883'], gateway['integration']['mqtt']['auth']['generic']['servers'])
        self.assertIn('pg_trgm', (self.root / 'initdb/001-lns.sql').read_text())
        self.assertIn('hstore', (self.root / 'initdb/001-lns.sql').read_text())

        # Recreating containers preserves API tokens, DB credentials and local config edits.
        region_file.write_text(region_file.read_text() + '# local edit\n')
        before = {p.relative_to(config): p.read_bytes() for p in config.rglob('*') if p.is_file()}
        (self.data / 'PG_VERSION').write_text('16\n')
        self.bootstrap()
        self.assertEqual(before, {p.relative_to(config): p.read_bytes() for p in config.rglob('*') if p.is_file()})

        # A new installation receives independent secrets.
        other = LNSService()
        other.setUp()
        try:
            other.bootstrap()
            self.assertNotEqual(password, (other.root / 'config/postgres-password').read_text())
        finally:
            other.doCleanups()

    def test_existing_database_does_not_regenerate_missing_credentials(self):
        self.bootstrap()
        (self.data / 'PG_VERSION').write_text('16\n')
        for relative in ['postgres-password', 'chirpstack/chirpstack.toml']:
            path = self.root / 'config' / relative
            saved = path.read_bytes()
            path.unlink()
            self.assertNotEqual(0, self.bootstrap(check=False).returncode)
            self.assertFalse(path.exists())
            path.write_bytes(saved)


if __name__ == '__main__':
    unittest.main()
