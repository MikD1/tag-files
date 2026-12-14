import argparse
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import threading
import select
import subprocess
import sys
import unittest
from unittest.mock import patch

spec=importlib.util.spec_from_file_location("tag_files_deployment",Path(__file__).with_name("deployment.py"))
deployment=importlib.util.module_from_spec(spec)
spec.loader.exec_module(deployment)

APP="sha256:"+"1"*64
STORE="sha256:"+"2"*64
NEXT="sha256:"+"3"*64
NEXT2="sha256:"+"5"*64

class Docker:
    def __init__(self):self.running=False;self.fail_pull=False;self.fail_app=False;self.fail_config=False;self.pulled=[];self.stopped=[];self.host_arch="aarch64";self.image_architectures={}
    def __call__(self,*args):
        if args[0]=="pull":
            if self.fail_pull:raise ValueError("injected unavailable image")
            self.pulled.append(args[1]);return ""
        if args[:2]==("image","inspect"):
            image={"app:v1.0.0":APP,"storage:v1.0.0":STORE,"app:v1.1.0":NEXT,"storage:v1.1.0":STORE,"app:v1.2.0":NEXT2,"storage:v1.2.0":STORE}.get(args[-1],args[-1])
            return json.dumps([{"Id":image,"RepoDigests":[],"Os":"linux","Architecture":self.image_architectures.get(args[-1],"arm64")}])
        if args[0]=="info":
            if args[-1]=="{{json .}}":return json.dumps({"OSType":"linux","Architecture":self.host_arch})
            return "/var/lib/docker"
        if args[0]=="ps":return "existing" if self.running else ""
        if args[:2]==("volume","ls"):return ""
        if args[0]=="compose":
            if "config" in args:
                if "--format" in args:
                    root = Path(args[args.index("--project-directory") + 1])
                    return json.dumps({"services": {
                        role: {"volumes": [{"type": "bind", "source": str(root / "data" / directory), "target": "/data"}]}
                        for role, directory in (("app", "metadata"), ("storage", "media"))
                    }})
                if self.fail_config:raise ValueError("injected invalid candidate Compose")
                return ""
            if "stop" in args:self.running=False;self.stopped.append(args[-1]);return ""
            if "up" in args:
                if args[-1]=="app" and self.fail_app:raise ValueError("injected incompatible application image")
                self.running=True;return ""
            if "exec" in args:return ""
        raise AssertionError(args)

