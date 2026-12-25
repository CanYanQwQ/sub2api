import hashlib
import io
import json
from contextlib import redirect_stdout
from pathlib import Path
import subprocess
import tarfile
import tempfile
import threading
from types import SimpleNamespace
import unittest
import zipfile
from unittest.mock import Mock, patch

from build import Build, graph_budget, parallel_budget, redact_text
from common import relative_path, release_targets, runtime_inputs_digest, source_records, verify_source
from export_source import export
from image_archive import verify_saved_image
from verify_return import parse_checksums, verify, verify_runtime


class SourceIntegrityTests(unittest.TestCase):
    def test_rejects_unsafe_paths(self):
        for value in ('../secret', '/etc/passwd', r'..\secret', ''):
            with self.subTest(value=value), self.assertRaises(ValueError):
                relative_path(value)

    def test_detects_content_and_file_list_changes(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            version = root / 'backend/cmd/server/VERSION'
            version.parent.mkdir(parents=True)
            version.write_text('1.0.2\n')
            manifest = {'version': '1.0.2', 'sourceCommit': 'a' * 40, 'files': source_records(root)}
            verify_source(root, manifest)
            extra = root / '.env'
            extra.write_text('do-not-package')
            with self.assertRaises(ValueError):
                verify_source(root, manifest)
            extra.unlink()
            version.write_text('1.0.3\n')
            with self.assertRaises(ValueError):
                verify_source(root, manifest)

    def test_records_hashes_not_contents(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'fixture').write_text('synthetic')
            record = source_records(root)[0]
            self.assertEqual(record['sha256'], hashlib.sha256(b'synthetic').hexdigest())
            self.assertNotIn('synthetic', json.dumps(record))

    def test_runtime_input_digest_uses_case_sensitive_relative_posix_order(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            contents = {
                'fixtures/a.txt': b'lowercase fixture\n',
                'fixtures/Z.txt': b'uppercase fixture\n',
                'tools/reauth-runtime/Dockerfile': b'FROM scratch\nCOPY fixtures/ /runtime/\n',
            }
            for name, content in contents.items():
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(content)
            records = [{'path': name, 'sha256': hashlib.sha256(contents[name]).hexdigest()}
                       for name in ('fixtures/Z.txt', 'fixtures/a.txt', 'tools/reauth-runtime/Dockerfile')]
            encoded = json.dumps(records, sort_keys=True, separators=(',', ':')).encode()
            expected = hashlib.sha256(encoded).hexdigest()
            self.assertEqual(runtime_inputs_digest(root), expected)

    def test_source_export_preserves_git_blob_lf_with_autocrlf_enabled(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            repository = root / 'repository'
            repository.mkdir()

            def git(*args):
                return subprocess.check_output([
                    'git', '-C', str(repository), '-c', 'user.name=Handoff Fixture',
                    '-c', 'user.email=handoff@example.test', '-c', 'commit.gpgsign=false',
                    '-c', 'core.hooksPath=', *args], stderr=subprocess.PIPE)

            git('init', '--quiet')
            git('config', 'core.autocrlf', 'true')
            fixture = b'event: message\ndata: {"fixture":true}\n\n'
            contents = {
                'fixtures/fixture.sse': fixture,
                'tools/reauth-runtime/Dockerfile': b'FROM scratch\nCOPY fixtures/ /fixtures/\n',
                'backend/cmd/server/VERSION': b'1.0.2\n',
                'tools/release-handoff/README.md': b'# Build fixture\n',
                'tools/release-handoff/AI_PROMPT.md': b'# Agent fixture\n',
            }
            for name, content in contents.items():
                path = repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(content)
            git('add', '.')
            git('commit', '--quiet', '-m', 'Add LF export fixture')
            self.assertEqual(git('show', 'HEAD:fixtures/fixture.sse'), fixture)
            commit = git('rev-parse', 'HEAD').decode().strip()
            output = root / 'build-input'
            with redirect_stdout(io.StringIO()):
                export(SimpleNamespace(repository=repository, output=output, upstream_commit=commit))
            self.assertEqual((output / 'source/fixtures/fixture.sse').read_bytes(), fixture)
            manifest = json.loads((output / 'SOURCE_MANIFEST.json').read_text(encoding='utf-8'))
            record = next(item for item in manifest['files'] if item['path'] == 'fixtures/fixture.sse')
            self.assertEqual(record['sha256'], hashlib.sha256(fixture).hexdigest())
            with zipfile.ZipFile(root / 'build-input.zip') as archive:
                self.assertEqual(archive.read('build-input/source/fixtures/fixture.sse'), fixture)


def tar_bytes(entries):
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode='w') as archive:
        for name, content, mode, kind in entries:
            member = tarfile.TarInfo(name)
            member.mode = mode
            if kind == 'symlink':
                member.type = tarfile.SYMTYPE
                member.linkname = content.decode()
                archive.addfile(member)
            elif kind == 'directory':
                member.type = tarfile.DIRTYPE
                archive.addfile(member)
            else:
                member.size = len(content)
                archive.addfile(member, io.BytesIO(content))
    return output.getvalue()


class ImageArchiveTests(unittest.TestCase):
    binary = b'synthetic-release-binary'
    revision = 'a' * 40
    version = '1.0.2'
    tag = 'sub2api-handoff:test'

    def base_entries(self):
        return [('app', b'', 0o755, 'directory'),
                ('app/sub2api', self.binary, 0o755, 'file'),
                ('lib/apk/db/installed', b'P:iproute2\n\nP:libcap\n\nP:setpriv\n', 0o644, 'file')]

    def image(self, path, layers=None, labels=None, diff_ids=None, architecture='amd64'):
        layers = layers or [tar_bytes(self.base_entries())]
        config = {
            'os': 'linux', 'architecture': architecture,
            'config': {'Labels': labels or {
                'org.opencontainers.image.version': self.version,
                'org.opencontainers.image.revision': self.revision,
                'org.opencontainers.image.source': 'https://github.com/CanYanQwQ/sub2api',
            }},
            'rootfs': {'type': 'layers', 'diff_ids': diff_ids or ['sha256:' + hashlib.sha256(layer).hexdigest() for layer in layers]},
        }
        encoded = json.dumps(config, sort_keys=True).encode()
        config_name = hashlib.sha256(encoded).hexdigest() + '.json'
        layer_names = [f'layer-{index}/layer.tar' for index in range(len(layers))]
        manifest = json.dumps([{'Config': config_name, 'RepoTags': [self.tag], 'Layers': layer_names}]).encode()
        entries = [('manifest.json', manifest, 0o644, 'file'), (config_name, encoded, 0o644, 'file')]
        entries.extend((name, layer, 0o644, 'file') for name, layer in zip(layer_names, layers))
        path.write_bytes(tar_bytes(entries))

    def verify(self, path):
        return verify_saved_image(path, self.version, self.revision, 'amd64',
                                  hashlib.sha256(self.binary).hexdigest(), self.tag)

    def test_valid_image_matches_actual_binary(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'image.tar'
            self.image(path)
            result = self.verify(path)
            self.assertEqual(result['platform'], 'linux/amd64')
            self.assertEqual(result['nativeIPv6Packages'], ['iproute2', 'libcap', 'setpriv'])
            self.assertEqual(result['binarySha256'], hashlib.sha256(self.binary).hexdigest())
            with self.assertRaisesRegex(ValueError, 'differs'):
                verify_saved_image(path, self.version, self.revision, 'amd64', '0' * 64, self.tag)

    def test_rejects_labels_platform_and_layer_digest(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'image.tar'
            self.image(path, labels={'org.opencontainers.image.version': '1.0.1'})
            with self.assertRaisesRegex(ValueError, 'labels mismatch'):
                self.verify(path)
            self.image(path, architecture='arm64')
            with self.assertRaisesRegex(ValueError, 'platform mismatch'):
                self.verify(path)
            self.image(path, diff_ids=['sha256:' + '0' * 64])
            with self.assertRaisesRegex(ValueError, 'diff_id mismatch'):
                self.verify(path)

    def test_tracks_whiteouts_and_replacement(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'image.tar'
            base = tar_bytes(self.base_entries())
            removed = tar_bytes([('app/.wh.sub2api', b'', 0o644, 'file')])
            self.image(path, layers=[base, removed])
            with self.assertRaisesRegex(ValueError, 'differs'):
                self.verify(path)
            replaced = tar_bytes([('app/.wh..wh..opq', b'', 0o644, 'file'),
                                  ('app/sub2api', self.binary, 0o755, 'file')])
            self.image(path, layers=[base, replaced])
            self.verify(path)

    def test_rejects_parent_links_and_missing_native_dependencies(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'image.tar'
            self.image(path, layers=[tar_bytes([('app', b'/tmp', 0o777, 'symlink')])])
            with self.assertRaisesRegex(ValueError, 'non-directory parent'):
                self.verify(path)
            self.image(path, layers=[tar_bytes(self.base_entries()[:-1])])
            with self.assertRaisesRegex(ValueError, 'native IPv6 packages'):
                self.verify(path)

    def test_rejects_noncanonical_layer_paths(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'image.tar'
            override = tar_bytes([('app/./sub2api', b'wrong-program', 0o755, 'file')])
            self.image(path, layers=[tar_bytes(self.base_entries()), override])
            with self.assertRaisesRegex(ValueError, 'Noncanonical'):
                self.verify(path)

    def test_limits_expansion_and_member_count(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'image.tar'
            self.image(path)
            with patch('image_archive.MAX_LAYER_BYTES', 128), self.assertRaisesRegex(ValueError, 'expanded size limit'):
                self.verify(path)
            with patch('image_archive.MAX_IMAGE_MEMBERS', 2), self.assertRaisesRegex(ValueError, 'Too many'):
                self.verify(path)


class ReturnValidationTests(unittest.TestCase):
    def test_verifier_requires_the_callers_target_and_rejects_other_platforms(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            dockerfile = root / 'source/tools/reauth-runtime/Dockerfile'
            dockerfile.parent.mkdir(parents=True)
            dockerfile.write_text('ARG TOSUB2_COMMIT=' + 'b' * 40 + '\n')
            expected = {'version': '1.0.2', 'sourceCommit': 'a' * 40, 'upstreamCommit': 'b' * 40, 'files': []}
            source_manifest = root / 'SOURCE_MANIFEST.json'
            source_manifest.write_text(json.dumps(expected))
            returned = root / 'return.zip'
            base = {**expected, 'status': 'PASSED', 'artifacts': [], 'images': []}
            cases = [({**base, 'target': 'all'}, 'linux/amd64', 'target scope'),
                     ({**base, 'target': 'linux/amd64'}, 'all', 'target scope'),
                     ({**base, 'target': 'linux/amd64'}, 'linux/amd64', 'exact program'),
                     ({**base, 'target': 'linux/amd64', 'images': [{}], 'artifacts': [
                         {'goos': 'linux', 'goarch': 'arm64'},
                         {'goos': 'linux', 'goarch': 'arm64', 'component': 'reauth'}]},
                      'linux/amd64', 'target matrix')]
            for report, requested, message in cases:
                with self.subTest(requested=requested, message=message):
                    with zipfile.ZipFile(returned, 'w') as archive:
                        archive.writestr('manifest.json', json.dumps(report))
                    with patch('verify_return.subprocess.check_output', side_effect=AssertionError('No Go command is allowed')):
                        with self.assertRaisesRegex(ValueError, message):
                            verify(returned, source_manifest, requested)

    def test_checksum_parser_rejects_duplicates_unsafe_paths_and_invalid_digests(self):
        line = 'a' * 64 + '  artifacts/example.tar.gz\n'
        self.assertEqual(parse_checksums(line.encode()), {'artifacts/example.tar.gz': 'a' * 64})
        for content in (line + line, 'a' * 64 + '  ../secret\n', 'invalid  image.tar\n', 'a' * 64 + '  *image.tar\n'):
            with self.subTest(content=content), self.assertRaises(ValueError):
                parse_checksums(content.encode())

    def test_runtime_requires_architecture_and_portability_markers(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'runtime.tar.gz'
            commit = 'b' * 40
            entries = [('python', b'launcher', 0o755, 'file'), ('node', b'launcher', 0o755, 'file'),
                       ('worker.py', b'pass', 0o644, 'file'), ('portable-verified', b'', 0o644, 'file'),
                       ('ubuntu-verified', b'', 0o644, 'file'),
                       ('manifest.json', json.dumps({'architecture': 'x86_64', 'tosub2_commit': commit}).encode(), 0o644, 'file')]
            with tarfile.open(path, 'w:gz') as archive:
                for name, content, mode, _ in entries:
                    member = tarfile.TarInfo(name)
                    member.mode, member.size = mode, len(content)
                    archive.addfile(member, io.BytesIO(content))
            verify_runtime(path, 'amd64', commit)
            with self.assertRaisesRegex(ValueError, 'architecture or pinned source'):
                verify_runtime(path, 'arm64', commit)
            with tarfile.open(path, 'w:gz') as archive:
                for name, content, mode, _ in entries:
                    if name == 'portable-verified':
                        continue
                    member = tarfile.TarInfo(name)
                    member.mode, member.size = mode, len(content)
                    archive.addfile(member, io.BytesIO(content))
            with self.assertRaisesRegex(ValueError, 'Incomplete'):
                verify_runtime(path, 'amd64', commit)


class BuildSafetyTests(unittest.TestCase):
    def test_postgres_readiness_uses_tcp_loopback_not_bootstrap_socket(self):
        build = Build.__new__(Build)
        build.run_id = 'fixture'
        build.redactions, build.containers, build.env = [], [], {}
        build.run = Mock()
        build.capture = Mock(side_effect=['127.0.0.1:15432', '127.0.0.1:16379'])
        with patch('build.subprocess.run', return_value=Mock(returncode=0)) as readiness:
            build.test_services()
        readiness.assert_called_once()
        command = readiness.call_args.args[0]
        self.assertEqual(command[:4], ['docker', 'exec', 'sub2api-handoff-pg-fixture', 'pg_isready'])
        self.assertIn('-h', command)
        self.assertEqual(command[command.index('-h') + 1], '127.0.0.1')
        self.assertIs(readiness.call_args.kwargs['env'], build.env)
        self.assertEqual(build.migration_env['DATABASE_HOST'], '127.0.0.1')
        self.assertEqual(build.migration_env['DATABASE_SSLMODE'], 'disable')
        self.assertIn('SUB2API_TEST_POSTGRES_DSN', build.env)
        self.assertIn('RECHARGE_LEADERBOARD_TEST_POSTGRES_DSN', build.env)
        self.assertFalse(any(key.startswith('DATABASE_') or key == 'JWT_SECRET' for key in build.env))

    def test_native_migration_environment_does_not_reach_other_commands(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            build = Build.__new__(Build)
            build.run_dir = build.artifacts = root
            build.version = '1.0.2'
            build.binaries = {('linux', 'amd64'): root / 'sub2api'}
            build.migration_env = {'DATABASE_HOST': '127.0.0.1', 'DATABASE_SSLMODE': 'disable'}
            build.run = Mock()
            with tarfile.open(root / 'sub2api-reauth_1.0.2_linux_amd64.tar.gz', 'w:gz'):
                pass
            with patch('build.platform.machine', return_value='x86_64'):
                build.verify_native()
            modes = {
                'migrate-clean-database': 'apply',
                'migrate-clean-database-again': 'apply',
                'validate-clean-database': 'validate',
            }
            for call in build.run.call_args_list:
                name = call.args[0]
                env = call.kwargs.get('env', {})
                if name in modes:
                    self.assertEqual(env, {**build.migration_env, 'DATABASE_MIGRATION_MODE': modes[name]})
                else:
                    self.assertNotIn('DATABASE_HOST', env)
            self.assertNotIn('DATABASE_MIGRATION_MODE', build.migration_env)

    def test_redacts_url_credentials(self):
        for value in ('postgres://fixture:example-password@127.0.0.1:5432/db',
                      'https://example-user:example-password@example.test/path'):
            with self.subTest(value=value):
                result = redact_text(value)
                self.assertNotIn('example-password', result)
                self.assertNotIn('example-user', result)
                self.assertIn('[redacted]@', result)

    def test_redacts_named_secrets_and_bearer_authorization(self):
        for value, secret in (('password=example-password', 'example-password'),
                              ('"api_key": "example-api-token"', 'example-api-token'),
                              ('https://example.test/?access_token=example-access-token&ok=1', 'example-access-token'),
                              ('Authorization: Bearer example-bearer-token', 'example-bearer-token'),
                              ('request credential: Bearer example-bare-bearer-token', 'example-bare-bearer-token'),
                              ('Authorization=Basic ZXhhbXBsZTpwYXNzd29yZA==', 'ZXhhbXBsZTpwYXNzd29yZA==')):
            with self.subTest(value=value):
                result = redact_text(value)
                self.assertNotIn(secret, result)
                self.assertIn('[redacted]', result)

    def test_redacts_recognizable_token_shapes(self):
        for token in ('ghp_' + 'a' * 36, 'github_pat_' + 'b' * 40, 'sk-' + 'c' * 32):
            with self.subTest(token=token):
                self.assertEqual(redact_text('token output: ' + token), 'token output: [redacted]')

    def test_parallel_budget_uses_auto_and_honors_explicit_limit(self):
        self.assertEqual(Build.__init__.__defaults__, ('auto', 'all'))
        resources = (16, 48 * 1024 ** 3)
        self.assertEqual(parallel_budget(resources=resources), 5)
        self.assertEqual(parallel_budget('auto', resources), 5)
        self.assertEqual(parallel_budget(2, resources), 2)
        self.assertEqual(parallel_budget('2', resources), 2)
        self.assertEqual(parallel_budget(32, resources), 5)
        for requested in (None, 'invalid', 0, 33, 1.5, True):
            with self.subTest(requested=requested), self.assertRaises(ValueError):
                parallel_budget(requested, resources)

    def test_parallel_budget_respects_cpu_memory_and_minimum(self):
        self.assertEqual(parallel_budget('auto', (2, 48 * 1024 ** 3)), 2)
        self.assertEqual(parallel_budget('auto', (16, 4 * 1024 ** 3)), 2)
        self.assertEqual(parallel_budget('auto', (16, 1024 ** 3)), 1)
        self.assertEqual(parallel_budget('auto', (1, 0)), 1)

    def test_graph_budget_reserves_memory_for_concurrent_docker(self):
        memory = 48 * 1024 ** 3
        budget = graph_budget(5, (16, memory), (16, memory))
        self.assertEqual(budget['programJobs'], 5)
        self.assertEqual(budget['dockerJobs'], 4)
        self.assertGreater(budget['goHeapBytesPerBuild'], 4 * 1024 ** 3)
        self.assertLessEqual(budget['goCpusPerBuild'] * 5 + budget['dockerJobs'], 16)
        self.assertLessEqual(budget['goMemoryPoolBytes'] + budget['dockerReservedMemoryBytes'], memory)
        limited = graph_budget(5, (4, 8 * 1024 ** 3), (4, 8 * 1024 ** 3))
        self.assertLess(limited['programJobs'], 5)
        self.assertGreaterEqual(limited['dockerJobs'], 1)

    def test_graph_starts_runtimes_and_triggers_each_image_without_global_barrier(self):
        build = Build.__new__(Build)
        build.runtime_arches = ('amd64', 'arm64')
        build.go_slots = threading.BoundedSemaphore(5)
        build.docker_slots = threading.BoundedSemaphore(4)
        runtimes = {arch: threading.Event() for arch in ('amd64', 'arm64')}
        image_started = threading.Event()
        lock = threading.Lock()
        completed = set()
        images = []
        targets = [{'goos': goos, 'goarch': arch} for goos, arch in
                   [('linux', 'amd64'), ('linux', 'arm64'), ('darwin', 'amd64'),
                    ('darwin', 'arm64'), ('windows', 'amd64')]]

        def program(target):
            if target['goos'] == 'linux':
                for event in runtimes.values():
                    self.assertTrue(event.wait(5), 'Runtime tasks must start beside Go tasks')
            else:
                self.assertTrue(image_started.wait(5), 'Images must not wait for other platforms')
            with lock:
                completed.add((target['goos'], target['goarch']))

        def runtime(arch):
            runtimes[arch].set()

        def image(arch):
            with lock:
                self.assertIn(('linux', arch), completed)
                images.append((arch, len(completed) < 5))
            image_started.set()

        build.build_runtime = runtime
        build.build_image = image
        build.run_build_graph(targets, program)
        self.assertEqual(len(completed), 5)
        self.assertEqual({arch for arch, _ in images}, {'amd64', 'arm64'})
        self.assertTrue(any(before_others for _, before_others in images))

    def test_target_derivation_and_single_target_memory_budget(self):
        self.assertEqual(len(release_targets()), 5)
        self.assertEqual(release_targets('linux/amd64'), (('linux', 'amd64'),))
        with self.assertRaises(ValueError):
            release_targets('linux/arm64')
        budget = graph_budget(1, (8, 8 * 1024 ** 3), (8, 8 * 1024 ** 3), maximum_docker_jobs=2)
        self.assertEqual(budget['programJobs'], 1)
        self.assertEqual(budget['dockerJobs'], 1)
        self.assertEqual(budget['goPackagesPerBuild'], 2)
        self.assertGreater(budget['goCpusPerBuild'], 1)

    def test_single_target_does_not_serialize_the_test_packages(self):
        build = Build.__new__(Build)
        build.cpus, build.memory = 8, 8 * 1024 ** 3
        build.jobs, build.test_jobs = 1, 3
        build.worker_cpus, build.worker_heap, build.worker_packages = 7, 4 * 1024 ** 3, 2
        self.assertEqual(build.go_environment(package_tests=True)['GOFLAGS'], '-mod=readonly -p=3')
        self.assertEqual(build.go_environment()['GOFLAGS'], '-mod=readonly -p=2')

    def test_single_target_builds_only_its_runtime_and_dependent_image(self):
        build = Build.__new__(Build)
        build.runtime_arches = ('amd64',)
        build.go_slots = threading.BoundedSemaphore(1)
        build.docker_slots = threading.BoundedSemaphore(1)
        runtime_started = threading.Event()
        completed = []

        def program(target):
            self.assertTrue(runtime_started.wait(5))
            completed.append(('program', target['goarch']))

        def runtime(arch):
            completed.append(('runtime', arch))
            runtime_started.set()

        def image(arch):
            self.assertIn(('program', arch), completed)
            completed.append(('image', arch))

        build.build_runtime, build.build_image = runtime, image
        build.run_build_graph([{'goos': 'linux', 'goarch': 'amd64'}], program)
        self.assertEqual(set(completed), {('program', 'amd64'), ('runtime', 'amd64'), ('image', 'amd64')})


if __name__ == '__main__':
    unittest.main()
