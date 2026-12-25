"""Integrity helpers shared by the source exporter and the offline handoff build."""
import hashlib
import json
from pathlib import Path, PurePosixPath
import shlex


def release_targets(target='all'):
    targets = (('linux', 'amd64'), ('linux', 'arm64'), ('windows', 'amd64'),
               ('darwin', 'amd64'), ('darwin', 'arm64'))
    if target == 'all':
        return targets
    if target == 'linux/amd64':
        return (('linux', 'amd64'),)
    raise ValueError('Target must be all or linux/amd64')


def sha256(path):
    with Path(path).open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def relative_path(value):
    path = PurePosixPath(value)
    if not value or path.is_absolute() or '..' in path.parts or '\\' in value or ':' in value:
        raise ValueError(f'Unsafe relative path: {value!r}')
    return path


def load_json(path):
    return json.loads(Path(path).read_text(encoding='utf-8'))


def write_json(path, value):
    Path(path).write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def source_records(source, modes=None):
    records = []
    for path in sorted(Path(source).rglob('*')):
        if path.is_symlink():
            raise ValueError(f'Symlinks are not accepted in a source handoff: {path}')
        if path.is_file():
            name = path.relative_to(source).as_posix()
            records.append({'path': name, 'sha256': sha256(path), 'mode': (modes or {}).get(name, '100644')})
    return records


def verify_source(source, manifest):
    expected = {item['path']: item for item in manifest['files']}
    if len(expected) != len(manifest['files']):
        raise ValueError('Duplicate source manifest paths')
    actual = source_records(source)
    if set(expected) != {item['path'] for item in actual}:
        raise ValueError('Source file list differs from SOURCE_MANIFEST.json')
    for item in actual:
        relative_path(item['path'])
        if item['sha256'] != expected[item['path']]['sha256']:
            raise ValueError(f'Source hash mismatch: {item["path"]}')
    version = (Path(source) / 'backend/cmd/server/VERSION').read_text(encoding='utf-8').strip()
    if version != manifest['version']:
        raise ValueError('VERSION differs from SOURCE_MANIFEST.json')
    if len(manifest['sourceCommit']) != 40 or any(c not in '0123456789abcdef' for c in manifest['sourceCommit']):
        raise ValueError('Invalid canonical source commit')


def runtime_patterns(source):
    dockerfile = Path(source) / 'tools/reauth-runtime/Dockerfile'
    patterns = {'tools/reauth-runtime/Dockerfile'}
    logical = dockerfile.read_text(encoding='utf-8').replace('\\\n', ' ')
    for line in logical.splitlines():
        words = shlex.split(line, comments=True)
        if not words or words[0].upper() != 'COPY':
            continue
        if any(word.startswith('--from=') for word in words[1:]):
            continue
        sources = [word for word in words[1:-1] if not word.startswith('--')]
        for value in sources:
            relative_path(value)
            patterns.add(value)
    return sorted(patterns)


def runtime_inputs_digest(source):
    source = Path(source)
    paths = set()
    for pattern in runtime_patterns(source):
        matches = list(source.glob(pattern))
        if not matches:
            raise ValueError(f'Re-login Dockerfile input is missing: {pattern}')
        for match in matches:
            candidates = match.rglob('*') if match.is_dir() else [match]
            for path in candidates:
                if path.is_symlink():
                    raise ValueError(f'Re-login input is a symlink: {path}')
                if path.is_file():
                    paths.add(path)
    ordered = sorted(paths, key=lambda path: path.relative_to(source).as_posix())
    data = [{'path': path.relative_to(source).as_posix(), 'sha256': sha256(path)} for path in ordered]
    encoded = json.dumps(data, sort_keys=True, separators=(',', ':')).encode()
    return hashlib.sha256(encoded).hexdigest()
