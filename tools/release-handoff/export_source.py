#!/usr/bin/env python3
"""Export a clean, committed source tree without credentials or Git history."""
import argparse
import io
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tarfile
import zipfile

sys.dont_write_bytecode = True
from common import relative_path, runtime_inputs_digest, source_records, write_json


def git(root, *args):
    return subprocess.check_output(['git', '-C', str(root), *args])


def export(args):
    root = Path(args.repository).resolve()
    output = Path(args.output).resolve()
    if git(root, 'status', '--porcelain').strip():
        raise ValueError('Commit the complete merge and fixes before exporting')
    if output.exists():
        raise ValueError('Use a new output folder; existing content is never deleted')
    if output == root or root in output.parents:
        raise ValueError('The handoff folder must be outside the source repository')
    commit = git(root, 'rev-parse', 'HEAD').decode().strip()
    version = (root / 'backend/cmd/server/VERSION').read_text(encoding='utf-8').strip()
    if not re.fullmatch(r'\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?', version):
        raise ValueError('Invalid source version')
    if not re.fullmatch(r'[a-f0-9]{40}', args.upstream_commit):
        raise ValueError('Use the full pinned upstream commit, not a branch name')
    output.mkdir(parents=True)
    source = output / 'source'
    source.mkdir()
    modes = {}
    for row in git(root, 'ls-files', '-s', '-z').decode().split('\0'):
        if row:
            metadata, name = row.split('\t', 1)
            mode = metadata.split()[0]
            if mode not in ('100644', '100755'):
                raise ValueError(f'Unsupported tracked file type: {name} ({mode})')
            modes[name] = mode
    private_configs = {'.env', 'config.yaml', 'backend/config.yaml', 'deploy/.env',
                       'deploy/docker-compose.override.yml'}
    if private_configs & set(modes):
        raise ValueError('Remove real local configuration from Git before exporting: ' +
                         ', '.join(sorted(private_configs & set(modes))))
    archive_bytes = git(root, '-c', 'core.autocrlf=false', '-c', 'core.eol=lf', 'archive', '--format=tar', commit)
    with tarfile.open(fileobj=io.BytesIO(archive_bytes)) as archive:
        for member in archive.getmembers():
            relative_path(member.name)
            target = source / member.name
            if member.isdir():
                target.mkdir(parents=True, exist_ok=True)
                continue
            if not member.isfile():
                raise ValueError(f'Unsupported Git archive member: {member.name}')
            target.parent.mkdir(parents=True, exist_ok=True)
            with archive.extractfile(member) as src, target.open('wb') as dst:
                shutil.copyfileobj(src, dst)
            target.chmod(member.mode)
    records = source_records(source, modes)
    if {item['path'] for item in records} != set(modes):
        raise ValueError('Exported source does not contain every tracked file')
    manifest = {
        'schemaVersion': 1,
        'version': version,
        'sourceCommit': commit,
        'upstreamCommit': args.upstream_commit,
        'files': records,
        'runtimeInputsSha256': runtime_inputs_digest(source),
    }
    write_json(output / 'SOURCE_MANIFEST.json', manifest)
    shutil.copy2(source / 'tools/release-handoff/README.md', output / 'README.md')
    shutil.copy2(source / 'tools/release-handoff/AI_PROMPT.md', output / 'AI_PROMPT.md')
    archive_path = output.parent / (output.name + '.zip')
    if archive_path.exists():
        raise ValueError('The source ZIP already exists')
    with zipfile.ZipFile(archive_path, 'w', zipfile.ZIP_DEFLATED, compresslevel=6) as archive:
        for path in sorted(output.rglob('*')):
            if path.is_file():
                archive.write(path, (Path(output.name) / path.relative_to(output)).as_posix())
    print(f'Source handoff: {output}')
    print(f'Source ZIP: {archive_path}')
    print(f'Source commit: {commit}; version: {version}')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--repository', default='.')
    parser.add_argument('--output', required=True)
    parser.add_argument('--upstream-commit', required=True)
    export(parser.parse_args())


if __name__ == '__main__':
    main()
