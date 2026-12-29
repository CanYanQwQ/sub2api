import argparse
import hashlib
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import yaml

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('release_matrix', Path(__file__).with_name('release_matrix.py'))
release = importlib.util.module_from_spec(spec)
spec.loader.exec_module(release)


class ReleaseMatrixTest(unittest.TestCase):
    def setUp(self):
        self.previous = Path.cwd()
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        os.chdir(self.temp.name)
        self.addCleanup(os.chdir, self.previous)
        for name in ('.goreleaser.yaml', '.goreleaser.simple.yaml'):
            shutil.copyfile(ROOT / name, name)
        Path('backend/cmd/server').mkdir(parents=True)
        release.VERSION_FILE.write_text('9.8.7\n')

    def fixture_artifacts(self, simple=False):
        directory = Path('release-input')
        directory.mkdir()
        for target in release.targets(simple):
            name = release.archive_name('9.8.7', target)
            archive = directory / name
            if target['goos'] == 'linux':
                with tarfile.open(archive, 'w:gz') as out:
                    info = tarfile.TarInfo('sub2api')
                    info.size = 7
                    info.mode = 0o755
                    out.addfile(info, io.BytesIO(b'fixture'))
            else:
                archive.write_bytes(b'fixture archive')
            metadata = {'version': '9.8.7', 'sha': 'a' * 40, 'target': target,
                        'archive': name, 'sha256': release.sha256(archive)}
            (directory / f"manifest-{target['goos']}-{target['goarch']}.json").write_text(json.dumps(metadata))
        return argparse.Namespace(input='release-input', version='9.8.7', sha='a' * 40, simple=simple, output='contexts')

    def test_full_and_simple_matrix_match_existing_targets(self):
        full = release.targets()
        self.assertEqual(len(full), 5)
        self.assertNotIn({'goos': 'windows', 'goarch': 'arm64'}, full)
        self.assertEqual(release.targets(True), [{'goos': 'linux', 'goarch': 'amd64'}])

    def test_leaf_keeps_packaging_and_selects_only_one_target(self):
        original = release.config()
        release.generate_config(argparse.Namespace(mode='build', simple=False, goos='darwin', goarch='arm64', output='leaf.yaml'))
        leaf = yaml.safe_load(Path('leaf.yaml').read_text())
        self.assertEqual(leaf['builds'][0]['goos'], ['darwin'])
        self.assertEqual(leaf['builds'][0]['goarch'], ['arm64'])
        self.assertEqual(leaf['builds'][0]['ignore'], [])
        self.assertEqual(leaf['archives'], original['archives'])
        self.assertEqual(leaf['release'], original['release'])
        self.assertFalse(leaf['dockers'])
        self.assertIn('{{ .Env.RELEASE_DATE }}', '\n'.join(leaf['builds'][0]['ldflags']))

    def test_publication_config_has_no_compilation_or_docker_work(self):
        for simple in (False, True):
            with self.subTest(simple=simple):
                original = release.config(simple)
                release.generate_config(argparse.Namespace(mode='publish', simple=simple, output='publisher.yaml'))
                data = yaml.safe_load(Path('publisher.yaml').read_text())
                self.assertTrue(data['builds'][0]['skip'])
                self.assertFalse(data['archives'])
                self.assertFalse(data['dockers'])
                self.assertEqual(data['release']['header'], original['release']['header'])
                self.assertEqual(data['release']['footer'], original['release']['footer'])
                if simple:
                    self.assertTrue(data['checksum']['disable'])
                    self.assertTrue(data['release']['skip_upload'])
                else:
                    self.assertEqual(data['checksum']['extra_files'], data['release']['extra_files'])

    def test_collect_and_verify_hash_and_source_binding(self):
        args = self.fixture_artifacts()
        release.verify(args)
        file = next(Path(args.input).glob('*.tar.gz'))
        file.write_bytes(b'corrupted')
        with self.assertRaisesRegex(ValueError, 'checksum mismatch'):
            release.verify(args)

    def test_missing_extra_and_wrong_commit_artifacts_are_rejected(self):
        args = self.fixture_artifacts(True)
        args.sha = 'b' * 40
        with self.assertRaises(ValueError):
            release.verify(args)
        args.sha = 'a' * 40
        Path('release-input/unexpected').write_text('not an asset')
        with self.assertRaises(ValueError):
            release.verify(args)
        Path('release-input/unexpected').unlink()
        next(Path('release-input').glob('*.tar.gz')).unlink()
        with self.assertRaises(FileNotFoundError):
            release.verify(args)

    def test_linux_context_preserves_binary_executable_mode(self):
        args = self.fixture_artifacts()
        Path('Dockerfile.goreleaser').write_text('FROM scratch\nCOPY sub2api /sub2api\n')
        Path('deploy').mkdir()
        Path('deploy/docker-entrypoint.sh').write_text('#!/bin/sh\nexec /app/sub2api\n')
        Path('backend/resources').mkdir()
        Path('backend/resources/data').write_text('fixture')
        Path('THIRD_PARTY_NOTICES.md').write_text('BEpusdt collection engine notices\n')
        Path('LICENSES').mkdir()
        Path('LICENSES/BEpusdt-GPL-3.0.txt').write_text('BEpusdt GPL-3.0 license fixture\n')
        release.contexts(args)
        for arch in ('amd64', 'arm64'):
            binary = Path('contexts') / arch / 'sub2api'
            self.assertEqual(binary.read_bytes(), b'fixture')
            self.assertEqual(binary.stat().st_mode & 0o777, 0o755)
            context = binary.parent
            self.assertEqual((context / 'THIRD_PARTY_NOTICES.md').read_text(), Path('THIRD_PARTY_NOTICES.md').read_text())
            self.assertEqual((context / 'LICENSES/BEpusdt-GPL-3.0.txt').read_text(), Path('LICENSES/BEpusdt-GPL-3.0.txt').read_text())

    def test_tag_push_requires_committed_version_to_match_tag(self):
        release.VERSION_FILE.write_text('9.8.6\n')
        args = argparse.Namespace(ref='v9.8.7', dry_run=False, simple=False, allow_version_mismatch=False)
        with patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            with self.assertRaisesRegex(ValueError, "is '9.8.6', expected '9.8.7'"):
                release.plan(args)

    def test_manual_release_of_older_tag_warns_and_uses_tag_version(self):
        release.VERSION_FILE.write_text('9.8.6\n')
        args = argparse.Namespace(ref='v9.8.7', dry_run=False, simple=False, allow_version_mismatch=True)
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(args)
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['version'], '9.8.7')
        self.assertEqual(release.VERSION_FILE.read_text(), '9.8.7\n')

    def test_plan_requires_a_tag_for_publication(self):
        args = argparse.Namespace(ref='main', dry_run=False, simple=False, allow_version_mismatch=False)
        with patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            with self.assertRaisesRegex(ValueError, 'version tag'):
                release.plan(args)
        args.ref = 'v9.8.7'
        with patch.object(subprocess, 'check_output', side_effect=['a' * 40 + '\n', 'b' * 40 + '\n']):
            with self.assertRaisesRegex(ValueError, 'does not match'):
                release.plan(args)

    def test_dry_run_plan_resolves_matrix_without_a_new_tag(self):
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs', 'GITHUB_REPOSITORY_OWNER': 'ExampleOwner'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(argparse.Namespace(ref='feature/matrix', dry_run=True, simple=False))
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['dry_run'], 'true')
        self.assertEqual(output['owner_lower'], 'exampleowner')
        self.assertEqual(len(json.loads(output['matrix'])['include']), 5)

    def test_docker_commands_do_not_publish_during_dry_run(self):
        fake_bin = Path('bin')
        fake_bin.mkdir()
        docker = fake_bin / 'docker'
        docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DOCKER_LOG"\n')
        docker.chmod(0o755)
        env = {**os.environ, 'PATH': str(fake_bin.resolve()) + os.pathsep + os.environ['PATH'],
               'DOCKER_LOG': str(Path('docker.log').resolve()), 'RUNNER_TEMP': self.temp.name,
               'RELEASE_VERSION': '9.8.7', 'RELEASE_SHA': 'a' * 40, 'GITHUB_REPOSITORY': 'ExampleOwner/sub2api',
               'DRY_RUN': 'true', 'SIMPLE_RELEASE': 'false', 'DOCKERHUB_USERNAME': 'skip'}
        subprocess.run(['bash', str(ROOT / '.github/release-tools/release-images.sh')], env=env, check=True)
        log = Path('docker.log').read_text()
        self.assertEqual(log.count('buildx build'), 2)
        self.assertIn('linux/arm64', log)
        self.assertNotIn('--push', log)
        self.assertNotIn('imagetools', log)
        self.assertNotIn('skip/sub2api', log)
        self.assertIn('ghcr.io/exampleowner/sub2api', log)


    def test_published_full_and_simple_image_tags(self):
        fake_bin = Path('bin')
        fake_bin.mkdir()
        docker = fake_bin / 'docker'
        docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DOCKER_LOG"\n')
        docker.chmod(0o755)
        for simple in (False, True):
            with self.subTest(simple=simple):
                log_path = Path(f'docker-{simple}.log').resolve()
                env = {**os.environ, 'PATH': str(fake_bin.resolve()) + os.pathsep + os.environ['PATH'],
                       'DOCKER_LOG': str(log_path), 'RUNNER_TEMP': self.temp.name,
                       'RELEASE_VERSION': '9.8.7', 'RELEASE_SHA': 'a' * 40, 'GITHUB_REPOSITORY': 'ExampleOwner/sub2api',
                       'DRY_RUN': 'false', 'SIMPLE_RELEASE': str(simple).lower(), 'DOCKERHUB_USERNAME': 'fixturehub'}
                subprocess.run(['bash', str(ROOT / '.github/release-tools/release-images.sh')], env=env, check=True)
                log = log_path.read_text()
                self.assertIn('--push', log)
                self.assertEqual(log.count('buildx build'), 1 if simple else 2)
                if simple:
                    self.assertNotIn('fixturehub', log)
                    self.assertNotIn('imagetools', log)
                    self.assertIn('ghcr.io/exampleowner/sub2api:latest', log)
                else:
                    self.assertEqual(log.count('imagetools create'), 2)
                    self.assertIn('fixturehub/sub2api:9.8', log)
                    self.assertIn('ghcr.io/exampleowner/sub2api:9', log)



    def test_prerelease_plan_and_image_tags_are_isolated(self):
        release.VERSION_FILE.write_text('9.8.7-rc.1\n')
        with patch.dict(os.environ, {'GITHUB_OUTPUT': 'outputs'}), patch.object(subprocess, 'check_output', return_value='a' * 40 + '\n'):
            release.plan(argparse.Namespace(ref='feature/rc', dry_run=True, simple=False))
        output = dict(line.split('=', 1) for line in Path('outputs').read_text().splitlines())
        self.assertEqual(output['prerelease'], 'true')
        fake_bin = Path('bin')
        fake_bin.mkdir()
        docker = fake_bin / 'docker'
        docker.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DOCKER_LOG"\n')
        docker.chmod(0o755)
        for simple in (False, True):
            with self.subTest(simple=simple):
                log_path = Path(f'rc-{simple}.log').resolve()
                env = {**os.environ, 'PATH': str(fake_bin.resolve()) + os.pathsep + os.environ['PATH'],
                       'DOCKER_LOG': str(log_path), 'RUNNER_TEMP': self.temp.name,
                       'RELEASE_VERSION': '9.8.7-rc.1', 'RELEASE_SHA': 'a' * 40, 'GITHUB_REPOSITORY': 'ExampleOwner/sub2api',
                       'DRY_RUN': 'false', 'SIMPLE_RELEASE': str(simple).lower(), 'DOCKERHUB_USERNAME': 'fixturehub'}
                subprocess.run(['bash', str(ROOT / '.github/release-tools/release-images.sh')], env=env, check=True)
                log = log_path.read_text()
                self.assertIn('--push', log)
                self.assertIn(':9.8.7-rc.1', log)
                self.assertNotIn(':latest', log)
                self.assertNotRegex(log, r':9(?:\.8)?(?:\s|$)')
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        # Both stable and prerelease tags must already contain VERSION; no
        # post-release writer may mutate the default branch.
        self.assertNotIn("sync-version-file", workflow["jobs"])
        notification = next(step for step in workflow['jobs']['release']['steps'] if step.get('name') == 'Send Telegram Notification')
        self.assertIn("prerelease != 'true'", notification['if'])

    def test_release_announcement_requires_explicit_opt_in(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        trigger = workflow.get('on', workflow.get(True))
        self.assertIs(trigger['workflow_dispatch']['inputs']['notify_release']['default'], False)
        step = next(step for step in workflow['jobs']['release']['steps'] if step.get('name') == 'Send Telegram Notification')
        self.assertIn('inputs.notify_release == true', step['if'])

    def test_personal_releases_always_publish_updater_assets(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        trigger = workflow.get('on', workflow.get(True))
        self.assertNotIn('simple_release', trigger['workflow_dispatch']['inputs'])
        self.assertEqual(workflow['env']['SIMPLE_RELEASE'], 'false')
        self.assertEqual(release.archive_name('1.0.0', {'goos': 'linux', 'goarch': 'amd64'}),
                         'sub2api_1.0.0_linux_amd64.tar.gz')
        release.generate_config(argparse.Namespace(mode='publish', simple=False, output='publisher.yaml'))
        config = yaml.safe_load(Path('publisher.yaml').read_text())
        self.assertFalse(config['release'].get('skip_upload', False))
        self.assertEqual(config['checksum']['name_template'], 'checksums.txt')
        self.assertEqual(config['checksum']['algorithm'], 'sha256')
        self.assertTrue(config['release']['extra_files'])

    def test_customization_tests_gate_publication(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        jobs = workflow['jobs']
        self.assertIn('validate-customization', jobs['release']['needs'])
        self.assertIn('validate-prompt-persistence', jobs['release']['needs'])
        persistence = '\n'.join(step.get('run', '') for step in jobs['validate-prompt-persistence']['steps'])
        self.assertIn('-tags=integration ./internal/repository', persistence)
        self.assertIn('TestAccountPromptInjectionRevisionRejectsStaleReenable', persistence)
        self.assertEqual(jobs['validate-customization']['needs'], 'prepare')
        commands = '\n'.join(step.get('run', '') for step in jobs['validate-customization']['steps'])
        self.assertIn('python .github/release-tools/test_release_matrix.py', commands)
        self.assertIn('Test(PreserveOpenAIReasoningIDs|', commands)
        self.assertIn('|UpdateService.*)$', commands)
        self.assertIn('TestBuildSchedulerMetadataAccountKeepsOpenAIReasoningIDOptIn', commands)
        self.assertIn('TestUpdateCacheUsesOwnerNamespace', commands)
        self.assertIn('go test -p 2 ./internal/reauthruntime -count=1', commands)
        self.assertIn("go test -p 2 ./cmd/server -run '^TestPersonalPluginCompatibilityVersion$' -count=1", commands)
        frontend_step = next(step for step in jobs['build-frontend']['steps']
                             if step.get('name') == 'Test account reasoning ID controls')
        self.assertIn('CreateAccountModal.spec.ts', frontend_step['run'])
        self.assertIn('EditAccountModal.spec.ts', frontend_step['run'])
        self.assertIn("-t 'reasoning ID preservation'", frontend_step['run'])

    def test_personal_images_keep_the_repository_source_label(self):
        for name in ('Dockerfile', 'Dockerfile.goreleaser'):
            source = (ROOT / name).read_text()
            self.assertIn('org.opencontainers.image.source="https://github.com/CanYanQwQ/sub2api"', source)
        for name in ('docker-compose.yml', 'docker-compose.local.yml', 'docker-compose.standalone.yml'):
            compose = yaml.safe_load((ROOT / 'deploy' / name).read_text())
            self.assertEqual(compose['services']['sub2api']['image'], 'ghcr.io/canyanqwq/sub2api:latest')

    def test_prompt_injection_tests_gate_publication(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        jobs = workflow['jobs']
        self.assertIn('validate-customization', jobs['release']['needs'])
        commands = '\n'.join(step.get('run', '') for step in jobs['validate-customization']['steps'])
        self.assertIn('-tags=unit ./internal/service', commands)
        for name in ('ValidateAccountPromptInjection', 'InjectAccountSystemPrompt',
                     'GatewayPromptInjection', 'SchedulerMetadataRetainsAccountPromptInjection',
                     'AdminRoutePolicy'):
            self.assertIn(name, commands)
        frontend = '\n'.join(step.get('run', '') for step in jobs['build-frontend']['steps'])
        for name in ('PromptInjectionView.spec.ts', 'promptInjection.spec.ts', 'promptInjectionConfig.spec.ts',
                     'SmartOpsNav.spec.ts', 'SmartOpsSidebarSettings.spec.ts'):
            self.assertIn(name, frontend)

    def test_usage_conversation_tests_gate_publication(self):
        workflow = yaml.safe_load((ROOT / '.github/workflows/release.yml').read_text())
        jobs = workflow['jobs']
        self.assertIn('validate-usage-conversations', jobs['release']['needs'])
        validation = jobs['validate-usage-conversations']
        self.assertEqual(validation['needs'], 'prepare')
        self.assertEqual(validation['env']['GOMEMLIMIT'], '3GiB')
        self.assertEqual(validation['env']['GOMAXPROCS'], '2')
        self.assertIn('@127.0.0.1:5432/', validation['env']['SUB2API_CONVERSATION_TEST_DSN'])
        self.assertIn('postgres', validation['services'])
        checkout = next(step for step in validation['steps'] if step.get('uses', '').startswith('actions/checkout@'))
        self.assertEqual(checkout['with']['ref'], '${{ needs.prepare.outputs.sha }}')
        commands = '\n'.join(step.get('run', '') for step in validation['steps'])
        self.assertIn('go test -p 1 -race ./internal/usageconversation', commands)
        for name in ('UsageConversation', 'DashboardAggregationService', 'RequestLogRetention',
                     'SubmitUsageRecordTaskCopiesRequestContext', 'WrapUsageRecordTaskContext'):
            self.assertIn(name, commands)
        self.assertIn('-tags=integration ./internal/usageconversation ./internal/integration/usageconversation', commands)
        self.assertIn('if skipped or not required <= passed:', commands)
        for name in ('TestUsageConversationPostgres', 'TestUsageConversationHTTPToAdminFlow',
                     '/Chat_JSON', '/Responses_SSE', '/Claude_SSE', '/Gemini_JSON'):
            self.assertIn(name, commands)
        frontend = '\n'.join(step.get('run', '') for step in jobs['build-frontend']['steps'])
        for name in ('UsageConversationDialog.spec.ts', 'UsageConversationSettings.spec.ts',
                     'conversationMarkdown.spec.ts', 'usageConversations.spec.ts',
                     'UsageView.spec.ts', 'UsageTable.spec.ts', 'OpsSystemLogTable.spec.ts'):
            self.assertIn(name, frontend)

    def test_personal_deployment_helpers_use_the_owner_release_stream(self):
        expected = {
            'deploy/install.sh': ['GITHUB_REPO="${SUB2API_GITHUB_REPO:-CanYanQwQ/sub2api}"'],
            'deploy/docker-deploy.sh': ['GITHUB_RAW_URL="https://raw.githubusercontent.com/CanYanQwQ/sub2api/production/deploy"'],
            'deploy/migrate-reauth-managed.py': ['GITHUB_REPO = "CanYanQwQ/sub2api"',
                                                  '"https://api.github.com/repos/" + GITHUB_REPO + "/releases/tags/v"',
                                                  '"https://github.com/" + GITHUB_REPO + "/releases/download/v"'],
            'deploy/upgrade-k3s.sh': ['https://raw.githubusercontent.com/CanYanQwQ/sub2api/$version/deploy/upgrade-k3s.py'],
            'deploy/upgrade-k3s.py': ["REPO = 'CanYanQwQ/sub2api'", "IMAGE = 'ghcr.io/' + REPO.lower()",
                                       "'repository:' + REPO.lower() + ':pull'", "'https://ghcr.io/v2/' + REPO.lower()"],
            'deploy/lb-controller/node.py': ["OLD_REPO = 'https://api.github.com/repos/CanYanQwQ/sub2api'"],
            'deploy/lb-controller/schema.py': ['https://codeload.github.com/CanYanQwQ/sub2api/tar.gz/'],
            'deploy/kubernetes/render.py': [r'(ghcr\.io/canyanqwq/sub2api)@(sha256:[0-9a-f]{64})'],
        }
        for name, fragments in expected.items():
            source = (ROOT / name).read_text()
            for fragment in fragments:
                with self.subTest(file=name, fragment=fragment):
                    self.assertIn(fragment, source)


if __name__ == '__main__':
    unittest.main()
