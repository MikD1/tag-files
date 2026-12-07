"""Disposable Docker check for the downloadable installer and host data lifecycle."""
import base64
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import tarfile
import tempfile
import time
import unittest
import urllib.error
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parent.parent


@unittest.skipUnless(os.environ.get('TAG_FILES_DEPLOYMENT_INTEGRATION') == '1',
                     'set TAG_FILES_DEPLOYMENT_INTEGRATION=1 for disposable Docker host-data checks')
class HostDataIntegration(unittest.TestCase):
    def pull_new_pair(self, deployment, work, run, next_images):
        # The publisher and Compose share this test daemon, so put the original
        # tags back in its cache after publishing the next pair to loopback.
        registry = run(['docker', 'run', '-d', '-p', '127.0.0.1::5000',
                        'registry:3.0.0@sha256:6c5666b861f3505b116bb9aa9b25175e71210414bd010d92035ff64018f9457e']).strip()
        self.addCleanup(run, ['docker', 'rm', '-fv', registry])
        port = run(['docker', 'inspect', '-f', '{{(index (index .NetworkSettings.Ports "5000/tcp") 0).HostPort}}', registry]).strip()
        prefix = f'127.0.0.1:{port}/fixture/tag-files'
        images = {role: f'{prefix}-{role}:stable' for role in ('app', 'storage')}
        label = 'tag-files.test-release'
        for role, ref in images.items():
            cid = run(['docker', 'compose', 'ps', '-aq', role], deployment).strip()
            original = run(['docker', 'inspect', '-f', '{{.Image}}', cid]).strip()
            empty = run(['docker', 'create', next_images[role]]).strip()
            try:
                candidate = run(['docker', 'commit', '--change', f'LABEL {label}=next', empty, ref]).strip()
            finally:
                run(['docker', 'rm', '-v', empty])
            self.addCleanup(subprocess.run, ['docker', 'image', 'rm', candidate], capture_output=True)
            self.addCleanup(subprocess.run, ['docker', 'image', 'rm', ref], capture_output=True)
            run(['docker', 'push', ref])
            run(['docker', 'tag', original, ref])

        assets = work / 'channel-release'
        run([ROOT / 'scripts/release-images', 'installer-assets', '--version', 'v0.1.3',
             '--repository', 'fixture/tag-files', '--directory', assets])
        expected = json.loads(run(['docker', 'compose', 'config', '--format', 'json'], deployment))
        # Substitute the test registry for GHCR in the downloaded release asset.
        release_compose = (assets / 'compose.yml').read_text().replace('ghcr.io/fixture/tag-files', prefix)
        (deployment / 'compose.yml').write_text(release_compose)
        self.assertFalse((deployment / 'compose.override.yml').exists())
        for role, ref in images.items():
            expected['services'][role]['image'] = ref
        self.assertEqual(json.loads(run(['docker', 'compose', 'config', '--format', 'json'], deployment)), expected)
        settings = {path: hashlib.sha256((deployment / path).read_bytes()).digest()
                    for path in ('.env', 'secrets/s3_access_key', 'secrets/s3_secret_key')}
        self.assertEqual(set(run(['docker', 'compose', 'config', '--images'], deployment).splitlines()), set(images.values()))
        run(['docker', 'compose', 'stop'], deployment)
        run(['docker', 'compose', 'pull'], deployment)
        run(['docker', 'compose', 'up', '-d'], deployment)
        for role in images:
            cid = run(['docker', 'compose', 'ps', '-q', role], deployment).strip()
            self.assertEqual(run(['docker', 'inspect', '-f', '{{index .Config.Labels "' + label + '"}}', cid]).strip(), 'next')
        for path, digest in settings.items():
            self.assertEqual(hashlib.sha256((deployment / path).read_bytes()).digest(), digest, path)

    def test_installer_recreate_backup_update_and_restore_preserve_host_library(self):
        app = os.environ.get('TAG_FILES_APP_IMAGE', 'tag-files-app:local')
        storage = os.environ.get('TAG_FILES_STORAGE_IMAGE', 'tag-files-storage:local-check')
        format2_storage = os.environ.get('TAG_FILES_DESKTOP_V2_IMAGE')
        tool = os.environ.get('TAG_FILES_BACKUP_IMAGE', 'tag-files-cold-backup:local-drill')
        project = 'tag-files-host-data-' + uuid.uuid4().hex[:10]
        with socket.socket() as sock:
            sock.bind(('127.0.0.1', 0))
            port = sock.getsockname()[1]
        environment = {k: v for k, v in os.environ.items() if not k.startswith(('COMPOSE_', 'TAG_FILES_'))}
        environment['PYTHONDONTWRITEBYTECODE'] = '1'
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        origin = f'http://127.0.0.1:{port}'

        def request(route, data=None, method=None, headers=None, raw=False):
            headers = dict(headers or {})
            if isinstance(data, dict):
                data = json.dumps(data).encode()
                headers.update({'Content-Type':'application/json', 'Idempotency-Key':str(uuid.uuid4())})
            with opener.open(urllib.request.Request(origin + route, data=data, method=method, headers=headers), timeout=20) as response:
                content = response.read()
                return content if raw else json.loads(content)

        def run(command, cwd=ROOT):
            result = subprocess.run(list(map(str, command)), cwd=cwd, env=environment,
                                    text=True, capture_output=True, timeout=240)
            self.assertEqual(result.returncode, 0, result.stderr)
            return result.stdout

        def ready():
            deadline = time.monotonic() + 90
            while True:
                try:
                    request('/health/ready', raw=True)
                    return
                except (OSError, urllib.error.URLError):
                    self.assertLess(time.monotonic(), deadline, 'application never became ready')
                    time.sleep(0.25)

        # TMPDIR can select a host-backed disk for archive capacity checks.
        with tempfile.TemporaryDirectory(prefix='tag-files-host-data-') as temporary:
            work = Path(temporary)
            deployment = work / 'library with spaces'
            restored = work / 'restored library'
            current = deployment
            try:
                run(['sh', ROOT / 'scripts/setup.sh', '--version', 'v0.1.2', '--skip-pull',
                     '--app-image', app, '--storage-image', format2_storage or storage, '--project', project,
                     '--port', port, '--directory', deployment])
                for name in ('data', 'data/metadata', 'data/media', 'scratch'):
                    info = (deployment / name).stat()
                    self.assertEqual(info.st_mode & 0o777, 0o700)
                    self.assertEqual(info.st_uid, os.getuid())
                self.assertTrue((deployment / 'data/metadata/library.sqlite').is_file())
                for role, source in (('app', 'data/metadata'), ('storage', 'data/media')):
                    cid = run(['docker', 'compose', 'ps', '-q', role], deployment).strip()
                    info = json.loads(run(['docker', 'inspect', cid]))[0]
                    native = [m for m in info['Mounts'] if m['Destination'] == '/data']
                    self.assertEqual([(m['Type'], m['Source']) for m in native], [('bind', str(deployment / source))])
                    self.assertEqual(info['Config']['User'], f'{os.getuid()}:{os.getgid()}')
                request('/api/v1/tags', {'name':'persistent雪'})
                request('/api/v1/collections', {'name':'Host data'})
                fixture = (ROOT / 'app/internal/media/testdata/quadrants.png').read_bytes()
                created = request('/api/v1/upload-sessions', {'files':[{
                    'clientFileId':str(uuid.uuid4()), 'filename':'host-data.png', 'size':len(fixture)}]})
                session = created['sessions'][0]
                upload = '/api/v1/upload-sessions/' + session['id']
                part = request(upload + '/parts/1', fixture, 'PUT', {
                    'Content-Type':'application/octet-stream', 'X-Upload-Generation':str(session['generation']),
                    'X-Part-SHA256':base64.b64encode(hashlib.sha256(fixture).digest()).decode()})
                request(upload + '/complete', {'generation':session['generation'],
                        'parts':[{'partNumber':1, 'etag':part['etag']}]})
                deadline = time.monotonic() + 90
                while True:
                    items = request('/api/v1/items')
                    if items['totalItems'] == 1 and items['items'][0].get('posterUrl'):
                        break
                    self.assertLess(time.monotonic(), deadline, 'media and poster did not publish')
                    time.sleep(0.25)
                before = {route:request(route) for route in ('/api/v1/items','/api/v1/tags','/api/v1/collections')}
                content_url = items['items'][0]['contentUrl']
                self.assertEqual(request(content_url, raw=True), fixture)

                # Removing all containers/networks must leave the host library intact.
                run(['docker', 'compose', 'down', '--volumes'], deployment)
                self.assertTrue((deployment / 'data/metadata/library.sqlite').is_file())
                self.assertTrue(any((deployment / 'data/media').iterdir()))
                run(['docker', 'compose', 'up', '-d'], deployment)
                ready()
                for route, expected in before.items():
                    self.assertEqual(request(route), expected)
                self.assertEqual(request(content_url, raw=True), fixture)

                media = deployment / 'data/media'
                marker = media / '.tag-files-storage.json'

                def change_root_inode(library):
                    # Only the disposable root inode changes. Move the original
                    # files back to their original names, including the marker.
                    run(['docker', 'compose', 'stop'], library)
                    media = library / 'data/media'
                    old_root = work / ('previous-media-' + uuid.uuid4().hex)
                    media.rename(old_root)
                    media.mkdir(mode=0o700)
                    self.assertNotEqual(media.stat().st_ino, old_root.stat().st_ino)
                    for entry in old_root.iterdir():
                        entry.rename(media / entry.name)

                if format2_storage:
                    old_marker = json.loads(marker.read_bytes())
                    self.assertEqual(old_marker['formatVersion'], 2)
                    change_root_inode(deployment)
                    run(['docker', 'compose', 'start', 'storage'], deployment)
                    deadline = time.monotonic() + 30
                    while 'different physical volume root' not in run(['docker', 'compose', 'logs', 'storage'], deployment):
                        self.assertLess(time.monotonic(), deadline, 'format 2 storage did not reject the changed fingerprint')
                        time.sleep(0.25)

                # Unrelated host files must not be traversed as configuration.
                (deployment / 'unrelated').mkdir()
                (deployment / 'unrelated/excluded').symlink_to('/not/a/backup/input')
                run([ROOT / 'scripts/update', '--directory', deployment, '--version', 'v0.1.3',
                     '--app-image', app, '--storage-image', storage, '--no-pull',
                     '--backup-tool-image', tool, '--backup-destination', work / 'backups',
                     '--backup-generation', 'before-update'])
                ready()
                if format2_storage:
                    upgraded = marker.read_bytes()
                    state = json.loads(upgraded)
                    self.assertEqual(state['formatVersion'], 3)
                    for field in ('id', 'libraryId', 'volumeId'):
                        self.assertEqual(state[field], old_marker[field])
                    for _ in range(2):
                        change_root_inode(deployment)
                        run(['docker', 'compose', 'up', '--force-recreate', '-d'], deployment)
                        ready()
                        self.assertEqual(marker.read_bytes(), upgraded)
                        self.assertEqual(request(content_url, raw=True), fixture)
                archive = work / 'backups/before-update'
                self.assertTrue((archive / 'complete').is_file())
                with tarfile.open(archive / 'deployment.tar') as config_archive:
                    names = config_archive.getnames()
                    self.assertFalse(any(n.startswith(('data/', 'scratch/', 'unrelated/')) for n in names))
                for route, expected in before.items():
                    self.assertEqual(request(route), expected)
                self.assertEqual(request(content_url, raw=True), fixture)
                run(['docker', 'compose', 'stop'], deployment)
                restored.mkdir(mode=0o700)
                (restored / 'data').mkdir(mode=0o700)
                for name in ('metadata', 'media'):
                    (restored / 'data' / name).mkdir(mode=0o700)
                run([ROOT / 'tools/backup/cold-backup', 'restore', '--image', tool,
                     '--app-container', project + '-app-1', '--storage-container', project + '-storage-1',
                     '--metadata-directory', restored / 'data/metadata', '--storage-directory', restored / 'data/media',
                     '--archive', archive, '--deployment-output', restored])
                (restored / 'scratch').mkdir(mode=0o700)
                for directory in (deployment / 'data', restored / 'data'):
                    for path in directory.rglob('*'):
                        self.assertEqual(path.stat().st_uid, os.getuid(), str(path))
                current = restored
                run(['docker', 'compose', 'up', '-d', '--wait', '--wait-timeout', '180'], restored)
                for route, expected in before.items():
                    self.assertEqual(request(route), expected)
                self.assertEqual(request(content_url, raw=True), fixture)
                library_id = request('/api/v1/system/status')['libraryId']
                restored_marker = restored / 'data/media/.tag-files-storage.json'
                restored_state = json.loads(restored_marker.read_bytes())
                if format2_storage:
                    self.assertEqual(restored_state['formatVersion'], 2)
                    change_root_inode(restored)
                self.pull_new_pair(restored, work, run, {'app': app, 'storage': storage})
                ready()
                self.assertEqual(request('/api/v1/system/status')['libraryId'], library_id)
                upgraded_state = json.loads(restored_marker.read_bytes())
                self.assertEqual(upgraded_state['formatVersion'], 3)
                for field in ('id', 'libraryId', 'volumeId'):
                    self.assertEqual(upgraded_state[field], restored_state[field])
                for route, expected in before.items():
                    self.assertEqual(request(route), expected)
                self.assertEqual(request(content_url, raw=True), fixture)
                new_tag = request('/api/v1/tags', {'name': 'created-after-update'})
                self.assertIn(new_tag['resource'], request('/api/v1/tags'))
                run(['docker', 'compose', 'stop'], restored)
                run([ROOT / 'tools/backup/cold-backup', 'backup', '--image', tool,
                     '--app-container', project + '-app-1', '--storage-container', project + '-storage-1',
                     '--metadata-directory', restored / 'data/metadata', '--storage-directory', restored / 'data/media',
                     '--deployment', restored, '--destination', work / 'backups', '--generation', 'after-update'])
                archived_compose = work / 'archived-compose.yml'
                with tarfile.open(work / 'backups/after-update/deployment.tar') as config_archive:
                    self.assertNotIn('compose.override.yml', config_archive.getnames())
                    archived_compose.write_bytes(config_archive.extractfile('compose.yml').read())
                pinned = json.loads(run(['docker', 'compose', '--project-directory', restored,
                                         '--env-file', restored / '.env', '-f', archived_compose,
                                         'config', '--format', 'json']))
                for role in ('app', 'storage'):
                    image = run(['docker', 'inspect', '-f', '{{.Image}}', project + '-' + role + '-1']).strip()
                    exact_id = run(['docker', 'image', 'inspect', '-f', '{{.Id}}', image]).strip()
                    self.assertEqual(pinned['services'][role]['image'], exact_id)
                self.assertIn(':stable', (restored / 'compose.yml').read_text())
                print('Host data: installer, container recreation, full media bytes, update/cold backup, nested restore and registry-backed Compose update passed')
            finally:
                if (current / 'compose.yml').is_file():
                    subprocess.run(['docker', 'compose', 'down', '--volumes', '--timeout', '120'],
                                   cwd=current, env=environment, capture_output=True, timeout=240, check=True)


if __name__ == '__main__':
    unittest.main()
