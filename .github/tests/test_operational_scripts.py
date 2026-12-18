import hashlib
import io
import json
import os
from pathlib import Path
import shutil
import shlex
import sys
import subprocess
import tarfile
import tempfile
import tomllib
import unittest

ROOT = Path(__file__).resolve().parents[2]


class InstallerShell(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='jeehost-installer-test-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        self.work = self.root / 'work'
        self.work.mkdir()
        self.ca = self.root / 'ca-certificates.crt'
        self.ca.write_text('fixture')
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
if args[-1] == 'https://raw.githubusercontent.com/jeedom/jeehost/main/install.sh':
    # Even a failed download can leave executable text on stdout.
    print('echo started > "$TEST_FIXTURE/started"')
    sys.exit(22 if os.environ.get('TEST_DOWNLOAD_ERROR') else 0)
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
CA_BUNDLE="$TEST_FIXTURE/ca-certificates.crt"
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

    def test_syntax_and_stdin_entrypoint(self):
        subprocess.run(['bash', '-n', 'install.sh'], cwd=ROOT, check=True)
        result = subprocess.run(['bash', '-s', '--', '--help'], input=(ROOT / 'install.sh').read_text(),
                                capture_output=True, text=True, check=True)
        self.assertIn('Usage', result.stdout)

    def mock_apt(self):
        shutil.copy(self.bin / 'curl', self.root / 'curl')
        (self.bin / 'apt-get').write_text(r'''#!/bin/sh
set -e
echo "$*" >> "$TEST_FIXTURE/apt.log"
case " $* " in
    *" update "*) exit "${TEST_UPDATE_STATUS:-0}" ;;
    *" install "*)
        cp "$TEST_FIXTURE/curl" "$TEST_BIN/curl"
        echo fixture > "$TEST_FIXTURE/ca-certificates.crt" ;;
    *) exit 99 ;;
esac
''')

    def test_missing_prerequisites_only(self):
        self.mock_apt()
        log = self.root / 'apt.log'
        for missing in (['curl'], ['ca-certificates'], ['curl', 'ca-certificates']):
            with self.subTest(missing=missing):
                if 'curl' in missing:
                    (self.bin / 'curl').unlink()
                if 'ca-certificates' in missing:
                    self.ca.unlink()
                result = self.shell('ensure_tools; ensure_tools')
                self.assertEqual(result.returncode, 0, result.stderr)
                update, install = log.read_text().splitlines()
                self.assertTrue(update.endswith('update'))
                self.assertIn('--no-remove', install)
                self.assertIn('--no-upgrade', install)
                self.assertEqual(install.split(' install ')[1].split(), missing)
                log.unlink()

    def readme_install(self):
        command = (ROOT / 'README.md').read_text().split('```bash\n', 1)[1].split('```', 1)[0]
        command = command.replace('/etc/ssl/certs/ca-certificates.crt', '"$TEST_FIXTURE/ca-certificates.crt"')
        return subprocess.run(['/bin/bash', '-c', command], cwd=self.root, capture_output=True,
                              text=True, env={**self.env, 'PATH': str(self.bin)})

    def test_readme_bootstraps_without_curl_and_skips_apt_when_ready(self):
        self.mock_apt()
        (self.bin / 'curl').unlink()
        self.ca.unlink()
        for _ in range(2):
            result = self.readme_install()
            self.assertEqual(result.returncode, 0, result.stderr)
            (self.root / 'started').unlink()
        update, install = (self.root / 'apt.log').read_text().splitlines()
        self.assertIn('update', update)
        self.assertTrue(install.endswith('curl ca-certificates'))

    def test_readme_never_runs_partial_download_or_continues_after_apt_error(self):
        self.env['TEST_DOWNLOAD_ERROR'] = '1'
        self.assertEqual(self.readme_install().returncode, 22)
        self.assertFalse((self.root / 'started').exists())
        self.mock_apt()
        self.ca.unlink()
        self.env['TEST_UPDATE_STATUS'] = '100'
        self.assertEqual(self.readme_install().returncode, 100)
        self.assertEqual(len(self.calls()), 1)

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

    def test_installed_version_compared_to_latest_stable(self):
        cases = [('0.4.0-beta.1', 'v0.3.2', True), ('0.3.2-beta.1', 'v0.3.2', False),
                 ('v0.3.2+new', 'v0.3.2+old', False), ('1.2.9', 'v1.10.0', False),
                 ('2026.12.13', 'v2026.12.9', True), ('2026.12.13', 'v2026.12.13', False),
                 ('v2027.1.1-beta.2+build.1', 'v2026.12.13+build-2', True)]
        commands = [f'if newer_than_stable {shlex.quote(a)} {shlex.quote(b)}; then echo yes; else echo no; fi'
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