class InstallUpdateTests(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory();self.addCleanup(self.tmp.cleanup);self.root=Path(self.tmp.name);self.docker=Docker();self.patch=patch.object(deployment,"docker",self.docker,create=True);self.patch.start();self.addCleanup(self.patch.stop)
    def args(self,**kw):
        base=dict(directory=str(self.root/"deployment"),version="v1.0.0",app_image="app:v1.0.0",storage_image="storage:v1.0.0",no_pull=True,project="fixture",port=4200,start=False)
        base.update(kw);return argparse.Namespace(**base)
    def prepare(self, *, initialized=True):
        args = self.args()
        deployment.install(args)
        root = Path(args.directory)
        if initialized:
            (root / "data/metadata/library.sqlite").write_bytes(b"fixture")
            (root / "data/media/.tag-files-storage.json").write_bytes(b"{}")
        return root
    def test_install_prepares_private_distinct_secrets_and_exact_images_without_start(self):
        root=self.prepare(initialized=False);env=(root/".env").read_text();self.assertIn("TAG_FILES_APP_IMAGE="+APP,env);self.assertIn("TAG_FILES_STORAGE_IMAGE="+STORE,env);self.assertFalse(self.docker.running);self.assertEqual(root.stat().st_mode&0o777,0o700);a=(root/"secrets/s3_access_key").read_bytes();s=(root/"secrets/s3_secret_key").read_bytes();self.assertNotEqual(a,s);self.assertGreaterEqual(len(a.strip()),20);self.assertGreaterEqual(len(s.strip()),20);self.assertEqual((root/"secrets/s3_access_key").stat().st_mode&0o777,0o444);self.assertNotIn(a.decode().strip(),(root/"installation.json").read_text())

    def test_install_creates_private_host_data_and_persists_runtime_owner(self):
        root = self.prepare(initialized=False)
        env = deployment.load_env(root / '.env')
        self.assertEqual(env.get('TAG_FILES_UID'), str(os.getuid()))
        self.assertEqual(env.get('TAG_FILES_GID'), str(os.getgid()))
        for name in ('data', 'data/metadata', 'data/media', 'scratch'):
            with self.subTest(name=name):
                info = (root / name).stat()
                self.assertEqual(info.st_mode & 0o777, 0o700)
                self.assertEqual((info.st_uid, info.st_gid), (os.getuid(), os.getgid()))
                if name != 'data':
                    self.assertEqual(list((root / name).iterdir()), [])

    def test_update_requires_both_data_mounts_before_stopping_services(self):
        root = self.prepare(initialized=False)
        database = root / "data/metadata/library.sqlite"
        marker = root / "data/media/.tag-files-storage.json"
        self.docker.running = True
        args = self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0")
        for existing in (None, database, marker):
            with self.subTest(existing=existing):
                if existing:
                    existing.write_bytes(b"fixture")
                with self.assertRaises(FileNotFoundError):
                    deployment.update(args)
                if existing:
                    existing.unlink()
        database.touch()
        marker.write_bytes(b"{}")
        with self.assertRaisesRegex(ValueError, "nonempty regular file"):
            deployment.update(args)
        self.assertTrue(self.docker.running)
        self.assertEqual(self.docker.stopped, [])
        self.assertFalse((root / "updates").exists())
        database.write_bytes(b"fixture")
        self.assertEqual(deployment.update(args)["state"], "running")

    def test_data_check_uses_configured_bind_path_and_existing_named_volume(self):
        root = self.prepare(initialized=False)
        metadata = self.root / "other metadata"
        metadata.mkdir()
        (metadata / "library.sqlite").write_bytes(b"fixture")
        config = {
            "services": {
                "app": {"volumes": [{"type": "bind", "source": str(metadata), "target": "/data"}]},
                "storage": {"volumes": [{"type": "volume", "source": "media", "target": "/data"}]},
            },
            "volumes": {"media": {"name": "fixture_media"}},
        }
        with patch.object(deployment, "compose", return_value=json.dumps(config)), patch.object(deployment, "docker") as docker:
            docker.side_effect = ValueError("missing volume")
            with self.assertRaisesRegex(ValueError, "missing volume"):
                deployment.require_library(root, {"storage": {"Id": STORE}})
            docker.assert_called_once_with("volume", "inspect", "fixture_media")
            docker.side_effect = None
            deployment.require_library(root, {"storage": {"Id": STORE}})
            probe = docker.call_args.args
            self.assertIn("type=volume,source=fixture_media,target=/data,readonly,volume-nocopy", probe)
            self.assertIn("/data/.tag-files-storage.json", probe)

    def test_update_retains_installed_mount_configuration_and_runtime_owner(self):
        root = self.prepare()
        original = (root / 'compose.yml').read_bytes() + b'\n# installation-specific mount configuration\n'
        (root / 'compose.yml').write_bytes(original)
        receipt = json.loads((root / 'installation.json').read_text())
        receipt['files'] = deployment.hashes(root)
        deployment.save_json(root / 'installation.json', receipt)
        deployment.update(self.args(version='v1.1.0', app_image='app:v1.1.0', storage_image='storage:v1.1.0'))
        self.assertEqual((root / 'compose.yml').read_bytes(), original)
        env = deployment.load_env(root / '.env')
        self.assertEqual(env.get('TAG_FILES_UID'), str(os.getuid()))
        self.assertEqual(env.get('TAG_FILES_GID'), str(os.getgid()))

    def test_env_rejects_incomplete_or_invalid_runtime_identity(self):
        root = self.prepare()
        original = (root / '.env').read_text()
        base = '\n'.join(line for line in original.splitlines() if not line.startswith(('TAG_FILES_UID=', 'TAG_FILES_GID='))) + '\n'
        for suffix in ('TAG_FILES_UID=501\n', 'TAG_FILES_UID=-1\nTAG_FILES_GID=20\n', 'TAG_FILES_UID=abc\nTAG_FILES_GID=20\n'):
            with self.subTest(suffix=suffix):
                (root / '.env').write_text(base + suffix)
                with self.assertRaises(ValueError):
                    deployment.load_env(root / '.env')
        (root / '.env').write_text(base)
        self.assertNotIn('TAG_FILES_UID', deployment.load_env(root / '.env'))
    def test_install_refuses_existing_data_and_mutable_remote_latest(self):
        args=self.args();root=Path(args.directory);root.mkdir();(root/"sentinel").write_text("keep");with_error=False
        with self.assertRaises(ValueError):deployment.install(args)
        self.assertEqual((root/"sentinel").read_text(),"keep")
        with self.assertRaises(ValueError):deployment.install(self.args(directory=str(self.root/"latest"),no_pull=False,app_image="app:latest"))
    def test_versioned_updater_refuses_to_bypass_compose_override(self):
        root = self.prepare()
        original = (root / ".env").read_bytes()
        for name in ("compose.yaml", "compose.override.yml", "compose.override.yaml",
                     "docker-compose.override.yml", "docker-compose.override.yaml"):
            with self.subTest(name=name):
                (root / name).write_text("services: {}\n")
                with self.assertRaisesRegex(ValueError, 'active Compose configuration'):
                    deployment.update(self.args(version="v1.1.0"))
                self.assertEqual(self.docker.stopped, [])
                self.assertFalse((root / "updates").exists())
                self.assertEqual((root / ".env").read_bytes(), original)
                (root / name).unlink()

    def test_pinned_updater_requires_both_image_settings_to_use_env_even_when_receipt_matches(self):
        root = self.prepare()
        original_compose = (root / 'compose.yml').read_text()
        original_env = (root / '.env').read_bytes()
        for roles in (('storage',), ('app', 'storage')):
            with self.subTest(roles=roles):
                config = original_compose
                for role in roles:
                    old_line = next(line for line in config.splitlines() if 'image: ' in line and f'TAG_FILES_{role.upper()}_IMAGE' in line)
                    config = config.replace(old_line, f'    image: ghcr.io/example/library-{role}:stable')
                (root / 'compose.yml').write_text(config)
                receipt = json.loads((root / 'installation.json').read_text())
                receipt['files'] = deployment.hashes(root)
                deployment.save_json(root / 'installation.json', receipt)
                with self.assertRaisesRegex(ValueError, 'docker compose pull'):
                    deployment.update(self.args(version='v1.1.0'))
                self.assertEqual(self.docker.stopped, [])
                self.assertFalse((root / 'updates').exists())
                self.assertEqual((root / '.env').read_bytes(), original_env)

    def test_unavailable_update_image_never_stops_current_services(self):
        root=self.prepare();original=(root/".env").read_bytes();self.docker.running=True;self.docker.fail_pull=True
        with self.assertRaises(ValueError):deployment.update(self.args(version="v1.1.0",app_image="app:v1.1.0",storage_image="storage:v1.1.0",no_pull=False))
        self.assertTrue(self.docker.running);self.assertEqual(self.docker.stopped,[]);self.assertEqual((root/".env").read_bytes(),original)

    def test_update_rejects_foreign_platform_for_every_image_before_stopping(self):
        root = self.prepare()
        original = {name: (root / name).read_bytes() for name in (".env", "compose.yml", "installation.json")}
        cases = ({"app:v1.1.0": "amd64", "storage:v1.1.0": "amd64"},
                 {"storage:v1.1.0": "amd64"}, {"app:v1.1.0": "amd64"})
        for architectures in cases:
            with self.subTest(architectures=architectures):
                self.docker.image_architectures = architectures
                self.docker.running = True
                with self.assertRaisesRegex(ValueError, "native Docker platform"):
                    deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
                self.assertTrue(self.docker.running)
                self.assertEqual(self.docker.stopped, [])
                self.assertFalse((root / "updates").exists())
                self.assertEqual({name: (root / name).read_bytes() for name in original}, original)

    def test_install_requires_native_platform_even_for_preloaded_images(self):
        for host_arch, image_arch, accepted in (("aarch64", "amd64", False),
                                                ("x86_64", "amd64", True),
                                                ("arm64", "arm64", True),
                                                ("unknown", "arm64", False)):
            with self.subTest(host_arch=host_arch, image_arch=image_arch):
                self.docker.host_arch = host_arch
                self.docker.image_architectures = {"app:v1.0.0": image_arch, "storage:v1.0.0": image_arch}
                args = self.args(directory=str(self.root / (host_arch + "-" + image_arch)))
                if accepted:
                    deployment.install(args)
                    self.assertEqual(json.loads((Path(args.directory) / "installation.json").read_text())["images"]["app"]["Architecture"], image_arch)
                else:
                    with self.assertRaisesRegex(ValueError, "native Docker platform"):
                        deployment.install(args)
                    self.assertFalse(Path(args.directory).exists())
        self.assertEqual(self.docker.stopped, [])
    def test_invalid_candidate_configuration_retains_failure_receipt_without_stopping(self):
        root=self.prepare();self.docker.running=True;self.docker.fail_config=True
        with self.assertRaises(ValueError):deployment.update(self.args(version="v1.1.0",app_image="app:v1.1.0",storage_image="storage:v1.1.0"))
        self.assertTrue(self.docker.running);self.assertEqual(self.docker.stopped,[])
        self.assertEqual(json.loads(next(root.glob("updates/*/operation.json")).read_text())["state"],"failed")

    def test_update_records_configuration_failure_after_stopping_services(self):
        root = self.prepare()
        original = (root / ".env").read_bytes()
        self.docker.running = True
        write = deployment.atomic_write

        def fail_env(path, data):
            if path == root / ".env":
                raise OSError("injected write failure")
            write(path, data)

        with patch.object(deployment, "atomic_write", fail_env):
            with self.assertRaisesRegex(OSError, "injected write failure"):
                deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        self.assertEqual((root / ".env").read_bytes(), original)
        self.assertFalse(self.docker.running)
        self.assertEqual(self.docker.stopped, ["app", "storage"])
        receipt = json.loads(next(root.glob("updates/*/operation.json")).read_text())
        self.assertEqual(receipt["state"], "failed")
        self.assertEqual(receipt["phase"], "updating-configuration")

    def test_failed_new_runtime_keeps_evidence_and_never_restarts_old_images(self):
        root = self.prepare()
        self.docker.running = True
        self.docker.fail_app = True
        with self.assertRaises(ValueError):
            deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        self.assertIn(NEXT, (root / ".env").read_text())
        self.assertFalse(self.docker.running)
        receipt = next(root.glob("updates/*/operation.json"))
        self.assertEqual(json.loads(receipt.read_text())["state"], "failed")
        self.assertIn(APP, (receipt.parent / "before/.env").read_text())
        self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.0.0")

    def test_successful_update_keeps_secrets_and_refuses_version_downgrade(self):
        root = self.prepare()
        secret = (root / "secrets/s3_secret_key").read_bytes()
        self.docker.running = True
        updated = deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0",
                                              storage_image="storage:v1.1.0", no_pull=False))
        self.assertCountEqual(self.docker.pulled, ["app:v1.1.0", "storage:v1.1.0"])
        self.assertEqual(self.docker.stopped, ["app", "storage"])
        self.assertTrue(self.docker.running)
        self.assertEqual((root / "secrets/s3_secret_key").read_bytes(), secret)
        self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.1.0")
        self.assertEqual(json.loads(Path(updated["receipt"]).read_text())["state"], "complete")
        with self.assertRaises(ValueError):
            deployment.update(self.args(version="v1.0.0"))

    def test_replaced_lock_parent_cannot_redirect_update_to_an_unlocked_deployment(self):
        import shutil
        parent = self.root / "lock-parent"
        root = parent / "deployment"
        deployment.install(self.args(directory=str(root)))
        outside = self.root / "outside-parent"
        outside.mkdir(mode=0o700)
        shutil.copytree(root, outside / "deployment")
        original_env = (outside / "deployment/.env").read_bytes()
        acquire = deployment.fcntl.flock

        def replace_parent(fd, operation):
            acquire(fd, operation)
            parent.rename(self.root / "held-parent")
            parent.symlink_to(outside, target_is_directory=True)

        with patch.object(deployment.fcntl, "flock", replace_parent):
            with self.assertRaises((ValueError, OSError)):
                deployment.update(self.args(directory=str(root), version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        self.assertEqual((outside / "deployment/.env").read_bytes(), original_env)
        self.assertFalse((outside / "deployment/updates").exists())
        self.assertEqual(self.docker.stopped, [])

    def test_busy_update_does_not_read_installed_version_or_state(self):
        root = self.prepare()
        original = (root / "installation.json").read_bytes()
        with deployment.deployment_lock(root):
            (root / "installation.json").write_bytes(b"unfinished metadata")
            try:
                with self.assertRaisesRegex(ValueError, "another install/update"):
                    deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
            finally:
                (root / "installation.json").write_bytes(original)
        self.assertEqual(self.docker.stopped, [])
        self.assertFalse((root / "updates").exists())

    def test_unusual_deployment_lock_entries_are_refused_without_side_effects(self):
        for kind in ("hardlink", "fifo", "directory", "public"):
            with self.subTest(kind=kind):
                root = self.root / kind
                deployment.install(self.args(directory=str(root)))
                lock = root.parent / ("." + root.name + ".install-update.lock")
                lock.unlink()
                outside = self.root / (kind + "-unrelated")
                if kind == "hardlink":
                    outside.write_bytes(b"keep private host data")
                    outside.chmod(0o600)
                    os.link(outside, lock)
                elif kind == "fifo":
                    os.mkfifo(lock, 0o600)
                elif kind == "directory":
                    lock.mkdir(mode=0o700)
                else:
                    lock.touch(mode=0o600)
                    lock.chmod(0o666)
                with self.assertRaises((ValueError, OSError)):
                    deployment.update(self.args(directory=str(root), version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
                if kind == "hardlink":
                    self.assertEqual(outside.read_bytes(), b"keep private host data")
                self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.0.0")
                self.assertFalse((root / "updates").exists())
        self.assertEqual(self.docker.stopped, [])

    def test_killed_lock_owner_releases_kernel_lock_but_retains_incomplete_update_fence(self):
        root = self.prepare()
        child_code = """
import importlib.util
from pathlib import Path
import signal
import sys
spec = importlib.util.spec_from_file_location('deployment_child', sys.argv[1])
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)
root = Path(sys.argv[2])
with module.deployment_lock(root):
    operation = root / 'updates' / 'interrupted-operation'
    operation.mkdir(parents=True, mode=0o700)
    module.save_json(operation / 'operation.json', {'state': 'prepared', 'phase': 'starting-new-images'})
    print('locked', flush=True)
    signal.pause()
"""
        child = subprocess.Popen([sys.executable, "-c", child_code, str(deployment.REPO / "scripts/deployment.py"), str(root)],
                                 stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            self.assertTrue(select.select([child.stdout], [], [], 5)[0], "child did not acquire ownership")
            self.assertEqual(child.stdout.readline(), "locked\n")
            with self.assertRaisesRegex(ValueError, "another install/update"):
                deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        finally:
            if child.poll() is None:
                child.kill()
            child.communicate(timeout=5)
        with self.assertRaisesRegex(ValueError, "incomplete earlier update"):
            deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.0.0")
        self.assertEqual(self.docker.stopped, [])

    def test_interrupted_first_start_is_not_treated_as_an_unstarted_installation(self):
        args = self.args(start=True)
        with patch.object(deployment, "start_services", side_effect=KeyboardInterrupt("interrupted while Docker starts")):
            with self.assertRaises(KeyboardInterrupt):
                deployment.install(args)
        root = Path(args.directory)
        self.assertEqual(json.loads((root / "installation.json").read_text())["state"], "starting")
        with self.assertRaisesRegex(ValueError, "unsupported or failed installation"):
            deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        self.assertEqual(self.docker.stopped, [])

    def test_symlink_deployment_lock_is_refused_without_touching_its_target(self):
        root = self.prepare()
        lock = root.parent / ("." + root.name + ".install-update.lock")
        if lock.exists():
            lock.unlink()
        outside = self.root / "not-a-lock"
        outside.write_bytes(b"retain unrelated host file")
        lock.symlink_to(outside)
        with self.assertRaises((ValueError, OSError)):
            deployment.update(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
        self.assertEqual(outside.read_bytes(), b"retain unrelated host file")
        self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.0.0")
        self.assertFalse((root / "updates").exists())
        self.assertEqual(self.docker.stopped, [])

    def test_overlapping_install_cannot_replace_the_active_installers_directory(self):
        first_at_images = threading.Event()
        resume_first = threading.Event()
        first_errors = []
        resolve_image = deployment.image

        def paused_image(ref, no_pull):
            if threading.current_thread().name == "first-installer" and ref == "app:v1.0.0":
                first_at_images.set()
                if not resume_first.wait(5):
                    raise AssertionError("overlap test did not release first installer")
            return resolve_image(ref, no_pull)

        def first_install():
            try:
                deployment.install(self.args())
            except BaseException as error:
                first_errors.append(error)

        with patch.object(deployment, "image", paused_image):
            thread = threading.Thread(target=first_install, name="first-installer")
            thread.start()
            try:
                self.assertTrue(first_at_images.wait(5))
                with self.assertRaises(ValueError):
                    deployment.install(self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0"))
            finally:
                resume_first.set()
                thread.join(5)
        self.assertFalse(thread.is_alive())
        self.assertEqual(first_errors, [])
        root = Path(self.args().directory)
        self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.0.0")

    def test_overlapping_updates_cannot_restart_older_images_after_newer_completion(self):
        root = self.prepare()
        older_at_images = threading.Event()
        resume_older = threading.Event()
        older_errors = []
        resolve_image = deployment.image

        def paused_image(ref, no_pull):
            if threading.current_thread().name == "older-updater" and ref == "app:v1.1.0":
                older_at_images.set()
                if not resume_older.wait(5):
                    raise AssertionError("overlap test did not release the older updater")
            return resolve_image(ref, no_pull)

        older = self.args(version="v1.1.0", app_image="app:v1.1.0", storage_image="storage:v1.1.0")
        newer = self.args(version="v1.2.0", app_image="app:v1.2.0", storage_image="storage:v1.2.0")

        def run_older():
            try:
                deployment.update(older)
            except BaseException as error:
                older_errors.append(error)

        with patch.object(deployment, "image", paused_image):
            thread = threading.Thread(target=run_older, name="older-updater")
            thread.start()
            try:
                self.assertTrue(older_at_images.wait(5), "older update never reached image resolution")
                try:
                    deployment.update(newer)
                    newer_was_blocked = False
                except ValueError:
                    newer_was_blocked = True
            finally:
                resume_older.set()
                thread.join(5)
            self.assertFalse(thread.is_alive(), "older update did not finish")
            self.assertEqual(older_errors, [])
            if newer_was_blocked:
                deployment.update(newer)
            self.assertEqual(json.loads((root / "installation.json").read_text())["version"], "v1.2.0")
            self.assertIn(NEXT2, (root / ".env").read_text())
            with self.assertRaises(ValueError):
                deployment.update(older)

        receipts = [json.loads(p.read_text()) for p in root.glob("updates/*/operation.json")]
        self.assertEqual({r["toVersion"]: r["fromVersion"] for r in receipts},
                         {"v1.1.0": "v1.0.0", "v1.2.0": "v1.1.0"})
        self.assertTrue(all(r["state"] == "complete" for r in receipts))


@unittest.skipUnless(os.environ.get("TAG_FILES_DEPLOYMENT_INTEGRATION")=="1","set TAG_FILES_DEPLOYMENT_INTEGRATION=1 for disposable real Docker install/update")
class RealDockerInstallUpdate(unittest.TestCase):
    def test_update_after_compose_down_preserves_tags_and_credentials(self):
        import socket
        import time
        import urllib.request
        import urllib.error
        import uuid
        root=Path(tempfile.mkdtemp(prefix="tag-files-install-drill-"))
        project="tag-files-install-"+uuid.uuid4().hex[:12]
        app=os.environ.get("TAG_FILES_APP_IMAGE","tag-files-app:local")
        storage=os.environ.get("TAG_FILES_STORAGE_IMAGE","tag-files-storage:local-check")
        sock=socket.socket();sock.bind(("127.0.0.1",0));port=sock.getsockname()[1];sock.close()
        path=root/"deployment"
        def invoke(script,args):
            r=subprocess.run([str(deployment.REPO/"scripts"/script),*args],capture_output=True,text=True)
            self.assertEqual(r.returncode,0,r.stderr)
            return json.loads(r.stdout)
        def request(method,route,data=None):
            body=None if data is None else json.dumps(data).encode()
            req=urllib.request.Request("http://127.0.0.1:"+str(port)+route,data=body,method=method,headers={"Content-Type":"application/json","Idempotency-Key":str(uuid.uuid4())})
            try:
                with urllib.request.urlopen(req,timeout=15) as response:return json.load(response)
            except urllib.error.HTTPError as error:
                with error:self.fail("API HTTP %d: %s"%(error.code,error.read().decode()))
        try:
            begin=time.monotonic()
            installed=invoke("install",["--directory",str(path),"--version","v0.1.0","--app-image",app,"--storage-image",storage,"--project",project,"--port",str(port),"--no-pull","--start"])
            self.assertEqual(installed["state"],"running")
            created=request("POST","/api/v1/tags",{"name":"persistent雪"})
            tag_id=created["resource"]["id"]
            secret=(path/"secrets/s3_secret_key").read_bytes()
            deployment.compose(path, "down")
            updated=invoke("update",["--directory",str(path),"--version","v0.2.0","--app-image",app,"--storage-image",storage,"--no-pull"])
            self.assertEqual(updated["state"],"running")
            tags=request("GET","/api/v1/tags")
            self.assertTrue(any(t["id"]==tag_id and t["name"]=="persistent雪" for t in tags))
            self.assertEqual((path/"secrets/s3_secret_key").read_bytes(),secret)
            self.assertEqual(json.loads(Path(updated["receipt"]).read_text())["state"], "complete")
            print("Docker update after Compose down preserved tag ID, Unicode name and credentials in %.3fs" % (time.monotonic() - begin))
        finally:
            # Only this random project's containers/volumes are selected.
            if (path/".env").is_file():
                subprocess.run(["docker","compose","--project-directory",str(path),"--env-file",str(path/".env"),"-f",str(path/"compose.yml"),"-p",project,"down","--volumes","--remove-orphans"],capture_output=True,text=True)
            import shutil
            shutil.rmtree(root)

if __name__=="__main__":unittest.main()
