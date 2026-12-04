import contextlib
import gzip
import hashlib
import importlib.machinery
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest import mock

path = Path(__file__).with_name('release-images')
loader = importlib.machinery.SourceFileLoader('release_images', str(path))
spec = importlib.util.spec_from_loader(loader.name, loader)
release = importlib.util.module_from_spec(spec)
loader.exec_module(release)


class ReleaseImagesTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def archive(self, name='app', arch='amd64', version='v1.2.3', corrupt=False, compressed=False, runtime_config=None, destination=None, ref=None, base_layer=None):
        layer = b'actual layer contents\0' + name.encode()
        config_value = {'architecture': arch, 'os': 'linux', 'config': {'Labels': {
            'org.opencontainers.image.version': version,
            'org.opencontainers.image.revision': 'a' * 40}},
            'rootfs': {'type': 'layers', 'diff_ids': ['sha256:' + hashlib.sha256(layer).hexdigest()]}}
        if base_layer is not None:
            config_value['rootfs']['diff_ids'].insert(0, 'sha256:' + hashlib.sha256(base_layer).hexdigest())
        config_value['config'].update(runtime_config or {})
        config = json.dumps(config_value).encode()
        ref = ref or release.local_ref(name, arch)
        manifest = [{'Config': 'config.json', 'Layers': ['layer.tar'], 'RepoTags': [ref]}]
        if base_layer is not None:
            manifest[0]['Layers'].insert(0, 'base.tar')
        with tarfile.open(destination or self.root / f'{name}.tar', 'w') as archive:
            if base_layer is not None:
                info = tarfile.TarInfo('base.tar')
                info.size = len(base_layer)
                archive.addfile(info, io.BytesIO(base_layer))
            for member, data in [('config.json', config), ('layer.tar', gzip.compress(layer) if compressed else layer + (b'x' if corrupt else b'')),
                                 ('manifest.json', json.dumps(manifest).encode())]:
                info = tarfile.TarInfo(member)
                info.size = len(data)
                archive.addfile(info, io.BytesIO(data))
        return hashlib.sha256(config).hexdigest()

    def bundle(self, arch='amd64', version='v1.2.3'):
        for name in release.IMAGES:
            self.archive(name, arch=arch, version=version)
        bundle = release.prepare_bundle(self.root, version, arch, 'a' * 40, '42', '1')
        for entry in bundle['images'].values():
            entry['testedImageID'] = 'sha256:' + 'b' * 64
        bundle['sealed'] = True
        release.write_bundle(self.root, bundle)
        return bundle

    def verify(self, **kwargs):
        return release.verify_bundle(self.root, kwargs.get('version', 'v1.2.3'),
                                     kwargs.get('arch', 'amd64'), kwargs.get('commit', 'a' * 40),
                                     '42', '1')

    def test_real_archive_config_and_ordered_rootfs_hashes(self):
        config = self.archive()
        info = release.archive_identity(self.root / 'app.tar', release.local_ref('app', 'amd64'), 'amd64', 'v1.2.3')
        self.assertEqual(info['configDigest'], 'sha256:' + config)
        self.assertEqual(len(info['diffIDs']), 1)
        self.assertEqual(info['platform'], 'linux/amd64')

    def test_containerd_gzip_and_classic_plain_layers_have_same_identity(self):
        self.archive()
        plain = release.archive_identity(self.root / 'app.tar', release.local_ref('app', 'amd64'), 'amd64', 'v1.2.3')
        self.archive(compressed=True)
        compressed = release.archive_identity(self.root / 'app.tar', release.local_ref('app', 'amd64'), 'amd64', 'v1.2.3')
        self.assertEqual(plain, compressed)

    def test_both_archives_are_validated_before_any_publishing_side_effect(self):
        publish = self.root / 'publish'
        for arch in release.ARCHES:
            self.root = publish / arch
            self.root.mkdir(parents=True)
            self.bundle()  # arm64 folder deliberately contains amd64 receipt.
        with mock.patch.object(release, 'execute') as execute:
            with self.assertRaisesRegex(ValueError, 'architecture'):
                release.promote(publish, 'v1.2.3', False, 'Owner/Repo', 'a' * 40, '42', '1')
            execute.assert_not_called()

    def test_promote_loads_and_pushes_tested_images_without_build(self):
        self.promote_fixture()

    def test_backport_keeps_newer_compose_update_channel(self):
        self.promote_fixture(current=[(1, 2, 10), (1, 2, 10)], promote_stable=False)

    def test_backport_cannot_publish_installer_against_incomplete_newer_channel(self):
        self.promote_fixture(current=[(1, 2, 10), ()], incomplete_newer=True)

    def test_retry_finishes_interrupted_compose_channel_promotion(self):
        self.promote_fixture(current=[(1, 2, 3), (1, 2, 1)])

    def test_prerelease_preserves_compose_update_channel(self):
        self.promote_fixture(version='v1.2.3-rc.1', prerelease=True, promote_stable=False)

    def test_registry_config_mismatch_retains_evidence_and_never_changes_channels(self):
        self.promote_fixture(corrupt_registry=True)

    def test_registry_migration_config_mismatch_prevents_all_channel_changes(self):
        self.promote_fixture(corrupt_registry='migrate')

    def promote_fixture(self, corrupt_registry=False, current=((), ()), promote_stable=True,
                        version='v1.2.3', prerelease=False, incomplete_newer=False):
        publish = self.root / 'publish'
        bundles = {}
        for arch in release.ARCHES:
            self.root = publish / arch
            self.root.mkdir(parents=True)
            bundles[arch] = self.bundle(arch, version=version)
        source_configs = {}

        def inspect(ref):
            arch = ref.rsplit(':', 1)[1]
            name = next(name for name in release.IMAGES if name in ref)
            return {'Id': 'sha256:' + 'b' * 64, 'Architecture': arch, 'Os': 'linux',
                    'RootFS': {'Layers': bundles[arch]['images'][name]['identity']['diffIDs']},
                    'Config': {'Labels': {'org.opencontainers.image.version': version}}}

        def capture(command):
            if command[:3] == ['docker', 'image', 'push']:
                stage = command[3]
                arch = stage.rsplit('-', 1)[1]
                name = next(name for name in release.IMAGES if f'-{name}:' in stage)
                digest = 'sha256:' + hashlib.sha256(stage.encode()).hexdigest()
                source = stage.rsplit(':', 1)[0] + '@' + digest
                source_configs[source] = bundles[arch]['images'][name]['identity']
                return f'{stage}: digest: {digest} size: 123'
            identity = source_configs[command[-1]]
            return json.dumps({'config': {'digest': 'sha256:' + '0' * 64 if corrupt_registry is True or (corrupt_registry and f'-{corrupt_registry}@' in command[-1]) else identity['configDigest']}, 'layers': identity['diffIDs']})

        with contextlib.redirect_stdout(io.StringIO()), mock.patch.object(release, 'execute') as execute, mock.patch.object(release, 'capture', side_effect=capture), mock.patch.object(release, 'inspect_image', side_effect=inspect), mock.patch.object(release, 'registry_stable_version', side_effect=current) as stable:
            if corrupt_registry:
                with self.assertRaisesRegex(ValueError, 'registry config'):
                    release.promote(publish, 'v1.2.3', False, 'Owner/Repo', 'a' * 40, '42', '1')
                self.assertFalse(any(call.args[0][:4] == ['docker', 'buildx', 'imagetools', 'create'] for call in execute.call_args_list))
                receipt = json.loads((publish / 'publication.json').read_text())
                self.assertEqual(receipt['state'], 'failed')
                self.assertIn('@sha256:', receipt['images']['app']['architectures']['amd64']['source'])
                return
            if incomplete_newer:
                with self.assertRaisesRegex(ValueError, 'incomplete newer Compose update channel'):
                    release.promote(publish, version, prerelease, 'Owner/Repo', 'a' * 40, '42', '1')
                self.assertFalse(any('ghcr.io/owner/repo-app:stable' in c.args[0] for c in execute.call_args_list))
                self.assertEqual(json.loads((publish / 'publication.json').read_text())['state'], 'failed')
                return
            release.promote(publish, version, prerelease, 'Owner/Repo', 'a' * 40, '42', '1')
            commands = [call.args[0] for call in execute.call_args_list]
        self.assertEqual(stable.call_count, 0 if prerelease else 2)
        self.assertEqual(sum(c[:3] == ['docker', 'image', 'load'] for c in commands), len(release.IMAGES) * len(release.ARCHES))
        self.assertFalse(any(c[:2] == ['docker', 'build'] or c[:3] == ['docker', 'buildx', 'build'] for c in commands))
        manifests = [c for c in commands if c[:4] == ['docker', 'buildx', 'imagetools', 'create']]
        versioned = manifests[:len(release.IMAGES)]
        tags = release.release_tags(version, prerelease)
        self.assertEqual([cmd.count('--tag') for cmd in versioned], [len(tags)] * len(release.IMAGES))
        stable_refs = ['ghcr.io/owner/repo-app:stable', 'ghcr.io/owner/repo-storage:stable'] if promote_stable else []
        self.assertEqual([cmd[5] for cmd in manifests[len(release.IMAGES):]], stable_refs)
        self.assertTrue(all(len([x for x in c if '@sha256:' in x]) == len(release.ARCHES) for c in manifests))
        receipt = json.loads((publish / 'publication.json').read_text())
        self.assertEqual(receipt['version'], version)
        self.assertEqual(set(receipt['images']), {'app', 'storage', 'migrate'})
        for name in release.IMAGES:
            repo = f'ghcr.io/owner/repo-{name}'
            expected = [repo + ':' + tag for tag in tags]
            if repo + ':stable' in stable_refs:
                expected.append(repo + ':stable')
            self.assertEqual(receipt['images'][name]['publishedTags'], expected)

    def test_registry_stable_version_checks_all_published_platforms(self):
        ref = 'ghcr.io/owner/repo-app:stable'
        config = lambda version: {'config': {'Labels': {'org.opencontainers.image.version': version}}}
        configs = {'linux/amd64': config('v1.12.3'), 'linux/arm64': config('v1.12.3')}
        with mock.patch.object(subprocess, 'run') as inspect:
            inspect.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(configs))
            self.assertEqual(release.registry_stable_version(ref), (1, 12, 3))
            configs['linux/arm64'] = config('v1.2.3')
            inspect.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(configs))
            with self.assertRaisesRegex(ValueError, 'inconsistent platform'):
                release.registry_stable_version(ref)
            del configs['linux/arm64']
            inspect.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(configs))
            with self.assertRaisesRegex(ValueError, 'incomplete platform'):
                release.registry_stable_version(ref)
            inspect.return_value = subprocess.CompletedProcess([], 1, stderr=f'ERROR: {ref}: not found\n')
            self.assertEqual(release.registry_stable_version(ref), ())
            inspect.return_value = subprocess.CompletedProcess([], 1, stderr='ERROR: denied')
            with self.assertRaisesRegex(ValueError, 'denied'):
                release.registry_stable_version(ref)

    def test_layer_mutation_is_rejected_even_with_repacked_archive(self):
        self.archive(corrupt=True)
        with self.assertRaisesRegex(ValueError, 'layer'):
            release.archive_identity(self.root / 'app.tar', release.local_ref('app', 'amd64'), 'amd64', 'v1.2.3')

    def test_archive_payload_mutation_refused_before_load(self):
        self.bundle()
        with (self.root / 'app.tar').open('ab') as stream:
            stream.write(b'unverified trailing bytes')
        with self.assertRaisesRegex(ValueError, 'archive'):
            self.verify()

    def test_receipt_tampering_is_rejected(self):
        bundle = self.bundle()
        bundle['images']['app']['identity']['configDigest'] = 'sha256:' + 'c' * 64
        release.write_bundle(self.root, bundle)
        with self.assertRaisesRegex(ValueError, 'identity'):
            self.verify()

    def test_wrong_version_arch_commit_run_and_unsealed_refused(self):
        bundle = self.bundle()
        for value in ({'version': 'v1.2.4'}, {'arch': 'arm64'}, {'commit': 'd' * 40}):
            with self.subTest(value=value), self.assertRaises(ValueError):
                self.verify(**value)
        with self.assertRaises(ValueError):
            release.verify_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '99', '1')
        with self.assertRaises(ValueError):
            release.verify_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '42', '2')
        for invalid in (False, 1, 'true'):
            bundle['sealed'] = invalid
            release.write_bundle(self.root, bundle)
            with self.subTest(sealed=invalid), self.assertRaisesRegex(ValueError, 'sealed'):
                self.verify()

    def test_archive_config_wrong_arch_version_or_tag_refused(self):
        self.archive()
        for arch, version, ref in [('arm64', 'v1.2.3', release.local_ref('app', 'amd64')),
                                   ('amd64', 'v1.2.4', release.local_ref('app', 'amd64')),
                                   ('amd64', 'v1.2.3', 'unrelated:tag')]:
            with self.subTest(arch=arch, version=version, ref=ref), self.assertRaises(ValueError):
                release.archive_identity(self.root / 'app.tar', ref, arch, version)

    def test_image_retag_or_mutation_after_test_refused_by_seal(self):
        bundle = self.bundle()
        bundle['sealed'] = False
        release.write_bundle(self.root, bundle)
        changed = {'Id': 'sha256:' + 'e' * 64, 'Architecture': 'amd64', 'Os': 'linux',
                   'RootFS': {'Layers': bundle['images']['app']['identity']['diffIDs']},
                   'Config': {'Labels': {'org.opencontainers.image.version': 'v1.2.3'}}}
        with mock.patch.object(release, 'inspect_image', return_value=changed):
            with self.assertRaisesRegex(ValueError, 'tested image'):
                release.seal_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')

    def seal_config_fixture(self, runtime_config=None, alias_changes_during_export=False):
        bundle = self.bundle()
        bundle['sealed'] = False
        release.write_bundle(self.root, bundle)
        exported = []
        commands = []

        def inspect(ref):
            name = next(name for name in release.IMAGES if name in ref)
            image_id = 'c' if alias_changes_during_export and exported and ref == release.check_alias(name) else 'b'
            return {'Id': 'sha256:' + image_id * 64, 'Architecture': 'amd64', 'Os': 'linux',
                    'RootFS': {'Layers': bundle['images'][name]['identity']['diffIDs']},
                    'Config': {'Labels': {'org.opencontainers.image.version': 'v1.2.3'}, **(runtime_config or {})}}

        def execute(command):
            commands.append(command)
            if command[:3] == ['docker', 'image', 'save']:
                name = release.IMAGES[len(exported)]
                exported.append(name)
                output = Path(command[command.index('--output') + 1])
                self.archive(name, destination=output, ref=command[-1], runtime_config=runtime_config)

        with mock.patch.object(release, 'inspect_image', side_effect=inspect), mock.patch.object(release, 'execute', side_effect=execute):
            if runtime_config or alias_changes_during_export:
                with self.assertRaisesRegex(ValueError, 'config|identity'):
                    release.seal_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
                self.assertFalse(json.loads((self.root / 'bundle.json').read_text())['sealed'])
            else:
                release.seal_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
                self.assertTrue(json.loads((self.root / 'bundle.json').read_text())['sealed'])
                self.assertEqual(exported, list(release.IMAGES))
                # Containerd image ID is intentionally distinct from the config hash.
                self.assertNotEqual(bundle['images']['app']['testedImageID'], bundle['images']['app']['identity']['configDigest'])
        self.assertEqual(sum(c[:3] == ['docker', 'image', 'rm'] for c in commands), len(exported))
        self.assertFalse(list(self.root.glob('.seal-*')))

    def test_seal_rejects_changed_runtime_config_with_same_rootfs_version_and_recorded_id(self):
        for changed in ({'Cmd': ['unexpected']}, {'Entrypoint': ['/unexpected']},
                        {'User': '0'}, {'Env': ['MODE=unexpected']}):
            with self.subTest(changed=changed):
                self.seal_config_fixture(changed)

    def test_seal_accepts_exact_exported_config_without_equating_engine_id_to_config_digest(self):
        self.seal_config_fixture()

    def test_seal_rechecks_test_alias_after_immutable_export(self):
        self.seal_config_fixture(alias_changes_during_export=True)

    def test_native_build_refuses_wrong_host_before_creating_archives(self):
        with mock.patch.object(release, 'capture', return_value='arm64'), mock.patch.object(release, 'execute') as execute:
            with self.assertRaisesRegex(ValueError, 'native'):
                release.build(self.root / 'output', 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
            execute.assert_not_called()
        self.assertFalse((self.root / 'output').exists())

    def test_seal_checks_the_alias_used_by_runtime_tests(self):
        bundle = self.bundle()
        bundle['sealed'] = False
        release.write_bundle(self.root, bundle)

        def inspect(ref):
            name = next(name for name in release.IMAGES if name in ref)
            image_id = 'c' if ref == release.check_alias(name) else 'b'
            return {'Id': 'sha256:' + image_id * 64, 'Architecture': 'amd64', 'Os': 'linux',
                    'RootFS': {'Layers': bundle['images'][name]['identity']['diffIDs']},
                    'Config': {'Labels': {'org.opencontainers.image.version': 'v1.2.3'}}}

        with mock.patch.object(release, 'inspect_image', side_effect=inspect):
            with self.assertRaisesRegex(ValueError, 'tested image'):
                release.seal_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
        self.assertFalse(json.loads((self.root / 'bundle.json').read_text())['sealed'])

    def test_migration_archive_is_required_in_release_receipt(self):
        bundle = self.bundle()
        self.assertIn('migrate', bundle['images'])
        del bundle['images']['migrate']
        release.write_bundle(self.root, bundle)
        with self.assertRaisesRegex(ValueError, 'images'):
            self.verify()

    def test_migration_runtime_alias_is_independent_of_storage(self):
        self.assertEqual(release.check_alias('migrate'), 'tag-files-migrate:local')

    def test_migration_alias_replacement_is_refused_by_seal(self):
        bundle = self.bundle()
        bundle['sealed'] = False
        release.write_bundle(self.root, bundle)

        def inspect(ref):
            name = next(name for name in release.IMAGES if name in ref)
            image_id = 'c' if ref == 'tag-files-migrate:local' else 'b'
            return {'Id': 'sha256:' + image_id * 64, 'Architecture': 'amd64', 'Os': 'linux',
                    'RootFS': {'Layers': bundle['images'][name]['identity']['diffIDs']},
                    'Config': {'Labels': {'org.opencontainers.image.version': 'v1.2.3'}}}

        def execute(command):
            if command[:3] == ['docker', 'image', 'save']:
                # All images before migrate export their unchanged full config.
                ref = command[-1]
                name = next(name for name in release.IMAGES if name not in exported)
                exported.append(name)
                self.archive(name, destination=Path(command[command.index('--output') + 1]), ref=ref)

        exported = []
        with mock.patch.object(release, 'inspect_image', side_effect=inspect), mock.patch.object(release, 'execute', side_effect=execute):
            with self.assertRaisesRegex(ValueError, 'tested image'):
                release.seal_bundle(self.root, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
        self.assertFalse(json.loads((self.root / 'bundle.json').read_text())['sealed'])

    def test_native_build_uses_loaded_app_identity_as_migration_base(self):
        self.native_build_fixture()

    def test_native_build_rejects_migration_image_from_different_base(self):
        self.native_build_fixture(wrong_base=True, error='application base')

    def test_native_build_refuses_app_replacement_during_migration_build(self):
        self.native_build_fixture(app_replaced=True, error='tested image')

    def test_native_build_refuses_container_builder_for_local_application_base(self):
        self.native_build_fixture(builder='docker-container', error='native Docker builder')

    def native_build_fixture(self, *, wrong_base=False, app_replaced=False, builder='docker', error=None):
        output = self.root / 'output'
        loaded = set()
        commands = []
        migration_started = False
        app_id = 'sha256:' + 'b' * 64

        def execute(command):
            nonlocal migration_started
            commands.append(command)
            if command[:3] == ['docker', 'buildx', 'build']:
                ref = command[command.index('-t') + 1]
                name = next(name for name in release.IMAGES if f'-{name}:' in ref)
                if name == 'migrate':
                    migration_started = True
                    self.assertIn('app', loaded, 'application must be loaded before migration build')
                    self.assertIn('APP_IMAGE=tag-files-verified-app:amd64', command)
                    self.assertIn('--builder', command)
                    self.assertEqual(command[command.index('--builder') + 1], 'default')
                    self.assertEqual(command[command.index('-f') + 1], 'tools/migrate/Dockerfile')
                self.archive(name, destination=output / f'{name}.tar', base_layer=(b'different application' if wrong_base else b'actual layer contents\0app') if name == 'migrate' else None)
            if command[:3] == ['docker', 'image', 'load']:
                loaded.add(Path(command[-1]).stem)

        def inspect(ref):
            name = next(name for name in release.IMAGES if f'-{name}:' in ref)
            self.assertIn(name, loaded)
            layers = ['sha256:' + hashlib.sha256(b'actual layer contents\0' + name.encode()).hexdigest()]
            if name == 'migrate':
                layers.insert(0, 'sha256:' + hashlib.sha256(b'actual layer contents\0app').hexdigest())
            current_id = 'sha256:' + 'c' * 64 if app_replaced and migration_started and name == 'app' else app_id
            return {'Id': current_id, 'Architecture': 'amd64', 'Os': 'linux',
                    'RootFS': {'Layers': layers},
                    'Config': {'Labels': {'org.opencontainers.image.version': 'v1.2.3'}}}

        with mock.patch.object(release, 'capture', side_effect=lambda command: f'Name: default\nDriver: {builder}\n\nNodes:\nName: default' if command[:3] == ['docker', 'buildx', 'inspect'] else 'amd64'), mock.patch.object(release, 'execute', side_effect=execute), mock.patch.object(release, 'inspect_image', side_effect=inspect):
            if error:
                with self.assertRaisesRegex(ValueError, error):
                    release.build(output, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
                self.assertFalse((output / 'bundle.json').exists())
                return
            release.build(output, 'v1.2.3', 'amd64', 'a' * 40, '42', '1')
        bundle = json.loads((output / 'bundle.json').read_text())
        self.assertEqual(set(bundle['images']), {'app', 'storage', 'migrate'})
        self.assertEqual(loaded, {'app', 'storage', 'migrate'})
        self.assertTrue(any(command[:3] == ['docker', 'image', 'tag'] and command[-1] == 'tag-files-migrate:local' for command in commands))

    def test_release_tags_and_prerelease_channel_exclusion(self):
        self.assertEqual(release.release_tags('v1.2.3', False), ['1.2.3', '1.2', 'latest'])
        self.assertEqual(release.release_tags('v1.2.3-rc.1', True), ['1.2.3-rc.1'])
        for version, prerelease in [('v1.2.3-rc.1', False), ('v1.2.3', True),
                                    ('development', False), ('v01.2.3', False),
                                    ('v1.2.3-01', True), ('v1.2.3+build', False),
                                    ('v1.2.3\nother', False)]:
            with self.subTest(version=version), self.assertRaises(ValueError):
                release.release_tags(version, prerelease)

    def test_release_tags_for_exact_commit(self):
        def git(*args):
            return subprocess.check_output(
                ['git', '-c', 'user.name=Test', '-c', 'user.email=test@example.org',
                 '-c', 'commit.gpgSign=false', '-c', 'tag.gpgSign=false', *args],
                cwd=self.root, text=True).strip()

        git('init', '-q')
        git('commit', '-q', '--allow-empty', '-m', 'Previous commit')
        git('tag', 'v1.2.2')
        git('commit', '-q', '--allow-empty', '-m', 'Commit to verify')
        commit = git('rev-parse', 'HEAD')
        for tag in ('snapshot', '1.2.3', 'v01.2.3', 'v1.2.3-01'):
            git('tag', tag)

        with mock.patch.object(release, 'ROOT', self.root):
            self.assertEqual(release.release_tags_at_commit(commit), set())
            self.assertEqual(release.release_tags_at_commit(git('rev-parse', 'HEAD^')), {'v1.2.2'})
            git('tag', 'v1.2.3-rc.1')
            git('tag', '-a', 'v1.2.3', '-m', 'Stable release')
            self.assertEqual(release.release_tags_at_commit(commit), {'v1.2.3', 'v1.2.3-rc.1'})

    def test_find_publish_run_on_any_matching_tag(self):
        commit = 'a' * 40
        tags = {'v1.2.2', 'v1.2.3'}
        unrelated = {'head_branch': 'v1.2.1', 'status': 'completed', 'conclusion': 'success',
                     'html_url': 'https://github.com/Owner/Repo/actions/runs/1'}
        failed = dict(unrelated, head_branch='v1.2.2', conclusion='failure')
        seen = '\n'.join(map(json.dumps, [unrelated, failed]))
        for status, conclusion in [('queued', None), ('completed', 'success')]:
            match = dict(unrelated, head_branch='v1.2.3', status=status, conclusion=conclusion,
                         html_url='https://github.com/Owner/Repo/actions/runs/2')
            with self.subTest(status=status), mock.patch.object(release, 'release_tags_at_commit', return_value=tags), \
                    mock.patch.object(subprocess, 'check_output', side_effect=[seen, seen + '\n' + json.dumps(match)]) as api, \
                    mock.patch.object(release.time, 'sleep') as sleep:
                self.assertEqual(release.find_publish_run('Owner/Repo', commit), match['html_url'])
                self.assertIn('repos/Owner/Repo/actions/workflows/publish.yml/runs', api.call_args.args[0])
                self.assertIn(f'head_sha={commit}', api.call_args.args[0])
                self.assertEqual(api.call_count, 2)
                sleep.assert_called_once()

    def test_no_publish_evidence_runs_build(self):
        commit = 'a' * 40
        with mock.patch.object(release, 'release_tags_at_commit') as tags, \
                mock.patch.object(subprocess, 'check_output', return_value='') as api, \
                mock.patch.object(release.time, 'sleep') as sleep:
            tags.return_value = set()
            self.assertEqual(release.find_publish_run('Owner/Repo', commit), '')
            api.assert_not_called()
            tags.return_value = {'v1.2.3'}
            self.assertEqual(release.find_publish_run('Owner/Repo', commit), '')
            self.assertEqual(api.call_count, 3)
            self.assertEqual(sleep.call_count, 2)
            self.assertGreater(api.call_args.kwargs['timeout'], 0)
            api.side_effect = subprocess.TimeoutExpired('gh', 10)
            with self.assertRaises(subprocess.TimeoutExpired):
                release.find_publish_run('Owner/Repo', commit)
            self.assertEqual(api.call_count, 4)

    def test_installer_assets_preserve_compose_settings_and_set_both_stable_images(self):
        assets = self.root / 'assets'
        release.installer_assets(assets, 'v1.2.3', 'Owner/Repo')
        installer = assets / 'setup.sh'
        text = installer.read_text()
        self.assertIn("SETUP_VERSION='v1.2.3'", text)
        self.assertIn("SETUP_REPOSITORY='owner/repo'", text)
        self.assertNotIn('@TAG_FILES_', text)
        subprocess.run(['sh', '-n', str(installer)], check=True)
        original = (release.ROOT / 'compose.yml').read_bytes().splitlines(keepends=True)
        published = (assets / 'compose.yml').read_bytes().splitlines(keepends=True)
        self.assertEqual(len(original), len(published))
        changes = [(old, new) for old, new in zip(original, published) if old != new]
        self.assertEqual(changes, [
            (b'    image: ${TAG_FILES_APP_IMAGE:?Set the versioned application image}\n', b'    image: ghcr.io/owner/repo-app:stable\n'),
            (b'    image: ${TAG_FILES_STORAGE_IMAGE:?Set the versioned storage image}\n', b'    image: ghcr.io/owner/repo-storage:stable\n')])
        self.assertEqual(list(assets.glob('*.yml')), [assets / 'compose.yml'])
        migration = assets / 'migrate.sh'
        self.assertIn("MIGRATE_VERSION='v1.2.3'", migration.read_text())
        self.assertIn("MIGRATE_REPOSITORY='owner/repo'", migration.read_text())
        self.assertNotIn('@TAG_FILES_', migration.read_text())
        subprocess.run(['sh', '-n', str(migration)], check=True)
        self.assertEqual((assets / 'migration.env').read_bytes(), (release.ROOT / 'scripts/migration.env').read_bytes())
        checksums = dict(line.split('  ', 1)[::-1] for line in (assets / 'SHA256SUMS').read_text().splitlines())
        self.assertEqual(set(checksums), {'setup.sh', 'compose.yml', 'migrate.sh', 'migration.env'})
        for filename, expected in checksums.items():
            self.assertEqual(hashlib.sha256((assets / filename).read_bytes()).hexdigest(), expected)

    def test_installer_assets_reject_invalid_inputs_before_writing(self):
        assets = self.root / 'assets'
        for version, repository in [('v1.2.3-rc.1', 'Owner/Repo'),
                                    ('v01.2.3', 'Owner/Repo'),
                                    ('v1.2.3', "owner/repo';touch injected"),
                                    ('v1.2.3', 'owner/repo/extra')]:
            with self.subTest(version=version, repository=repository), self.assertRaises(ValueError):
                release.installer_assets(assets, version, repository)
            self.assertFalse(assets.exists())

    def test_installer_assets_never_overwrite_existing_output(self):
        assets = self.root / 'assets'
        assets.mkdir()
        marker = assets / 'keep'
        marker.write_text('existing release output')
        with self.assertRaises(FileExistsError):
            release.installer_assets(assets, 'v1.2.3', 'Owner/Repo')
        self.assertEqual(marker.read_text(), 'existing release output')


if __name__ == '__main__':
    unittest.main()
