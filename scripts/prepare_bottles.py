#!/usr/bin/env python3
"""Verify Homebrew bottle JSON and stage assets under their download names."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shutil

from release_metadata import REPOSITORY, TAG


def prepare(directory: Path, output: Path, repository: str, tag: str) -> None:
    if not REPOSITORY.fullmatch(repository) or '..' in repository:
        raise ValueError('invalid repository')
    if not TAG.fullmatch(tag) or '-' in tag:
        raise ValueError('expected a stable version tag')
    version = tag[1:]
    expected_root = f'https://github.com/{repository}/releases/download/{tag}'
    verified = []
    architectures = set()
    for metadata in sorted(directory.glob('*.bottle.json')):
        document = json.loads(metadata.read_text())
        if set(document) != {f'{repository}/findo'}:
            raise ValueError('unexpected bottle formula')
        record = document[f'{repository}/findo']
        if record['formula']['pkg_version'] != version:
            raise ValueError('bottle version does not match release')
        bottle = record['bottle']
        if bottle['root_url'] != expected_root or bottle['rebuild'] != 0:
            raise ValueError('unexpected bottle root or rebuild')
        for platform, details in bottle['tags'].items():
            if not re.fullmatch(r'(?:arm64_)?[a-z][a-z0-9_]*', platform):
                raise ValueError('invalid bottle platform')
            architecture = 'arm64' if platform.startswith('arm64_') else 'amd64'
            if architecture in architectures:
                raise ValueError('duplicate bottle architecture')
            local_name = f'findo--{version}.{platform}.bottle.tar.gz'
            download_name = f'findo-{version}.{platform}.bottle.tar.gz'
            if details['local_filename'] != local_name or details['filename'] != download_name:
                raise ValueError('unexpected bottle filename')
            source = directory / local_name
            if source.is_symlink() or not source.is_file():
                raise ValueError('bottle must be a regular file')
            if hashlib.sha256(source.read_bytes()).hexdigest() != details['sha256']:
                raise ValueError('bottle checksum mismatch')
            verified.append((source, download_name))
            architectures.add(architecture)
    if architectures != {'arm64', 'amd64'}:
        raise ValueError('both macOS architectures are required')
    output.mkdir(parents=True, exist_ok=True)
    for source, filename in verified:
        shutil.copyfile(source, output / filename)
    print(f'Verified and staged {len(verified)} Homebrew bottles')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--directory', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--repository', required=True)
    parser.add_argument('--tag', required=True)
    args = parser.parse_args()
    prepare(args.directory, args.output, args.repository, args.tag)
