"""Read Docker save archives without extracting or executing their contents."""
import gzip
import hashlib
import json
from pathlib import Path
import tarfile

from common import relative_path


MAX_IMAGE_BYTES = 4 * 1024 ** 3
MAX_LAYER_BYTES = 2 * 1024 ** 3
MAX_IMAGE_MEMBERS = 200000


class DigestReader:
    def __init__(self, stream, maximum=MAX_LAYER_BYTES):
        self.stream = stream
        self.digest = hashlib.sha256()
        self.maximum = maximum
        self.size = 0

    def read(self, size=-1):
        if size < 0:
            size = self.maximum - self.size + 1
        data = self.stream.read(size)
        self.size += len(data)
        if self.size > self.maximum:
            raise ValueError('Docker layer exceeds its expanded size limit')
        self.digest.update(data)
        return data


def digest_file(stream, maximum):
    digest = hashlib.sha256()
    size = 0
    for chunk in iter(lambda: stream.read(1024 * 1024), b''):
        size += len(chunk)
        if size > maximum:
            raise ValueError('Image file exceeds its verification size limit')
        digest.update(chunk)
    return digest.hexdigest()


def verify_saved_image(path, version, revision, architecture, binary_sha256, repo_tag=None):
    path = Path(path)
    if path.stat().st_size > MAX_IMAGE_BYTES:
        raise ValueError('Docker archive exceeds 4 GiB')
    with tarfile.open(path, 'r:') as outer:
        members = []
        for member in outer:
            if len(members) >= MAX_IMAGE_MEMBERS:
                raise ValueError('Too many Docker archive members')
            if not (member.isfile() or member.isdir()):
                raise ValueError('Docker archive contains a non-regular member')
            members.append(member)
        names = [member.name.removeprefix('./').rstrip('/') for member in members]
        if len(names) != len(set(names)):
            raise ValueError('Duplicate Docker archive member')
        indexed = dict(zip(names, members))
        for name in names:
            if relative_path(name).as_posix() != name:
                raise ValueError('Noncanonical Docker archive path')

        def read_json(name):
            relative_path(name)
            member = indexed.get(name)
            if member is None or not member.isfile() or member.size > 4 * 1024 * 1024:
                raise ValueError(f'Invalid Docker JSON member: {name}')
            with outer.extractfile(member) as stream:
                raw = stream.read()
            return json.loads(raw), raw

        manifest, _ = read_json('manifest.json')
        if not isinstance(manifest, list) or len(manifest) != 1:
            raise ValueError('Docker archive must contain exactly one image')
        entry = manifest[0]
        if not isinstance(entry, dict):
            raise ValueError('Invalid Docker manifest entry')
        tags = entry.get('RepoTags') or []
        if not isinstance(tags, list) or len(tags) != 1 or not isinstance(tags[0], str) or (repo_tag is not None and tags != [repo_tag]):
            raise ValueError('Docker image tag does not match the build report')
        config_name = entry['Config']
        config, config_bytes = read_json(config_name)
        config_digest = hashlib.sha256(config_bytes).hexdigest()
        if config_name.rsplit('/', 1)[-1].removesuffix('.json') != config_digest:
            raise ValueError('Docker config filename does not match its digest')
        if config.get('os') != 'linux' or config.get('architecture') != architecture:
            raise ValueError('Docker image platform mismatch')
        labels = config.get('config', {}).get('Labels') or {}
        expected_labels = {
            'org.opencontainers.image.version': version,
            'org.opencontainers.image.revision': revision,
            'org.opencontainers.image.source': 'https://github.com/CanYanQwQ/sub2api',
        }
        if any(labels.get(key) != value for key, value in expected_labels.items()):
            raise ValueError('Docker image source/version/revision labels mismatch')
        layers = entry.get('Layers')
        diff_ids = config.get('rootfs', {}).get('diff_ids')
        if not isinstance(layers, list) or not layers or len(layers) > 256 or len(layers) != len(diff_ids or []):
            raise ValueError('Invalid Docker layer manifest')
        final_binary = None
        final_mode = None
        installed = None
        member_count = 0
        expanded_size = 0
        if len(layers) != len(set(layers)):
            raise ValueError('Duplicate Docker layer reference')
        for index, layer_name in enumerate(layers):
            relative_path(layer_name)
            member = indexed.get(layer_name)
            if member is None or not member.isfile() or member.size > 1024 ** 3:
                raise ValueError('Invalid Docker layer member')
            with outer.extractfile(member) as raw:
                magic = raw.read(2)
                raw.seek(0)
                uncompressed = gzip.GzipFile(fileobj=raw) if magic == b'\x1f\x8b' else raw
                reader = DigestReader(uncompressed, min(MAX_LAYER_BYTES, MAX_IMAGE_BYTES - expanded_size))
                clear_binary = False
                candidate = None
                candidate_mode = None
                clear_installed = False
                candidate_installed = None
                seen = set()
                with tarfile.open(fileobj=reader, mode='r|') as layer:
                    for item in layer:
                        member_count += 1
                        if member_count > MAX_IMAGE_MEMBERS:
                            raise ValueError('Too many expanded Docker layer members')
                        name = item.name.removeprefix('./').rstrip('/')
                        if name in ('', '.'):
                            continue
                        if relative_path(name).as_posix() != name:
                            raise ValueError('Noncanonical Docker layer path')
                        if name in seen:
                            raise ValueError('Duplicate path inside a Docker layer')
                        seen.add(name)
                        if name in ('.wh.app', '.wh..wh..opq', 'app/.wh.sub2api', 'app/.wh..wh..opq'):
                            clear_binary = True
                        if name in ('.wh.lib', '.wh..wh..opq', 'lib/.wh.apk', 'lib/.wh..wh..opq',
                                    'lib/apk/.wh.db', 'lib/apk/.wh..wh..opq', 'lib/apk/db/.wh.installed', 'lib/apk/db/.wh..wh..opq'):
                            clear_installed = True
                        if name in ('app', 'lib', 'lib/apk', 'lib/apk/db') and not item.isdir():
                            raise ValueError('A verified image path has a non-directory parent')
                        if name == 'app/sub2api':
                            if not item.isfile():
                                raise ValueError('The image program is not a regular file')
                            with layer.extractfile(item) as stream:
                                candidate = digest_file(stream, 512 * 1024 * 1024)
                            candidate_mode = item.mode
                        if name == 'lib/apk/db/installed':
                            if not item.isfile() or item.size > 16 * 1024 * 1024:
                                raise ValueError('Invalid APK package database')
                            with layer.extractfile(item) as stream:
                                candidate_installed = stream.read().decode('utf-8')
                while reader.read(1024 * 1024):
                    pass
                expanded_size += reader.size
                if diff_ids[index] != 'sha256:' + reader.digest.hexdigest():
                    raise ValueError('Docker layer diff_id mismatch')
                if clear_binary:
                    final_binary, final_mode = None, None
                if candidate is not None:
                    final_binary, final_mode = candidate, candidate_mode
                if clear_installed:
                    installed = None
                if candidate_installed is not None:
                    installed = candidate_installed
        if final_binary != binary_sha256 or final_mode is None or not final_mode & 0o111:
            raise ValueError('Final image /app/sub2api differs from the verified program archive')
        packages = {line[2:] for line in (installed or '').splitlines() if line.startswith('P:')}
        required = {'iproute2', 'libcap', 'setpriv'}
        if not required <= packages:
            raise ValueError(f'Image is missing required native IPv6 packages: {sorted(required - packages)}')
        return {'imageId': 'sha256:' + config_digest, 'platform': 'linux/' + architecture,
                'repoTag': tags[0], 'labels': expected_labels, 'binarySha256': final_binary,
                'nativeIPv6Packages': sorted(required)}
