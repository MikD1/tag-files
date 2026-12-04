"""POSIX downloadable migration orchestration against a disposable Docker boundary."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('migrate.sh')
APP = 'sha256:' + '1' * 64
STORAGE = 'sha256:' + '2' * 64
MIGRATE = 'sha256:' + '3' * 64
MINIO = 'sha256:' + '4' * 64
OPERATION = '5' * 32
OLD_FORMAT = ('TARGET_DIR.migration was created by an older migration release. Finish that migration '
              'with the release that created it, or delete TARGET_DIR and TARGET_DIR.migration and start again.')
WATCHDOG = 'the old installation was started during the migration, so the temporary MinIO was stopped'
STABLE_COMPOSE = """services:
  app:
    image: ghcr.io/example/library-app:stable
  storage:
    image: ghcr.io/example/library-storage:stable
"""
DOCKER = r'''
import json, os, pathlib, sys, time
args=sys.argv[1:]
with open(os.environ['STUB_LOG'],'a') as log:log.write(json.dumps(args)+'\n')
config=json.loads(os.environ.get('STUB_CONFIG','{}'))
state=pathlib.Path(os.environ['STUB_STATE'])
minio=state/'minio-running';network=state/'network'
if args==['compose','version']:print('v2')
elif args[0]=='info':print('linux amd64')
elif args[:2]==['image','inspect']:
 ref=args[-1]
 if '--format' in args:
  template=args[args.index('--format')+1]
  print('linux amd64' if template=='{{.Os}} {{.Architecture}}' else (ref if ref.startswith('sha256:') else 'sha256:'+('1' if 'app' in ref else '2' if 'storage' in ref else '3')*64))
 else:print('[{}]')
elif args[0]=='pull':pass
elif args[0]=='ps':
 if '--filter' not in args:print('source-app\nsource-minio')
 elif 'name=^/fixture-source-minio$' in args and minio.exists():print('temporary-minio-id')
elif args[0]=='inspect':print('[]')
elif args[:2]==['container','inspect']:
 template=args[args.index('--format')+1]
 if 'State' in template:
  running='true' if config.get('legacy_running') else 'false'
  print(running+' false false\nfalse false false')
 elif 'NetworkSettings' in template:print(config.get('aliases','frozen-minio temporary '))
 else:sys.exit(12)
elif args[:2]==['volume','ls']:pass
elif args[:2]==['network','inspect']:
 if not network.exists():sys.exit(1)
 if '--format' in args:print(network.read_text())
elif args[:2]==['network','create']:
 label=args[args.index('--label')+1].split('=',1)[1]
 network.write_text(('true ' if '--internal' in args else 'false ')+label);print('network-id')
elif args[:2]==['network','connect']:
 if config.get('connect_fails'):sys.exit(1)
elif args[:2]==['network','rm']:
 if network.exists():network.unlink()
elif args[0]=='stop':
 if args[-1]=='temporary-minio-id' and minio.exists():minio.unlink()
elif args[0]=='rm':pass
elif args[0]=='run':
 mounts=[args[i+1] for i,x in enumerate(args) if x=='--mount']
 def mounted(dest):
  for m in mounts:
   fields=dict(piece.split('=',1) for piece in m.split(',') if '=' in piece)
   if fields.get('dst')==dest:return pathlib.Path(fields['src'])
  return None
 work=mounted('/work');target=mounted('/install')
 if 'begin-step' in args:
  step=int(args[args.index('--step')+1])
  name={1:'Checking the old installation',3:'Creating the new library',6:'Verifying',7:'Starting'}[step]
  (work/'progress.json').write_text(json.dumps({'stepIndex':step,'stepName':name,'updatedAt':'2000-01-01T00:00:00Z'}))
  print(f'Step {step}/7: {name}',file=sys.stderr);print(f'[{step}/7] {name}')
 elif 'mount-sources' in args:
  (work/'inspection-plan.json').write_text('{}');(work/'inspection-mounts.env').write_text('')
 elif 'canonical-mounts' in args:print('{}')
 elif 'discover' in args:
  if config.get('discover_fail'):sys.exit(9)
  values={args[i]:args[i+1] for i in range(len(args)-1) if args[i].startswith('--')}
  project=values.get('--project') or 'tag-files-auto'
  (work/'host.env').write_text('DB_MOUNT_KIND=bind\nDB_MOUNT_SOURCE='+os.environ['STUB_SOURCE']+'/data\nSTORAGE_MOUNT_KIND=bind\nSTORAGE_MOUNT_SOURCE='+os.environ['STUB_SOURCE']+'/data/minio_data\nSOURCE_DB_RELATIVE=tag-files.db\nSOURCE_STORAGE_IMAGE=sha256:'+'4'*64+'\nSOURCE_APP_ID=source-app\nSOURCE_STORAGE_ID=source-minio\nPROJECT='+project+'\nOPERATION_ID='+'5'*32+'\n')
  (work/'state.json').write_text('{"Format":2}')
  (work/'source-secrets').mkdir(exist_ok=True)
  (work/'source-minio.env').write_text('MINIO_ROOT_USER=admin\nMINIO_ROOT_PASSWORD=private\n')
  (work/'source-minio.args').write_text(config.get('minio_args','USER=\nENTRYPOINT=minio\nARG=server\nARG=/data\n'))
 elif 'prepare' in args:
  (work/'legacy-files').mkdir(exist_ok=True);(work/'legacy-files/manifest.json').write_text('{}');(work/'legacy-files/complete').write_text('verified')
  if not (work/'storage-stat.json').exists():(work/'storage-stat.json').write_text('{"format":1,"entries":[]}')
  if not (work/'config.json').exists():(work/'config.json').write_text('{}')
 elif 'setup-stage' in args:
  name='setup-attempt-'+os.urandom(16).hex();(work/name).mkdir();(work/'setup-stage.env').write_text('SETUP_STAGE='+name+'\n')
 elif 'publish-target' in args:
  stage=args[args.index('--stage')+1];destination=pathlib.Path(os.environ['STUB_TARGET'])
  if destination.exists():destination.rmdir()
  (work/stage).rename(destination)
 elif 'setup' in args:
  for d in ('data/metadata','data/media','scratch','secrets'):(target/d).mkdir(parents=True,exist_ok=True)
  (target/'.env').write_text('COMPOSE_PROJECT_NAME=fixture\n');(target/'compose.yml').write_text('services: {}\n');(target/'installation.json').write_text('{}')
 elif 'configure-target' in args:
  if not (work/'config.json').is_file():print('configuration from prepare is missing',file=sys.stderr);sys.exit(1)
  (work/'target-secrets').mkdir(exist_ok=True)
 elif 'catalog' in args:
  if config.get('legacy_running'):
   deadline=time.time()+20
   while time.time()<deadline and not (work/'watchdog-tripped').exists():time.sleep(0.1)
   print('source listing interrupted',file=sys.stderr);sys.exit(1)
  if config.get('catalog_fail'):print('insufficient free space: required 9 available 1',file=sys.stderr);sys.exit(6)
  (work/'journal').mkdir(exist_ok=True);(work/'journal/plan.json').write_text('{}');(work/'not-migrated.jsonl').write_text('')
 elif 'auto' in args:
  if config.get('mismatch'):
   (work/'journal/automatic-result.json').write_text('{"complete":false}')
   sys.exit(2)
  if config.get('auto_conflict'):sys.exit(9)
  if config.get('auto_fail'):print('injected verification blocker',file=sys.stderr);sys.exit(7)
  (work/'journal').mkdir(exist_ok=True);(work/'journal/automatic-result.json').write_text('{"complete":true}')
 elif 'compare-storage' in args:
  (work/'storage-changes.json').write_text('{}');print('Tag Files migration: warning: old storage entry changed outside .minio.sys: bucket/file',file=sys.stderr);print('1')
 elif 'failed-report' in args:(work/'report.txt').write_text('Tags  4  0  3  MISMATCH\n')
 elif 'finalize' in args:
  (work/'report.txt').write_text('Migration count report\n')
  (work/'verified.json').write_text('{"complete":true}')
 elif 'completed' in args:
  if not (work/'verified.json').is_file():sys.exit(1)
 elif 'verify-source' in args or 'wait-source' in args:pass
 elif '--detach' in args:minio.write_text('running');print('temporary-minio-id')
 else:print('unexpected run '+repr(args),file=sys.stderr);sys.exit(8)
elif args[0]=='compose':
 if 'ps' in args:pass
 elif 'up' in args or 'stop' in args:pass
 else:sys.exit(10)
else:print('unexpected '+repr(args),file=sys.stderr);sys.exit(11)
'''


def index(calls, predicate):
    return next(i for i, c in enumerate(calls) if predicate(c))


def run_of(command):
    return lambda c: c[0] == 'run' and command in c


class MigrationHostTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        docker = self.bin / 'docker'
        docker.write_text('#!' + sys.executable + '\n' + DOCKER)
        docker.chmod(0o755)
        self.stub_state = self.root / 'stub'
        self.stub_state.mkdir()
        self.source = self.root / "old library's data"
        self.source.mkdir()
        (self.source / 'compose.yml').write_text('services: {}\n')
        self.target = self.root / 'new library'
        self.work = Path(str(self.target) + '.migration')
        self.env = self.root / 'migration.env'
        self.env.write_text('SOURCE_DIR=' + str(self.source) + '\nTARGET_DIR=' + str(self.target) + '\n')
        self.log = self.root / 'docker.jsonl'

    def run_script(self, *args, config=None, skip_pull=True, script=SCRIPT):
        env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ['PATH'], STUB_LOG=str(self.log),
                   STUB_SOURCE=str(self.source), STUB_TARGET=str(self.target), STUB_STATE=str(self.stub_state),
                   STUB_CONFIG=json.dumps(config or {}))
        return subprocess.run(['sh', str(script), '--version', '1.2.3', '--app-image', 'app:local',
                               '--storage-image', 'storage:local', '--migration-image', 'migrate:local',
                               *(['--skip-pull'] if skip_pull else []), '--project', 'fixture', '--env-file', str(self.env), *args],
                              capture_output=True, text=True, env=env, timeout=120)

    def calls(self):
        return [json.loads(line) for line in self.log.read_text().splitlines()] if self.log.exists() else []

    def minio_call(self, calls):
        return next(c for c in calls if c[0] == 'run' and '--detach' in c)

    def test_one_command_reads_catalog_before_target_and_starts_app_after_verify(self):
        release_script = self.root / 'migrate.sh'
        release_script.write_text(SCRIPT.read_text().replace('@TAG_FILES_REPOSITORY@', 'example/library'))
        r = self.run_script(script=release_script)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn('https://github.com/example/library/releases/latest/download/compose.yml', r.stdout)
        self.assertIn('named volumes', r.stdout)
        calls = self.calls()
        prepare = index(calls, run_of('prepare'))
        create = index(calls, lambda c: c[:2] == ['network', 'create'])
        minio = index(calls, lambda c: c[0] == 'run' and '--detach' in c)
        wait = index(calls, run_of('wait-source'))
        catalog = index(calls, run_of('catalog'))
        setup = index(calls, run_of('setup'))
        configure = index(calls, run_of('configure-target'))
        storage = index(calls, lambda c: c[0] == 'compose' and 'up' in c and c[-1] == 'storage')
        connect = index(calls, lambda c: c[:2] == ['network', 'connect'])
        auto = index(calls, run_of('auto'))
        stop_minio = index(calls, lambda c: c[0] == 'stop' and c[-1] == 'temporary-minio-id')
        remove = index(calls, lambda c: c[:2] == ['network', 'rm'])
        compare = index(calls, run_of('compare-storage'))
        stop_storage = index(calls, lambda c: c[0] == 'compose' and 'stop' in c)
        finalize = index(calls, run_of('finalize'))
        app = index(calls, lambda c: c[0] == 'compose' and 'up' in c and c[-1] == 'app')
        for call in (calls[catalog], calls[auto]):
            self.assertIn('TAG_FILES_MIGRATION_TTY=0', call)
            self.assertIn('TAG_FILES_MIGRATION_STATE_PATH=' + str(self.work), call)
        self.assertIn('1', calls[finalize])
        order = [prepare, create, minio, wait, catalog, setup, configure, storage, connect, auto,
                 stop_minio, remove, compare, stop_storage, finalize, app]
        self.assertEqual(order, sorted(order))
        # Every phase boundary re-inspects Docker and re-verifies the source.
        verifies = [i for i, c in enumerate(calls) if c[0] == 'run' and 'verify-source' in c]
        for before, after in ((prepare, minio), (wait, catalog), (catalog, setup), (configure, storage),
                              (connect, auto), (auto, stop_minio), (stop_storage, finalize)):
            self.assertTrue(any(before < v < after for v in verifies), (before, after))

        self.assertEqual(calls[create], ['network', 'create', '--internal', '--label',
                                         'tag-files.migration.operation=' + OPERATION, 'fixture-migration'])
        self.assertEqual(calls[connect], ['network', 'connect', '--alias', 'frozen-minio', 'fixture_library',
                                          'fixture-source-minio'])
        self.assertEqual(calls[remove], ['network', 'rm', 'fixture-migration'])
        self.assertFalse((self.stub_state / 'network').exists())

        minio_call = calls[minio]
        self.assertIn('fixture-source-minio', minio_call)
        self.assertIn('--rm', minio_call)
        self.assertIn('--read-only', minio_call)
        self.assertIn('tag-files.migration.operation=' + OPERATION, minio_call)
        self.assertEqual(minio_call[minio_call.index('--network') + 1], 'fixture-migration')
        self.assertEqual(minio_call[minio_call.index('--network-alias') + 1], 'frozen-minio')
        for flag in ('-p', '--publish', '-P', '--publish-all', '--restart'):
            self.assertNotIn(flag, minio_call)
        self.assertFalse(any(x.startswith('--user') for x in minio_call))
        tmpfs = [minio_call[i + 1] for i, x in enumerate(minio_call) if x == '--tmpfs']
        self.assertEqual([t.split(':')[0] for t in tmpfs], ['/tmp', '/root/.minio', '/.minio'])
        self.assertEqual(minio_call[minio_call.index('--env-file') + 1], str(self.work / 'source-minio.env'))
        self.assertIn('type=bind,src=' + str(self.source) + '/data/minio_data,dst=/data', minio_call)
        self.assertFalse(any('readonly' in x and 'dst=/data' in x for x in minio_call))
        self.assertFalse(any('source-minio,dst' in x for x in minio_call))
        self.assertEqual(minio_call[-4:], ['--entrypoint=minio', MINIO, 'server', '/data'])

        wait_call = calls[wait]
        self.assertEqual(wait_call[wait_call.index('--network') + 1], 'fixture-migration')
        catalog_call = calls[catalog]
        self.assertIn('fixture-migrate-run', catalog_call)
        self.assertIn('--sig-proxy=true', catalog_call)
        self.assertEqual(catalog_call[catalog_call.index('--network') + 1], 'fixture-migration')
        self.assertIn('--user', catalog_call)
        self.assertEqual(catalog_call[-3:], ['catalog', '-config', '/work/config.json'])
        self.assertTrue(any('dst=/source,readonly' in x for x in catalog_call))
        self.assertTrue(any('dst=/source-secrets,readonly' in x for x in catalog_call))
        self.assertFalse(any('dst=/target' in x for x in catalog_call))
        auto_call = calls[auto]
        self.assertIn('fixture-migrate-run', auto_call)
        self.assertIn('--sig-proxy=true', auto_call)
        self.assertEqual(auto_call[auto_call.index('--network') + 1], 'fixture_library')
        self.assertTrue(any('dst=/source,readonly' in x for x in auto_call))
        self.assertTrue(any('dst=/target-secrets,readonly' in x for x in auto_call))
        self.assertFalse(any('source-minio' in x for x in auto_call if x.startswith('type=')))
        self.assertIn(str(self.work), r.stdout)
        self.assertIn('not-migrated.jsonl', r.stdout)
        self.assertIn('The stopped old installation is the rollback point', r.stdout)
        self.assertNotIn('rollback backup', r.stdout)
        self.assertIn('warning: old storage entry changed', r.stderr)
        self.assertFalse(any('down' in c or 'prune' in c for c in calls))

    def test_count_mismatch_prints_report_and_leaves_app_stopped(self):
        r = self.run_script(config={'mismatch': True})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn((self.work / 'report.txt').read_text(), r.stdout)
        self.assertIn('MISMATCH', r.stdout)
        self.assertFalse((self.work / 'verified.json').exists())
        self.assertFalse(any(c[0] == 'compose' and 'up' in c and 'app' in c for c in self.calls()))

    def test_failed_auto_keeps_app_stopped_and_retry_uses_same_state(self):
        r = self.run_script(config={'auto_fail': True})
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse(any(c[0] == 'compose' and 'up' in c and c[-1] == 'app' for c in self.calls()))
        self.assertTrue((self.work / 'legacy-files/complete').is_file())
        self.assertIn('The stopped old installation is the rollback point', r.stderr)
        self.assertNotIn('rollback material', r.stderr)
        # Cleanup stops the temporary MinIO and removes the owned network.
        self.assertFalse((self.stub_state / 'minio-running').exists())
        self.assertFalse((self.stub_state / 'network').exists())
        self.log.unlink()
        base = self.target / 'compose.yml'
        pinned = base.read_bytes()
        base.write_text(STABLE_COMPOSE)
        r = self.run_script(skip_pull=False)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('Restore its original pinned compose.yml', r.stderr)
        self.assertEqual(self.calls(), [])
        self.assertEqual(base.read_text(), STABLE_COMPOSE)
        base.write_bytes(pinned)
        (self.target / 'compose.override.yml').write_text('services: {}\n')
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse(any('setup' in c for c in self.calls()))
        self.assertTrue(any(c[0] == 'compose' and 'up' in c and c[-1] == 'app' and
                            c[c.index('-f') + 1] == str(self.target / 'compose.yml') for c in self.calls()))

    def test_failing_catalog_creates_no_target(self):
        r = self.run_script(config={'catalog_fail': True})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('insufficient free space', r.stderr)
        self.assertIn('catalog check stopped the migration; the target was not changed', r.stderr)
        self.assertFalse(self.target.exists())
        calls = self.calls()
        for command in ('setup-stage', 'setup', 'publish-target', 'configure-target', 'auto', 'finalize'):
            self.assertFalse(any(c[0] == 'run' and command in c for c in calls), command)
        self.assertFalse(any(c[0] == 'compose' and 'up' in c for c in calls))
        self.assertTrue(any(c[0] == 'stop' and c[-1] == 'temporary-minio-id' for c in calls))
        self.assertIn(['network', 'rm', 'fixture-migration'], calls)
        self.log.unlink()
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_watchdog_stops_temporary_minio_when_old_installation_starts(self):
        r = self.run_script(config={'legacy_running': True})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn(WATCHDOG, r.stderr)
        self.assertIn('docker compose stop', r.stderr)
        self.assertEqual(r.stderr.count(WATCHDOG), 1)
        self.assertTrue((self.work / 'watchdog-tripped').exists())
        self.assertFalse(self.target.exists())
        calls = self.calls()
        minio = index(calls, lambda c: c[0] == 'run' and '--detach' in c)
        watched = [i for i, c in enumerate(calls) if c[:2] == ['container', 'inspect'] and 'source-app' in c]
        self.assertTrue(watched and watched[0] > minio)
        self.assertEqual(calls[watched[0]][-2:], ['source-app', 'source-minio'])
        self.assertTrue(any(c[0] == 'stop' and c[-1] == 'temporary-minio-id' for c in calls[watched[0]:]))
        self.assertFalse(any(c[0] == 'run' and ('setup' in c or 'auto' in c) for c in calls))
        # A later run clears the stale marker before it starts a new watchdog.
        self.log.unlink()
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse((self.work / 'watchdog-tripped').exists())

    def test_temporary_minio_uses_legacy_user_entrypoint_and_home(self):
        args = ('USER=1000:1000\nTMPFS=/home/minio/.minio\nENTRYPOINT=/usr/bin/docker-entrypoint.sh\n'
                'ARG=minio\nARG=server\nARG=--console-address\nARG=:9001\nARG=/data\n')
        r = self.run_script(config={'minio_args': args})
        self.assertEqual(r.returncode, 0, r.stderr)
        minio = self.minio_call(self.calls())
        self.assertIn('--user=1000:1000', minio)
        tmpfs = [minio[i + 1] for i, x in enumerate(minio) if x == '--tmpfs']
        self.assertIn('/home/minio/.minio:size=16m', tmpfs)
        self.assertEqual(minio[minio.index(MINIO) - 1], '--entrypoint=/usr/bin/docker-entrypoint.sh')
        self.assertEqual(minio[minio.index(MINIO) + 1:], ['minio', 'server', '--console-address', ':9001', '/data'])

    def test_empty_entrypoint_resets_image_entrypoint(self):
        r = self.run_script(config={'minio_args': 'USER=\nENTRYPOINT=\nARG=minio\nARG=server\nARG=/data\n'})
        self.assertEqual(r.returncode, 0, r.stderr)
        minio = self.minio_call(self.calls())
        self.assertEqual(minio[minio.index(MINIO) - 1:], ['--entrypoint=', MINIO, 'minio', 'server', '/data'])

    def test_invalid_temporary_minio_protocol_is_refused_before_start(self):
        for args in ('ENTRYPOINT=minio\nUSER=\nARG=server\n', 'USER=\nTMPFS=/home/a:b\nENTRYPOINT=minio\n',
                     'USER=\nTMPFS=relative\nENTRYPOINT=minio\n', 'USER=\nARG=server\n', 'USER=\n',
                     'USER=\nENTRYPOINT=minio\nOTHER=x\n'):
            with self.subTest(args=args):
                if self.log.exists():
                    self.log.unlink()
                r = self.run_script(config={'minio_args': args})
                self.assertNotEqual(r.returncode, 0)
                self.assertIn('temporary MinIO', r.stderr)
                self.assertFalse(any(c[0] == 'run' and '--detach' in c for c in self.calls()))
                self.assertFalse(self.target.exists())

    def test_unlabelled_network_with_the_migration_name_is_refused(self):
        (self.stub_state / 'network').write_text('true ')
        r = self.run_script()
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('unrelated Docker network', r.stderr)
        calls = self.calls()
        self.assertFalse(any(c[:2] in (['network', 'rm'], ['network', 'create']) for c in calls))
        self.assertFalse(any(c[0] == 'run' and '--detach' in c for c in calls))
        self.assertTrue((self.stub_state / 'network').exists())

    def test_labelled_network_of_this_operation_is_reused(self):
        (self.stub_state / 'network').write_text('true ' + OPERATION)
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse(any(c[:2] == ['network', 'create'] for c in self.calls()))
        # A network of that name that is not internal was not created by this operation.
        (self.stub_state / 'network').write_text('false ' + OPERATION)
        self.work.joinpath('verified.json').unlink()
        r = self.run_script()
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('unrelated Docker network', r.stderr)

    def test_already_connected_temporary_minio_is_tolerated(self):
        r = self.run_script(config={'connect_fails': True})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.log.unlink()
        self.work.joinpath('verified.json').unlink()
        r = self.run_script(config={'connect_fails': True, 'aliases': 'temporary '})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('cannot connect the temporary source MinIO', r.stderr)
        self.assertFalse(any(c[0] == 'run' and 'auto' in c for c in self.calls()))

    def test_old_format_state_is_refused_before_docker(self):
        for name in ('rollback', 'source-minio', 'archive'):
            with self.subTest(name=name):
                self.work.mkdir(exist_ok=True)
                (self.work / 'state.json').write_text('{"Format":1}')
                (self.work / name).mkdir()
                r = self.run_script()
                self.assertNotEqual(r.returncode, 0)
                self.assertIn(OLD_FORMAT, r.stderr)
                self.assertEqual(self.calls(), [])
                (self.work / name).rmdir()

    def test_env_is_parsed_as_literal_data_and_unknown_keys_are_rejected(self):
        sentinel = self.root / 'executed'
        self.env.write_text('SOURCE_DIR=$(touch ' + str(sentinel) + ')\nTARGET_DIR=' + str(self.target) + '\n')
        r = self.run_script()
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse(sentinel.exists())
        self.assertFalse(self.target.exists())
        self.env.write_text('SOURCE_DIR=' + str(self.source) + '\nTARGET_DIR=' + str(self.target) + '\nOTHER=bad\n')
        r = self.run_script()
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse(self.target.exists())

    def test_unrelated_target_is_untouched_before_docker(self):
        self.target.mkdir()
        sentinel = self.target / 'keep'
        sentinel.write_text('old library')
        r = self.run_script()
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(sentinel.read_text(), 'old library')
        self.assertEqual(self.calls(), [])

    def test_existing_completed_run_skips_copy_and_preserves_running_app(self):
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.log.unlink()
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertFalse(any('auto' in c or 'prepare' in c or 'catalog' in c for c in self.calls()))
        self.assertFalse(any(c[0] == 'run' and '--detach' in c for c in self.calls()))

    def test_completed_run_managed_by_compose_never_restarts_pinned_release(self):
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.log.unlink()
        self.source.rename(self.root / 'retired source')
        progress = (self.work / 'progress.json').read_bytes()
        for name in ('compose.yml', 'compose.yaml', 'compose.override.yml', 'compose.override.yaml',
                     'docker-compose.override.yml', 'docker-compose.override.yaml'):
            with self.subTest(name=name):
                config = self.target / name
                original = config.read_bytes() if config.exists() else None
                config.write_text(STABLE_COMPOSE)
                r = self.run_script(skip_pull=False)
                self.assertEqual(r.returncode, 0, r.stderr)
                self.assertIn('docker compose up -d', r.stdout)
                self.assertIn(str(self.target), r.stdout)
                self.assertIn(str(self.work / 'report.txt'), r.stdout)
                self.assertNotIn('Tag Files is ready', r.stdout)
                self.assertEqual(self.calls(), [])
                self.assertEqual((self.work / 'progress.json').read_bytes(), progress)
                if original is None:
                    config.unlink()
                else:
                    config.write_bytes(original)

    def test_failed_discovery_is_retriable_after_source_is_stopped(self):
        r = self.run_script(config={'discover_fail': True})
        self.assertNotEqual(r.returncode, 0)
        self.assertIn('Step 1/7: Checking the old installation', r.stderr)
        self.assertIn('[1/7] Checking the old installation stopped', r.stderr)
        self.log.unlink()
        r = self.run_script()
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_unrelated_container_name_conflict_is_never_stopped(self):
        r = self.run_script(config={'auto_conflict': True})
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse(any(c[0] == 'stop' and c[-1] == 'fixture-migrate-run' for c in self.calls()))


if __name__ == '__main__':
    unittest.main()
