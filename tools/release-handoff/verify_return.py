#!/usr/bin/env python3
"""Read-only verification of a friend's return ZIP, before any GitHub upload."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import zipfile

sys.dont_write_bytecode = True
from build import verify_binary
from common import load_json, relative_path, release_targets, sha256
from image_archive import MAX_IMAGE_BYTES, verify_saved_image


MAX_PROGRAM_BYTES = 1024 ** 3
MAX_RUNTIME_BYTES = 2 * 1024 ** 3
MAX_METADATA_BYTES = 16 * 1024 ** 2


def read_metadata(archive, name):
    if archive.getinfo(name).file_size > MAX_METADATA_BYTES:
        raise ValueError(f'Oversized metadata: {name}')
    return archive.read(name)


def parse_checksums(data):
    checksums = {}
    for line in data.decode('ascii').splitlines():
        parts = line.split()
        if len(parts) != 2 or not re.fullmatch(r'[a-f0-9]{64}', parts[0]):
            raise ValueError('Invalid checksum entry')
        digest, name = parts
        relative_path(name)
        if name in checksums or name.startswith('*'):
            raise ValueError('Duplicate or nonstandard checksum entry')
        checksums[name] = digest
    return checksums


def copy_checked(archive, name, target, item, maximum):
    info = archive.getinfo(name)
    if info.file_size > maximum or info.file_size != item['size']:
        raise ValueError(f'Unexpected or oversized archive payload: {name}')
    digest = hashlib.sha256()
    size = 0
    with archive.open(info) as source, target.open('wb') as destination:
        for chunk in iter(lambda: source.read(1024 * 1024), b''):
            size += len(chunk)
            if size > maximum:
                raise ValueError(f'Oversized archive payload: {name}')
            digest.update(chunk)
            destination.write(chunk)
    if digest.hexdigest() != item['sha256'] or size != item['size']:
        raise ValueError(f'Artifact checksum or size mismatch: {name}')


def verify_program(path, binary, goos, goarch, expected, source_hashes):
    payload_names = {name for name in source_hashes if name.startswith(('LICENSE', 'README', 'deploy/'))
                     or name == 'THIRD_PARTY_NOTICES.md'}
    binary_name = binary.name

    def check_payload(name, source):
        relative_path(name)
        if name not in payload_names:
            raise ValueError(f'Unapproved file inside release archive: {name}')
        if hashlib.file_digest(source, 'sha256').hexdigest() != source_hashes[name]:
            raise ValueError(f'Release file differs from the original source: {name}')

    if goos == 'windows':
        with zipfile.ZipFile(path) as inner:
            entries = inner.infolist()
            if {entry.filename for entry in entries} != payload_names | {binary_name} or len(entries) != len(payload_names) + 1:
                raise ValueError('Inner ZIP payload set differs from the source allowlist')
            if sum(entry.file_size for entry in entries) > MAX_PROGRAM_BYTES:
                raise ValueError('Expanded program ZIP exceeds its size limit')
            for entry in entries:
                mode = (entry.external_attr >> 16) & 0o170000
                if entry.is_dir() or mode not in (0, 0o100000):
                    raise ValueError('Only regular files are accepted in program archives')
                with inner.open(entry) as source:
                    if entry.filename == binary_name:
                        with binary.open('wb') as destination:
                            shutil.copyfileobj(source, destination)
                    else:
                        check_payload(entry.filename, source)
    else:
        with tarfile.open(path, mode='r:gz') as inner:
            names, expanded = set(), 0
            for entry in inner:
                if entry.name in names or not entry.isfile():
                    raise ValueError('Duplicate or non-regular program tar member')
                names.add(entry.name)
                expanded += entry.size
                if expanded > MAX_PROGRAM_BYTES or len(names) > len(payload_names) + 1:
                    raise ValueError('Expanded program tar exceeds its limits')
                with inner.extractfile(entry) as source:
                    if entry.name == binary_name:
                        if not entry.mode & 0o111:
                            raise ValueError('The program is not marked executable')
                        with binary.open('wb') as destination:
                            shutil.copyfileobj(source, destination)
                    else:
                        check_payload(entry.name, source)
            if names != payload_names | {binary_name}:
                raise ValueError('Inner tar payload set differs from the source allowlist')
    verify_binary(binary, goos, goarch)
    info = subprocess.check_output(['go', 'version', '-m', str(binary)], text=True)
    for required in (expected['sourceCommit'], f'main.Version={expected["version"]}', 'main.BuildType=release',
                     '-tags=embed', 'CGO_ENABLED=0', f'GOOS={goos}', f'GOARCH={goarch}'):
        if required not in info:
            raise ValueError(f'Embedded program identity is incomplete: {required}')
    return sha256(binary)


def verify_runtime(path, architecture, pinned_commit):
    names, expanded, manifest = set(), 0, None
    required = {'python', 'node', 'worker.py', 'manifest.json', 'portable-verified', 'ubuntu-verified'}
    with tarfile.open(path, 'r:gz') as archive:
        for member in archive:
            name = member.name.removeprefix('./').rstrip('/')
            if not name or name == '.':
                continue
            if relative_path(name).as_posix() != name:
                raise ValueError('Noncanonical runtime path')
            if name in names or not (member.isfile() or member.isdir()):
                raise ValueError('Duplicate or non-regular runtime member')
            names.add(name)
            expanded += member.size
            if len(names) > 100000 or expanded > MAX_RUNTIME_BYTES:
                raise ValueError('Expanded runtime archive exceeds its limits')
            if name in required and not member.isfile():
                raise ValueError('Required runtime payloads must be regular files')
            if name in ('python', 'node') and (not member.isfile() or not member.mode & 0o111):
                raise ValueError('Runtime launchers must be executable regular files')
            if name == 'manifest.json':
                if not member.isfile() or member.size > MAX_METADATA_BYTES:
                    raise ValueError('Invalid runtime manifest')
                with archive.extractfile(member) as stream:
                    manifest = json.load(stream)
    if not required <= names or not isinstance(manifest, dict):
        raise ValueError('Incomplete re-login runtime')
    if manifest.get('architecture') != {'amd64': 'x86_64', 'arm64': 'aarch64'}[architecture] or manifest.get('tosub2_commit') != pinned_commit:
        raise ValueError('Runtime architecture or pinned source mismatch')


def verify(path, source_manifest, target='all'):
    expected_targets = set(release_targets(target))
    expected_arches = {arch for goos, arch in expected_targets if goos == 'linux'}
    expected = load_json(source_manifest)
    source_hashes = {item['path']: item['sha256'] for item in expected['files']}
    pinned = re.search(r'^ARG TOSUB2_COMMIT=([a-f0-9]{40})$',
                       (Path(source_manifest).parent / 'source/tools/reauth-runtime/Dockerfile').read_text(), re.MULTILINE)
    if pinned is None:
        raise ValueError('The original source has no pinned re-login source commit')
    with zipfile.ZipFile(path) as archive, tempfile.TemporaryDirectory(prefix='sub2api-return-check-') as directory:
        temporary = Path(directory)
        entries = archive.infolist()
        names = [entry.filename for entry in entries]
        if len(names) > 10000 or len(names) != len(set(names)):
            raise ValueError('Too many or duplicate ZIP entries')
        for entry in entries:
            name = entry.filename
            relative_path(name)
            mode = (entry.external_attr >> 16) & 0o170000
            if entry.is_dir() or mode not in (0, 0o100000):
                raise ValueError('Only regular returned files are accepted')
            if not (name in ('manifest.json', 'FAILED.txt', 'checksums.txt') or name.startswith(('artifacts/', 'images/', 'logs/'))):
                raise ValueError(f'Unexpected returned file: {name}')
        report = json.loads(read_metadata(archive, 'manifest.json'))
        if report.get('status') != 'PASSED' or 'FAILED.txt' in names:
            raise ValueError('This is a FAILED diagnostic package, not a release')
        if any(report.get(key) != expected.get(key) for key in ('version', 'sourceCommit', 'upstreamCommit')):
            raise ValueError('Version, source commit or upstream commit mismatch')
        if report.get('target', 'all') != target:
            raise ValueError('Returned target scope differs from the explicitly requested target')
        items, images = report['artifacts'], report['images']
        if len(items) != len(expected_targets) + len(expected_arches) or len(images) != len(expected_arches):
            raise ValueError('Expected the exact program, runtime and image counts for the requested target')
        targets = {(item['goos'], item['goarch']) for item in items if item.get('component') != 'reauth'}
        if targets != expected_targets:
            raise ValueError('The requested program target matrix is incomplete or contains extra platforms')
        if {item['goarch'] for item in items if item.get('component') == 'reauth'} != expected_arches:
            raise ValueError('Re-login runtime assets are incomplete')
        origins = report.get('runtimeOrigins', [])
        if len(origins) != len(expected_arches) or {item['architecture'] for item in origins} != expected_arches:
            raise ValueError('Re-login build provenance is incomplete')
        if any(item.get('mode') != 'local-build' or item.get('sourceCommit') != expected['sourceCommit'] for item in origins):
            raise ValueError('All re-login runtimes must be newly built from this source')
        artifact_checksums = parse_checksums(read_metadata(archive, 'artifacts/checksums.txt'))
        root_checksums = parse_checksums(read_metadata(archive, 'checksums.txt'))
        listed, binary_hashes = set(), {}
        for item in items:
            name = item['name']
            relative_path(name)
            if '/' in name or name in listed:
                raise ValueError('Invalid artifact filename')
            listed.add(name)
            version, goos, goarch = expected['version'], item['goos'], item['goarch']
            standard_name = (f'sub2api-reauth_{version}_linux_{goarch}.tar.gz' if item.get('component') == 'reauth'
                             else f'sub2api_{version}_{goos}_{goarch}' + ('.zip' if goos == 'windows' else '.tar.gz'))
            if name != standard_name or artifact_checksums.get(name) != item['sha256']:
                raise ValueError(f'Nonstandard name or checksum for updater artifact: {name}')
            local = temporary / name
            copy_checked(archive, 'artifacts/' + name, local, item,
                         MAX_RUNTIME_BYTES if item.get('component') == 'reauth' else MAX_PROGRAM_BYTES)
            if item.get('component') == 'reauth':
                if goos != 'linux':
                    raise ValueError('Unsupported re-login runtime platform')
                verify_runtime(local, goarch, pinned.group(1))
            else:
                binary_folder = temporary / f'{goos}-{goarch}'
                binary_folder.mkdir()
                binary = binary_folder / ('sub2api.exe' if goos == 'windows' else 'sub2api')
                binary_hashes[(goos, goarch)] = verify_program(local, binary, goos, goarch, expected, source_hashes)
        if set(artifact_checksums) != listed:
            raise ValueError('Artifact checksums do not exactly match updater assets')
        actual_artifacts = {name.removeprefix('artifacts/') for name in names if name.startswith('artifacts/')}
        if actual_artifacts != listed | {'checksums.txt'}:
            raise ValueError('Missing or extra artifact payload')
        image_names, image_architectures = set(), set()
        for item in images:
            arch, name = item['goarch'], item['name']
            if arch not in expected_arches or arch in image_architectures or name != f'sub2api_{expected["version"]}_{arch}.docker.tar':
                raise ValueError('Invalid Docker image matrix or filename')
            image_architectures.add(arch)
            image_names.add(name)
            local = temporary / name
            copy_checked(archive, 'images/' + name, local, item, MAX_IMAGE_BYTES)
            actual = verify_saved_image(local, expected['version'], expected['sourceCommit'], arch,
                                        binary_hashes[('linux', arch)], item['repoTag'])
            if any(item.get(key) != value for key, value in actual.items()):
                raise ValueError('Docker image report differs from independently verified contents')
        if {name.removeprefix('images/') for name in names if name.startswith('images/')} != image_names:
            raise ValueError('Missing or extra Docker image payload')
        checksum_names = {'manifest.json', 'artifacts/checksums.txt'} | {'artifacts/' + name for name in listed} | {'images/' + name for name in image_names}
        if set(root_checksums) != checksum_names:
            raise ValueError('Root checksums do not exactly cover the release payload')
        for name, digest in root_checksums.items():
            with archive.open(name) as stream:
                if hashlib.file_digest(stream, 'sha256').hexdigest() != digest:
                    raise ValueError(f'Root checksum mismatch: {name}')
        commands_list = report['commands']
        if any(command.get('status') != 'PASSED' or command.get('exitCode') != 0 for command in commands_list):
            raise ValueError('A reported build or test command did not pass')
        commands = {command['name']: command for command in commands_list}
        if len(commands) != len(commands_list):
            raise ValueError('Duplicate reported command stage')
        required = {'docker-preflight', 'buildx-preflight', 'start-5432', 'start-6379', 'create-repository_fixture', 'create-migration_fixture',
                    'handoff-tools', 'release-tools', 'collection-tests', 'unit-tests', 'repository-integration', 'lint',
                    'frontend-install', 'frontend-regressions', 'frontend-build', 'native-version', 'native-reload-protocol',
                    'migrate-clean-database', 'migrate-clean-database-again', 'validate-clean-database', 'reauth-native-smoke'}
        required.update('build-' + goos + '-' + arch for goos, arch in targets)
        required.update(stage + '-' + arch for stage in ('reauth-build', 'image-build', 'image-smoke', 'image-save') for arch in expected_arches)
        if not required <= set(commands):
            raise ValueError('Required test, fresh-build or image-smoke stages are missing')
        test_manifest = load_json(Path(source_manifest).parent / 'source/tools/release-handoff/test-manifest.json')
        for stage, key in (('unit-tests', 'criticalUnitTests'), ('repository-integration', 'criticalIntegrationTests')):
            required_tests = set(test_manifest[key])
            if not required_tests <= set(commands[stage]['passedTests']) or required_tests & set(commands[stage].get('skippedTests', [])):
                raise ValueError(f'Required cases were not passed: {stage}')
        print(json.dumps({'verified': True, 'version': report['version'], 'sourceCommit': report['sourceCommit'],
                          'artifacts': len(items), 'images': len(images)}, indent=2))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('zip', type=Path)
    parser.add_argument('--source-manifest', type=Path, required=True)
    parser.add_argument('--target', choices=('all', 'linux/amd64'), default='all', help='Expected release scope; never inferred from the returned manifest')
    args = parser.parse_args()
    verify(args.zip, args.source_manifest, args.target)


if __name__ == '__main__':
    main()
