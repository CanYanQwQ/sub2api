#!/usr/bin/env python3
"""Build a verified source handoff on a friend's Linux/WSL machine; never publish."""
import argparse
from concurrent.futures import ThreadPoolExecutor, as_completed
from datetime import datetime, timezone
import difflib
import json
import math
import os
from pathlib import Path
import platform
import re
import secrets
import shutil
import struct
import subprocess
import sys
import tarfile
import threading
import time
import uuid
import zipfile

sys.dont_write_bytecode = True
from common import load_json, relative_path, release_targets, runtime_inputs_digest, runtime_patterns, sha256, verify_source, write_json
from image_archive import verify_saved_image


def redact_text(value):
    value = re.sub(r'(?i)([a-z][a-z0-9+.-]*://)[^\s/@]+(?::[^\s/@]*)?@', r'\1[redacted]@', str(value))
    value = re.sub(r'(?i)\b(authorization\s*[:=]\s*)(?:bearer\s+|basic\s+)?[^\s,;]+', r'\1[redacted]', value)
    value = re.sub(r'(?i)\b(bearer\s+)[A-Za-z0-9._~+/-]+=*', r'\1[redacted]', value)
    value = re.sub(r'(?i)(\b(?:api[_-]?key|access[_-]?token|refresh[_-]?token|password|passwd|secret|token)\b["\s]*[:=]["\s]*)[^\s"\',;}&]+', r'\1[redacted]', value)
    return re.sub(r'\b(?:gh[pousr]_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{16,})\b', '[redacted]', value)


def available_resources():
    cpus = os.cpu_count() or 1
    if hasattr(os, 'sched_getaffinity'):
        cpus = min(cpus, len(os.sched_getaffinity(0)))
    available = 4 * 1024 ** 3
    try:
        values = dict(re.findall(r'^(\w+):\s+(\d+) kB$', Path('/proc/meminfo').read_text(), re.MULTILINE))
        available = int(values['MemAvailable']) * 1024
        for limit_name, usage_name in (('memory.max', 'memory.current'),
                                      ('memory/memory.limit_in_bytes', 'memory/memory.usage_in_bytes')):
            limit_path = Path('/sys/fs/cgroup') / limit_name
            if limit_path.is_file() and limit_path.read_text().strip().isdigit():
                usage_path = Path('/sys/fs/cgroup') / usage_name
                used = int(usage_path.read_text().strip()) if usage_path.is_file() else 0
                available = min(available, max(0, int(limit_path.read_text().strip()) - used))
        quota_path = Path('/sys/fs/cgroup/cpu.max')
        if quota_path.is_file():
            quota, period = quota_path.read_text().split()
            if quota != 'max':
                cpus = min(cpus, max(1, math.ceil(int(quota) / int(period))))
    except (OSError, KeyError, ValueError):
        pass
    return max(1, cpus), available


