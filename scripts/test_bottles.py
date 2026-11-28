"""Check that bottle publication preserves Homebrew names and archive integrity."""
import hashlib
import json
from pathlib import Path
import tempfile
import unittest

from prepare_bottles import prepare


class BottlePublicationTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='findo-bottle-test-')
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.output = self.directory / 'published'
        for platform in ('arm64_sequoia', 'sequoia'):
            local = f'findo--0.8.0.{platform}.bottle.tar.gz'
            data = f'bottle fixture for {platform}'.encode()
            (self.directory / local).write_bytes(data)
            metadata = {'ygcaicn/findo/findo': {
                'formula': {'pkg_version': '0.8.0'},
                'bottle': {
                    'root_url': 'https://github.com/ygcaicn/findo/releases/download/v0.8.0',
                    'rebuild': 0,
                    'tags': {platform: {
                        'local_filename': local,
                        'filename': local.replace('findo--', 'findo-'),
                        'sha256': hashlib.sha256(data).hexdigest(),
                    }},
                },
            }}
            (self.directory / f'{platform}.bottle.json').write_text(json.dumps(metadata))

    def prepare(self):
        prepare(self.directory, self.output, 'ygcaicn/findo', 'v0.8.0')

    def test_published_names_match_homebrew_download_urls(self):
        self.prepare()
        for platform in ('arm64_sequoia', 'sequoia'):
            original = self.directory / f'findo--0.8.0.{platform}.bottle.tar.gz'
            published = self.output / f'findo-0.8.0.{platform}.bottle.tar.gz'
            self.assertEqual(original.read_bytes(), published.read_bytes())
        self.assertEqual(len(list(self.output.iterdir())), 2)

    def test_corruption_is_rejected_before_publishing(self):
        (self.directory / 'findo--0.8.0.sequoia.bottle.tar.gz').write_bytes(b'corrupt')
        with self.assertRaisesRegex(ValueError, 'checksum'):
            self.prepare()
        self.assertFalse(self.output.exists())

    def test_missing_architecture_is_rejected(self):
        (self.directory / 'sequoia.bottle.json').unlink()
        with self.assertRaisesRegex(ValueError, 'both macOS architectures'):
            self.prepare()

    def test_unexpected_download_name_is_rejected(self):
        path = self.directory / 'sequoia.bottle.json'
        metadata = json.loads(path.read_text())
        metadata['ygcaicn/findo/findo']['bottle']['tags']['sequoia']['filename'] = '../outside.tar.gz'
        path.write_text(json.dumps(metadata))
        with self.assertRaisesRegex(ValueError, 'filename'):
            self.prepare()
        self.assertFalse(self.output.exists())


if __name__ == '__main__':
    unittest.main()