def parallel_budget(requested='auto', resources=None):
    if requested != 'auto':
        if isinstance(requested, bool) or not isinstance(requested, (str, int)):
            raise ValueError('--jobs must be auto or an integer between 1 and 32')
        try:
            requested = int(requested)
        except (TypeError, ValueError) as exc:
            raise ValueError('--jobs must be auto or an integer between 1 and 32') from exc
        if requested < 1 or requested > 32:
            raise ValueError('--jobs must be auto or an integer between 1 and 32')
    cpus, available = resources if resources is not None else available_resources()
    maximum = 5 if requested == 'auto' else requested
    return max(1, min(5, maximum, cpus, available // (2 * 1024 ** 3)))


def graph_budget(program_jobs, resources, docker_resources, maximum_docker_jobs=4):
    cpus, memory = resources
    docker_cpus, docker_memory = docker_resources
    usable_memory = int(memory * 0.8)
    docker_memory_pool = min(int(memory * 0.3), int(docker_memory * 0.75))
    go_memory_pool = max(256 * 1024 ** 2, usable_memory - docker_memory_pool)
    program_jobs = max(1, min(program_jobs, max(1, cpus - 1), go_memory_pool // (2 * 1024 ** 3)))
    docker_jobs = max(1, min(maximum_docker_jobs, docker_cpus, max(1, cpus - program_jobs),
                             docker_memory_pool // (2 * 1024 ** 3)))
    return {'programJobs': program_jobs, 'dockerJobs': docker_jobs,
            'goCpusPerBuild': max(1, (cpus - docker_jobs) // program_jobs),
            'goHeapBytesPerBuild': max(256 * 1024 ** 2, go_memory_pool // program_jobs),
            'goPackagesPerBuild': max(1, min((cpus - docker_jobs) // program_jobs,
                                            go_memory_pool // program_jobs // (2 * 1024 ** 3))),
            'goMemoryPoolBytes': go_memory_pool, 'dockerReservedMemoryBytes': docker_memory_pool,
            'hostHeadroomBytes': max(0, memory - usable_memory)}


class Build:
    def __init__(self, bundle, output, jobs='auto', target='all'):
        self.target = target
        self.targets = release_targets(target)
        self.runtime_arches = tuple(sorted({arch for goos, arch in self.targets if goos == 'linux'}))
        self.bundle = bundle.resolve()
        self.source = self.bundle / 'source'
        self.input = load_json(self.bundle / 'SOURCE_MANIFEST.json')
        self.version = self.input['version']
        if not isinstance(self.version, str) or not re.fullmatch(r'\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?', self.version):
            raise ValueError('Invalid source version')
        self.run_id = uuid.uuid4().hex[:12]
        self.output = output.resolve()
        self.run_dir = self.output / ('run-' + self.run_id)
        self.work = self.run_dir / 'work'
        self.result = self.run_dir / 'result'
        self.logs = self.result / 'logs'
        self.artifacts = self.result / 'artifacts'
        self.images = self.result / 'images'
        self.logs.mkdir(parents=True)
        self.artifacts.mkdir()
        self.images.mkdir()
        self.containers = []
        self.image_tags = []
        self.redactions = []
        self.migration_env = {}
        self.lock = threading.Lock()
        self.cpus, self.memory = available_resources()
        self.test_jobs = parallel_budget(jobs, (self.cpus, int(self.memory * 0.8)))
        self.jobs = min(len(self.targets), parallel_budget(jobs, (self.cpus, self.memory)))
        self.worker_cpus = max(1, self.cpus // self.jobs)
        self.worker_heap = max(256 * 1024 ** 2, int(self.memory * 0.8) // self.jobs)
        self.worker_packages = self.worker_cpus
        self.dependency_jobs = self.jobs
        self.go_slots = threading.BoundedSemaphore(self.jobs)
        self.docker_slots = threading.BoundedSemaphore(self.dependency_jobs)
        self.source_hashes = {item['path']: item['sha256'] for item in self.input['files']}
        self.binaries = {}
        self.report = {
            'schemaVersion': 1, 'status': 'FAILED', 'version': self.version, 'target': target,
            'sourceCommit': self.input['sourceCommit'], 'upstreamCommit': self.input.get('upstreamCommit'),
            'buildHost': 'local-linux', 'startedAt': datetime.now(timezone.utc).isoformat(),
            'commands': [], 'artifacts': [], 'runtimeOrigins': [], 'images': [],
            'parallelJobsRequested': jobs, 'parallelJobsEffective': self.jobs,
            'resources': {'logicalCpus': self.cpus, 'availableMemoryBytes': self.memory,
                          'goCpusPerBuild': self.worker_cpus, 'goHeapBytesPerBuild': self.worker_heap},
        }
        allowed = ('PATH', 'LANG', 'LC_ALL', 'SSL_CERT_FILE', 'SSL_CERT_DIR')
        self.env = {key: value for key, value in os.environ.items() if key in allowed}
        home = self.run_dir / 'isolated-home'
        docker_config = home / '.docker'
        docker_config.mkdir(parents=True)
        (docker_config / 'config.json').write_text('{"auths":{}}\n', encoding='ascii')
        (home / '.npmrc').write_text('', encoding='ascii')
        self.docker_host = os.environ.get('DOCKER_HOST', 'unix:///var/run/docker.sock')
        self.env.update({'HOME': str(home), 'DOCKER_CONFIG': str(docker_config), 'DOCKER_HOST': self.docker_host,
                         'BUILDX_CONFIG': str(docker_config / 'buildx'), 'DOCKER_BUILDKIT': '1',
                         'NPM_CONFIG_USERCONFIG': str(home / '.npmrc'), 'GIT_CONFIG_GLOBAL': '/dev/null',
                         'GIT_CONFIG_NOSYSTEM': '1', 'GIT_TERMINAL_PROMPT': '0',
                         'CI': 'true', 'PYTHONUTF8': '1', 'PYTHONDONTWRITEBYTECODE': '1',
                         'GOMAXPROCS': str(self.cpus), 'GOMEMLIMIT': str(max(self.worker_heap, int(self.memory * 0.8))) + 'B',
                         'GOFLAGS': f'-mod=readonly -p={self.cpus}', 'GOPROXY': 'https://proxy.golang.org,direct',
                         'GOSUMDB': 'sum.golang.org',
                         'NODE_OPTIONS': '--max-old-space-size=' + str(max(256, int(self.memory * 0.7) // (1024 ** 2)))})

    def go_environment(self, package_tests=False):
        cpus = max(1, self.cpus // self.test_jobs) if package_tests else self.worker_cpus
        heap = max(256 * 1024 ** 2, int(self.memory * 0.8) // self.test_jobs) if package_tests else self.worker_heap
        return {'GOMAXPROCS': str(cpus), 'GOMEMLIMIT': str(heap) + 'B',
                'GOFLAGS': f'-mod=readonly -p={self.test_jobs if package_tests else self.worker_packages}'}

    def redact(self, value):
        for secret in self.redactions:
            value = value.replace(secret, '[local-fixture]')
        return redact_text(value)

    def run(self, name, command, cwd=None, env=None, required=()):
        command = [str(part) for part in command]
        item = {'name': name, 'command': self.redact(' '.join(command)), 'status': 'RUNNING'}
        with self.lock:
            self.report['commands'].append(item)
            print('+ ' + self.redact(' '.join(command)), flush=True)
        passed, skipped = set(), set()
        with (self.logs / (name + '.log')).open('w', encoding='utf-8') as log:
            try:
                process = subprocess.Popen(command, cwd=cwd or self.work, env={**self.env, **(env or {})},
                                           stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True,
                                           encoding='utf-8', errors='replace')
            except OSError:
                item.update({'exitCode': -1, 'status': 'FAILED'})
                raise
            try:
                for line in process.stdout:
                    text = self.redact(line)
                    log.write(text)
                    with self.lock:
                        print(f'[{name}] ' + text, end='', flush=True)
                    try:
                        event = json.loads(line)
                    except json.JSONDecodeError:
                        continue
                    if not isinstance(event, dict):
                        continue
                    if event.get('Action') == 'pass' and event.get('Test'):
                        passed.add(event['Test'])
                    if event.get('Action') == 'skip' and event.get('Test'):
                        skipped.add(event['Test'])
                code = process.wait()
            except BaseException:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
                item.update({'exitCode': process.returncode, 'status': 'FAILED'})
                raise
        item.update({'exitCode': code, 'status': 'PASSED' if code == 0 else 'FAILED',
                     'passedTests': sorted(passed), 'skippedTests': sorted(skipped)})
        if code != 0:
            raise RuntimeError(f'{name} failed; inspect logs/{name}.log')
        missing = set(required) - passed
        if missing or set(required) & skipped:
            item['status'] = 'FAILED'
            raise RuntimeError(f'{name}: required tests missing or skipped: {sorted(missing | (set(required) & skipped))}')

    def capture(self, command):
        return subprocess.check_output(command, env=self.env, stderr=subprocess.STDOUT,
                                       text=True, encoding='utf-8').strip()

    def parallel(self, tasks, jobs=None):
        with ThreadPoolExecutor(max_workers=jobs or self.jobs) as pool:
            futures = [pool.submit(task) for task in tasks]
            try:
                for future in as_completed(futures):
                    future.result()
            except BaseException:
                for future in futures:
                    future.cancel()
                raise

    def preflight(self):
        if self.input.get('schemaVersion') != 1 or self.source.is_symlink():
            raise RuntimeError('Unsupported source manifest or symlinked source folder')
        if 'prebuiltRuntimes' in self.input:
            raise RuntimeError('Only a fresh-source handoff is accepted')
        if platform.system() != 'Linux':
            raise RuntimeError('Use Linux or Ubuntu WSL; native Windows/macOS is not this builder target')
        if platform.machine() not in ('x86_64', 'aarch64'):
            raise RuntimeError('Use an amd64 or arm64 Linux build host')
        native = ('linux', {'x86_64': 'amd64', 'aarch64': 'arm64'}[platform.machine()])
        if native not in self.targets:
            raise RuntimeError('The selected target must match the Linux host for native smoke and migration checks')
        if sys.version_info < (3, 12):
            raise RuntimeError('Python 3.12+ is required')
        try:
            import yaml  # noqa: F401
        except ImportError as exc:
            raise RuntimeError('Install PyYAML 6.0.3 in the build Python environment') from exc
        for tool in ('go', 'node', 'pnpm', 'docker', 'golangci-lint', 'redis-server', 'make', 'bash', 'git'):
            if shutil.which(tool) is None:
                raise RuntimeError(f'Missing dependency: {tool}; install it with machine owner approval, then retry')
        go_version = re.search(r'^go\s+(\S+)', (self.source / 'backend/go.mod').read_text(), re.MULTILINE).group(1)
        if f'go{go_version} ' not in self.capture(['go', 'version']) + ' ':
            raise RuntimeError(f'Use Go {go_version}, matching backend/go.mod')
        if not self.capture(['node', '--version']).startswith('v22.'):
            raise RuntimeError('Use Node 22 and pnpm 9, matching the release workflow')
        if not self.capture(['pnpm', '--version']).startswith('9.'):
            raise RuntimeError('Use pnpm 9; do not update package.json or the lockfile')
        if '2.14.0' not in self.capture(['golangci-lint', 'version']):
            raise RuntimeError('Use golangci-lint 2.14.0, matching the release workflow')
        if 'GNU coreutils' not in self.capture(['true', '--version']):
            raise RuntimeError('Use GNU coreutils true, not a BusyBox multicall binary')
        if not self.docker_host.startswith('unix:///') or not Path(self.docker_host.removeprefix('unix://')).is_socket():
            raise RuntimeError('Only a local Unix Docker socket is allowed; do not build on a remote Docker host')
        self.run('docker-preflight', ['docker', 'info', '--format', '{{.ServerVersion}}'], cwd=self.bundle)
        self.run('buildx-preflight', ['docker', 'buildx', 'version'], cwd=self.bundle)
        docker_info = json.loads(self.capture(['docker', 'info', '--format', '{{json .}}']))
        docker_cpus, docker_memory = int(docker_info['NCPU']), int(docker_info['MemTotal'])
        budget = graph_budget(self.jobs, (self.cpus, self.memory), (docker_cpus, docker_memory),
                              maximum_docker_jobs=2 * len(self.runtime_arches))
        self.jobs, self.dependency_jobs = budget['programJobs'], budget['dockerJobs']
        self.worker_cpus, self.worker_heap = budget['goCpusPerBuild'], budget['goHeapBytesPerBuild']
        self.worker_packages = budget['goPackagesPerBuild']
        self.go_slots = threading.BoundedSemaphore(self.jobs)
        self.docker_slots = threading.BoundedSemaphore(self.dependency_jobs)
        self.report['parallelJobsEffective'] = self.jobs
        self.report['buildSchedule'] = (f'dependency-graph: {len(self.targets)} programs + '
                                        f'{len(self.runtime_arches)} reauth; each Linux image follows its archive')
        resource_report = self.report['resources']
        resource_report.update({'dockerCpus': docker_cpus, 'dockerMemoryBytes': docker_memory,
                                'dockerBuildJobs': self.dependency_jobs, 'testPackageJobs': self.test_jobs, **budget})
        warnings = []
        if self.target == 'all' and (self.cpus < 16 or self.memory < 32 * 1024 ** 3):
            warnings.append('Linux/WSL exposes less than 16 CPUs or 32 GiB free RAM; ask the owner whether to increase the WSL allocation.')
        if docker_cpus < self.cpus or docker_memory < self.memory * 0.8:
            warnings.append('Docker exposes fewer resources than this Linux host; ask the owner whether to increase its allocation.')
        if self.jobs < len(self.targets):
            warnings.append('Program parallelism is below the selected target count because of --jobs, visible CPU count, or memory reserved for Docker builds.')
        if self.dependency_jobs < 2 * len(self.runtime_arches):
            warnings.append('Concurrent Docker stages are below the selected task count because of visible CPU or the reserved Docker memory budget.')
        resource_report['warnings'] = warnings
        print(f'Parallel program jobs: {self.jobs}; Docker jobs: {self.dependency_jobs}; '
              f'Go CPUs/build: {self.worker_cpus}; Go packages/build: {self.worker_packages}; '
              f'Go heap/build: {self.worker_heap // (1024 ** 2)} MiB; test package jobs: {self.test_jobs}', flush=True)
        print(f'Docker memory reserve: {budget["dockerReservedMemoryBytes"] // (1024 ** 2)} MiB; '
              f'host headroom: {budget["hostHeadroomBytes"] // (1024 ** 2)} MiB; '
              f'build graph workers: {len(self.targets) + len(self.runtime_arches)}', flush=True)
        for warning in warnings:
            print('RESOURCE NOTICE: ' + warning, flush=True)
        verify_source(self.source, self.input)
        if runtime_inputs_digest(self.source) != self.input['runtimeInputsSha256']:
            raise RuntimeError('Re-login runtime inputs do not match the handoff manifest')
        shutil.copytree(self.source, self.work)
        for record in self.input['files']:
            if record.get('mode') == '100755':
                (self.work / record['path']).chmod(0o755)

    def test_services(self):
        password = secrets.token_hex(24)
        self.redactions.append(password)
        postgres = 'sub2api-handoff-pg-' + self.run_id
        redis = 'sub2api-handoff-redis-' + self.run_id
        for name, image, port, extra in (
            (postgres, 'postgres:18.1', '5432', ['-e', 'POSTGRES_USER=fixture', '-e', 'POSTGRES_DB=leaderboard_fixture', '-e', 'POSTGRES_PASSWORD=' + password]),
            (redis, 'redis:8.4-alpine', '6379', []),
        ):
            self.containers.append(name)
            self.run('start-' + port, ['docker', 'run', '-d', '--name', name, '--label', 'sub2api.handoff=' + self.run_id,
                                      '-p', '127.0.0.1::' + port, *extra, image])
        for _ in range(60):
            if subprocess.run(['docker', 'exec', postgres, 'pg_isready', '-h', '127.0.0.1', '-U', 'fixture'],
                              env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError('The isolated PostgreSQL service did not become ready')
        pg_port = self.capture(['docker', 'port', postgres, '5432/tcp']).rsplit(':', 1)[1]
        redis_port = self.capture(['docker', 'port', redis, '6379/tcp']).rsplit(':', 1)[1]
        for database in ('repository_fixture', 'migration_fixture'):
            self.run('create-' + database, ['docker', 'exec', postgres, 'createdb', '-U', 'fixture', database])
        dsn = f'postgres://fixture:{password}@127.0.0.1:{pg_port}'
        self.env.update({
            'RECHARGE_LEADERBOARD_TEST_REQUIRED': 'true',
            'RECHARGE_LEADERBOARD_TEST_POSTGRES_DSN': dsn + '/leaderboard_fixture?sslmode=disable',
            'SUB2API_TEST_POSTGRES_DSN': dsn + '/repository_fixture?sslmode=disable',
            'SUB2API_TEST_REDIS_URL': f'redis://127.0.0.1:{redis_port}/0',
        })
        self.migration_env = {
            'DATABASE_HOST': '127.0.0.1', 'DATABASE_PORT': pg_port, 'DATABASE_USER': 'fixture',
            'DATABASE_PASSWORD': password, 'DATABASE_DBNAME': 'migration_fixture',
            'DATABASE_SSLMODE': 'disable', 'JWT_SECRET': secrets.token_hex(32),
        }
        self.redactions.append(self.migration_env['JWT_SECRET'])

    def test(self):
        backend, frontend = self.work / 'backend', self.work / 'frontend'
        tests = load_json(self.work / 'tools/release-handoff/test-manifest.json')
        self.run('handoff-tools', ['python3', '-m', 'unittest', 'discover', '-s', 'tools/release-handoff', '-p', 'test_*.py'])
        self.run('release-tools', ['python3', '.github/release-tools/test_release_matrix.py'])
        self.run('collection-tests', ['go', 'test', '-json', '-count=1', 'github.com/v03413/bepusdt/app/conf',
                                     'github.com/v03413/bepusdt/app/task', 'github.com/v03413/bepusdt/app/task/notify'],
                 backend, self.go_environment(package_tests=True))
        self.run('unit-tests', ['go', 'test', '-tags=unit', '-json', '-count=1', '-timeout=30m', './...'], backend,
                 self.go_environment(package_tests=True), required=tests['criticalUnitTests'])
        self.run('repository-integration', ['go', 'test', '-tags=integration', '-json', '-count=1', '-timeout=30m',
                                            './internal/repository'], backend, required=tests['criticalIntegrationTests'])
        self.run('lint', ['golangci-lint', 'run', '--timeout=30m', '--concurrency=' + str(self.cpus)], backend)
        self.run('frontend-install', ['pnpm', 'install', '--frozen-lockfile'], frontend)
        self.run('frontend-regressions', ['pnpm', 'exec', 'vitest', 'run', '--maxWorkers=' + str(self.test_jobs),
                                         '--minWorkers=1', *tests['frontendTests']], frontend)
        self.run('frontend-build', ['pnpm', 'run', 'build'], frontend)
        if not (backend / 'internal/web/dist/index.html').is_file():
            raise RuntimeError('The frontend was not produced for embedding')

    def package_all(self):
        import yaml

        config = yaml.safe_load((self.work / '.goreleaser.yaml').read_text(encoding='utf-8'))
        build = config['builds'][0]
        targets = [dict(goos=goos, goarch=goarch) for goos in build['goos'] for goarch in build['goarch']
                   if not any(rule.get('goos') == goos and rule.get('goarch') == goarch for rule in build.get('ignore', []))]
        if {(item['goos'], item['goarch']) for item in targets} != set(release_targets()):
            raise RuntimeError('The handoff expects the existing five-platform release matrix')
        targets = [item for item in targets if (item['goos'], item['goarch']) in self.targets]
        date = datetime.now(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')
        stamp = int(datetime.now(timezone.utc).timestamp())
        payloads = [record for record in self.input['files'] if record['path'].startswith(('LICENSE', 'README', 'deploy/'))
                    or record['path'] == 'THIRD_PARTY_NOTICES.md']
        def build_target(target):
            goos, goarch = target['goos'], target['goarch']
            name = 'sub2api.exe' if goos == 'windows' else 'sub2api'
            binary = self.run_dir / 'binaries' / f'{goos}-{goarch}' / name
            binary.parent.mkdir(parents=True)
            flags = f'-s -w -X main.Version={self.version} -X main.Commit={self.input["sourceCommit"]} -X main.Date={date} -X main.BuildType=release'
            self.run('build-' + goos + '-' + goarch, ['go', 'build', '-buildvcs=false', '-trimpath', '-tags=embed',
                                                    '-ldflags', flags, '-o', binary, './cmd/server'],
                     self.work / 'backend', {**self.go_environment(), 'CGO_ENABLED': '0', 'GOOS': goos, 'GOARCH': goarch})
            info = self.capture(['go', 'version', '-m', str(binary)])
            for required in (self.input['sourceCommit'], f'main.Version={self.version}', '-tags=embed',
                             'CGO_ENABLED=0', f'GOOS={goos}', f'GOARCH={goarch}', 'main.BuildType=release'):
                if required not in info:
                    raise RuntimeError(f'Incorrect build identity for {goos}/{goarch}: {required}')
            (self.logs / f'build-info-{goos}-{goarch}.log').write_text(self.redact(info) + '\n', encoding='utf-8')
            verify_binary(binary, goos, goarch)
            extension = '.zip' if goos == 'windows' else '.tar.gz'
            archive_path = self.artifacts / f'sub2api_{self.version}_{goos}_{goarch}{extension}'
            files = [(binary, name, 0o755)] + [(self.work / record['path'], record['path'],
                                               0o755 if record.get('mode') == '100755' else 0o644) for record in payloads]
            if extension == '.zip':
                with zipfile.ZipFile(archive_path, 'w', zipfile.ZIP_DEFLATED, compresslevel=6) as archive:
                    for path, relative, mode in files:
                        item = zipfile.ZipInfo(relative, time.gmtime(stamp)[:6])
                        item.external_attr = (0o100000 | mode) << 16
                        item.compress_type = zipfile.ZIP_DEFLATED
                        archive.writestr(item, path.read_bytes())
            else:
                with tarfile.open(archive_path, 'w:gz', compresslevel=6) as archive:
                    for path, relative, mode in files:
                        item = tarfile.TarInfo(relative)
                        item.size, item.mode, item.mtime = path.stat().st_size, mode, stamp
                        with path.open('rb') as stream:
                            archive.addfile(item, stream)
            with self.lock:
                self.report['artifacts'].append({'name': archive_path.name, 'sha256': sha256(archive_path),
                                                 'size': archive_path.stat().st_size, **target})
                self.binaries[(goos, goarch)] = binary
        self.run_build_graph(targets, build_target)

    def run_build_graph(self, targets, build_target):
        def program_and_image(target):
            with self.go_slots:
                build_target(target)
            if target['goos'] == 'linux':
                with self.docker_slots:
                    self.build_image(target['goarch'])

        def runtime(arch):
            with self.docker_slots:
                self.build_runtime(arch)

        tasks = [lambda target=target: program_and_image(target) for target in targets]
        tasks += [lambda arch=arch: runtime(arch) for arch in self.runtime_arches]
        self.parallel(tasks, jobs=len(tasks))

    def verify_native(self):
        native = self.binaries[('linux', {'x86_64': 'amd64', 'aarch64': 'arm64'}[platform.machine()])]
        self.run('native-version', [native, '-version'])
        self.run('native-reload-protocol', [native, '-graceful-check'])
        self.run('migrate-clean-database', [native, '-migrate-only'], env={**self.migration_env, 'DATABASE_MIGRATION_MODE': 'apply'})
        self.run('migrate-clean-database-again', [native, '-migrate-only'], env={**self.migration_env, 'DATABASE_MIGRATION_MODE': 'apply'})
        self.run('validate-clean-database', [native, '-check-migrations'], env={**self.migration_env, 'DATABASE_MIGRATION_MODE': 'validate'})
        native_arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}[platform.machine()]
        runtime_dir = self.run_dir / 'runtime-smoke'
        runtime_dir.mkdir()
        with tarfile.open(self.artifacts / f'sub2api-reauth_{self.version}_linux_{native_arch}.tar.gz') as archive:
            archive.extractall(runtime_dir, filter='data')
        self.run('reauth-native-smoke', [runtime_dir / 'python', runtime_dir / 'worker.py', '--check'],
                 env={'OPENAI_REAUTH_WORKER_TOKEN': '0' * 32, 'TOSUB2_ROOT': str(runtime_dir / 'tosub2'),
                      'NODE_EXECUTABLE': str(runtime_dir / 'node')})

    def copy_context(self, destination, patterns):
        destination.mkdir(parents=True)
        for pattern in patterns:
            for path in self.work.glob(pattern):
                candidates = path.rglob('*') if path.is_dir() else [path]
                for source in candidates:
                    if source.is_file():
                        relative = source.relative_to(self.work)
                        if self.source_hashes.get(relative.as_posix()) != sha256(source):
                            raise RuntimeError(f'Docker context input differs from verified source: {relative}')
                        target = destination / relative
                        target.parent.mkdir(parents=True, exist_ok=True)
                        shutil.copy2(source, target)

    def build_runtime(self, arch):
        name = f'sub2api-reauth_{self.version}_linux_{arch}.tar.gz'
        dest = self.artifacts / name
        context = self.run_dir / ('reauth-context-' + arch)
        self.copy_context(context, runtime_patterns(self.work))
        runtime_output = self.run_dir / ('reauth-output-' + arch)
        runtime_output.mkdir()
        self.run('reauth-build-' + arch, ['docker', 'buildx', 'build', '--no-cache', '--progress=plain',
                 '--platform', 'linux/' + arch, '-f', 'tools/reauth-runtime/Dockerfile',
                 '--output', 'type=local,dest=' + str(runtime_output), '.'], context)
        with tarfile.open(dest, 'w:gz', dereference=True) as archive:
            for path in sorted(runtime_output.rglob('*')):
                if path.is_file():
                    archive.add(path, arcname=path.relative_to(runtime_output).as_posix(), recursive=False)
        with tarfile.open(dest, 'r:gz') as archive:
            members = archive.getmembers()
            names = {member.name for member in members}
            if not {'python', 'node', 'worker.py', 'manifest.json', 'portable-verified', 'ubuntu-verified'} <= names:
                raise RuntimeError('The re-login runtime is incomplete')
            for member in members:
                relative_path(member.name)
                if not member.isfile():
                    raise RuntimeError('Re-login runtime contains an unsupported file type')
            runtime_manifest = json.load(archive.extractfile('manifest.json'))
            pinned = re.search(r'^ARG TOSUB2_COMMIT=([a-f0-9]{40})$',
                               (self.work / 'tools/reauth-runtime/Dockerfile').read_text(), re.MULTILINE).group(1)
            if runtime_manifest.get('architecture') != {'amd64': 'x86_64', 'arm64': 'aarch64'}[arch] or runtime_manifest.get('tosub2_commit') != pinned:
                raise RuntimeError('Re-login runtime architecture or pinned source mismatch')
        with self.lock:
            self.report['runtimeOrigins'].append({'architecture': arch, 'mode': 'local-build',
                                                  'sourceCommit': self.input['sourceCommit']})
            self.report['artifacts'].append({'name': name, 'sha256': sha256(dest), 'size': dest.stat().st_size,
                                             'goos': 'linux', 'goarch': arch, 'component': 'reauth'})

    def build_image(self, arch):
        context = self.run_dir / ('image-context-' + arch)
        self.copy_context(context, ['Dockerfile.goreleaser', 'backend/resources', 'deploy/docker-entrypoint.sh',
                                   'THIRD_PARTY_NOTICES.md', 'LICENSES/BEpusdt-GPL-3.0.txt'])
        binary = self.binaries[('linux', arch)]
        shutil.copy2(binary, context / 'sub2api')
        (context / 'sub2api').chmod(0o755)
        tag = f'sub2api-handoff:{self.version}-{arch}-{self.run_id}'
        with self.lock:
            self.image_tags.append(tag)
        labels = {'org.opencontainers.image.version': self.version,
                  'org.opencontainers.image.revision': self.input['sourceCommit'],
                  'org.opencontainers.image.source': 'https://github.com/CanYanQwQ/sub2api',
                  'sub2api.handoff': self.run_id}
        command = ['docker', 'buildx', 'build', '--no-cache', '--progress=plain', '--platform', 'linux/' + arch,
                   '--load', '--tag', tag, '-f', 'Dockerfile.goreleaser']
        for key, value in labels.items():
            command.extend(['--label', key + '=' + value])
        self.run('image-build-' + arch, [*command, '.'], context)
        name = 'sub2api-handoff-smoke-' + arch + '-' + self.run_id
        with self.lock:
            self.containers.append(name)
        smoke = ('set -eu; for tool in ip setpriv getcap pg_dump psql curl su-exec; do command -v "$tool"; done; '
                 'ip_bin="$(readlink -f "$(command -v ip)")"; '
                 'test "$(basename "$ip_bin")" = ip; '
                 'getcap "$ip_bin" | grep -F "cap_net_admin=ep"; '
                 'su-exec sub2api "$ip_bin" -Version; '
                 'setpriv --version; pg_dump --version; psql --version; curl --version; '
                 '/app/sub2api -version; su-exec sub2api /app/sub2api -version')
        self.run('image-smoke-' + arch, ['docker', 'run', '--name', name,
                 '--label', 'sub2api.handoff=' + self.run_id, '--platform', 'linux/' + arch,
                 '--network', 'none', '--cap-add', 'NET_ADMIN', '--entrypoint', '/bin/sh', tag, '-c', smoke])
        archive_path = self.images / f'sub2api_{self.version}_{arch}.docker.tar'
        self.run('image-save-' + arch, ['docker', 'image', 'save', '--output', archive_path, tag])
        evidence = verify_saved_image(archive_path, self.version, self.input['sourceCommit'], arch, sha256(binary), tag)
        with self.lock:
            self.report['images'].append({'name': archive_path.name, 'sha256': sha256(archive_path),
                                          'size': archive_path.stat().st_size, 'goarch': arch, **evidence})

    def ensure_source_unchanged(self):
        changes = []
        for record in self.input['files']:
            path = self.work / record['path']
            if not path.is_file() or sha256(path) != record['sha256']:
                changes.append(record['path'])
                original = self.source / record['path']
                try:
                    diff = ''.join(difflib.unified_diff(original.read_text(encoding='utf-8').splitlines(True),
                                                       path.read_text(encoding='utf-8').splitlines(True),
                                                       fromfile='a/' + record['path'], tofile='b/' + record['path']))
                except (OSError, UnicodeError):
                    diff = f'Binary or deleted file changed: {record["path"]}\n'
                with (self.logs / 'source-changes.patch').open('a', encoding='utf-8') as stream:
                    stream.write(self.redact(diff))
        if changes:
            raise RuntimeError(f'Build/tests changed verified source files: {changes}')

    def cleanup(self):
        for name in self.containers:
            try:
                label = self.capture(['docker', 'inspect', '--format', '{{index .Config.Labels "sub2api.handoff"}}', name])
                if label == self.run_id:
                    subprocess.run(['docker', 'rm', '-f', '-v', name], env=self.env, check=False,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            except (OSError, subprocess.CalledProcessError):
                pass
        for tag in self.image_tags:
            try:
                label = self.capture(['docker', 'image', 'inspect', '--format',
                                      '{{index .Config.Labels "sub2api.handoff"}}', tag])
                if label == self.run_id:
                    subprocess.run(['docker', 'image', 'rm', tag], env=self.env, check=False,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            except (OSError, subprocess.CalledProcessError):
                pass

    def finish(self, error=None):
        if error:
            self.report['error'] = self.redact(str(error))
            (self.result / 'FAILED.txt').write_text(self.redact(str(error)) + '\n', encoding='utf-8')
        else:
            self.report['status'] = 'PASSED'
            lines = [f'{item["sha256"]}  {item["name"]}' for item in sorted(self.report['artifacts'], key=lambda item: item['name'])]
            (self.artifacts / 'checksums.txt').write_text('\n'.join(lines) + '\n', encoding='ascii')
        self.report['finishedAt'] = datetime.now(timezone.utc).isoformat()
        write_json(self.result / 'manifest.json', self.report)
        if not error:
            payloads = [self.result / 'manifest.json', *sorted(self.artifacts.iterdir()), *sorted(self.images.iterdir())]
            lines = [f'{sha256(path)}  {path.relative_to(self.result).as_posix()}' for path in payloads]
            (self.result / 'checksums.txt').write_text('\n'.join(lines) + '\n', encoding='ascii')
        name = f'sub2api_{self.version}_{"FAILED_" if error else ""}return_{self.run_id}.zip'
        returned = self.output / name
        with zipfile.ZipFile(returned, 'w', zipfile.ZIP_DEFLATED, compresslevel=6) as archive:
            for path in sorted(self.result.rglob('*')):
                is_payload = self.artifacts in path.parents or self.images in path.parents
                if path.is_file() and (not error or not is_payload):
                    archive.write(path, path.relative_to(self.result).as_posix(),
                                  compress_type=zipfile.ZIP_STORED if is_payload else zipfile.ZIP_DEFLATED)
        print(f'RETURN ZIP: {returned}', flush=True)
        print(f'RETURN ZIP SHA256: {sha256(returned)}', flush=True)
        return returned

    def execute(self):
        error = None
        try:
            self.preflight()
            self.test_services()
            self.test()
            self.package_all()
            self.verify_native()
            self.ensure_source_unchanged()
            verify_source(self.source, self.input)
        except (Exception, KeyboardInterrupt) as exc:
            error = exc
        finally:
            if self.work.exists():
                try:
                    self.ensure_source_unchanged()
                except Exception as exc:
                    error = RuntimeError(f'{error}; {exc}' if error else str(exc))
            self.cleanup()
        self.finish(error)
        return 1 if error else 0


def verify_binary(path, goos, goarch):
    with path.open('rb') as stream:
        header = stream.read(4096)
    if goos == 'linux':
        if header[:6] != b'\x7fELF\x02\x01' or struct.unpack_from('<H', header, 18)[0] != {'amd64': 62, 'arm64': 183}[goarch]:
            raise RuntimeError('Incorrect ELF architecture')
    elif goos == 'darwin':
        if header[:4] != b'\xcf\xfa\xed\xfe' or struct.unpack_from('<I', header, 4)[0] != {'amd64': 0x1000007, 'arm64': 0x100000C}[goarch]:
            raise RuntimeError('Incorrect Mach-O architecture')
    else:
        offset = struct.unpack_from('<I', header, 60)[0]
        if header[:2] != b'MZ' or header[offset:offset + 4] != b'PE\0\0' or struct.unpack_from('<H', header, offset + 4)[0] != 0x8664:
            raise RuntimeError('Incorrect Windows PE architecture')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--bundle', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--jobs', default='auto', help='Maximum parallel Go builds; Docker runs alongside within its resource budget (default: auto)')
    parser.add_argument('--target', choices=('all', 'linux/amd64'), default='all', help='Release target scope (default: all)')
    args = parser.parse_args()
    if args.output.resolve() == args.bundle.resolve() or args.bundle.resolve() in args.output.resolve().parents:
        parser.error('--output must be outside the immutable handoff folder')
    try:
        build = Build(args.bundle, args.output, args.jobs, args.target)
    except Exception as exc:
        args.output.mkdir(parents=True, exist_ok=True)
        failed = args.output / ('sub2api_FAILED_return_' + uuid.uuid4().hex[:12] + '.zip')
        with zipfile.ZipFile(failed, 'w', zipfile.ZIP_DEFLATED) as archive:
            archive.writestr('manifest.json', json.dumps({'status': 'FAILED', 'error': redact_text(exc)}))
            archive.writestr('FAILED.txt', redact_text(exc) + '\n')
        print(f'RETURN ZIP: {failed}')
        print(f'RETURN ZIP SHA256: {sha256(failed)}')
        return 1
    return build.execute()


if __name__ == '__main__':
    raise SystemExit(main())
