"""Exercise the installer against local release fixtures without network access."""
import hashlib
import io
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest

from release_metadata import generate

ROOT = Path(__file__).resolve().parents[1]


def archive(path, version="0.8.0", binary_mode=0o755):
    with tarfile.open(path, "w:gz") as output:
        for name in ("findo", "official.yaml", "macos-caches.yaml", "LICENSE", "README.md", "README.en.md", "CHANGELOG.md"):
            if name == "findo":
                data = (f"#!/bin/sh\n" +
                        'if [ "$1" = rule ]; then\n' +
                        '  [ "$2" = update ] && [ "$3" = official ] && [ "$4" = --file ] && [ -f "$5" ] || exit 1\n' +
                        '  [ -f "$(dirname "$5")/macos-caches.yaml" ] || exit 1\n' +
                        "  printf '%s\\n' \"$2 $3\" >> \"$FIXTURE_RULE_LOG\"\n" +
                        '  [ "${FIXTURE_RULE_FAIL:-0}" = 0 ]\n' +
                        '  exit $?\nfi\n' +
                        f"printf 'findo {version}\\n'\n").encode()
            elif name in ("official.yaml", "macos-caches.yaml"):
                data = (ROOT / "rules" / name).read_bytes()
            else:
                data = name.encode()
            member = tarfile.TarInfo(name)
            member.size = len(data)
            member.mode = binary_mode if name == "findo" else 0o644
            output.addfile(member, io.BytesIO(data))


class DistributionTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory(prefix="findo-distribution-")
        self.addCleanup(self.directory.cleanup)
        self.root = Path(self.directory.name)
        self.assets = self.root / "assets"
        self.assets.mkdir()
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.destination = self.root / "install with spaces"
        self.destination.mkdir()
        (self.destination / "findo").write_text("existing installation")
        for architecture in ("arm64", "amd64"):
            archive(self.assets / f"findo_darwin_{architecture}.tar.gz")
        shutil.copy(ROOT / "install.sh", self.assets / "install.sh")
        generate(self.assets, "ygcaicn/findo", "v0.8.0")
        self.env = os.environ | {
            "PATH": f"{self.bin}:{os.environ['PATH']}",
            "FINDO_INSTALL_DIR": str(self.destination),
            "FINDO_REPOSITORY": "ygcaicn/findo",
            "FINDO_VERSION": "latest",
            "FIXTURE_ASSETS": str(self.assets),
            "FIXTURE_LOG": str(self.root / "requests.log"),
            "FIXTURE_RULE_LOG": str(self.root / "rules.log"),
            "FIXTURE_OS": "Darwin",
            "FIXTURE_ARCH": "arm64",
            "FIXTURE_MACOS": "15.0",
        }
        self.command("uname", '#!/bin/sh\ncase "$1" in -s) echo "$FIXTURE_OS";; -m) echo "$FIXTURE_ARCH";; esac\n')
        self.command("sw_vers", '#!/bin/sh\necho "$FIXTURE_MACOS"\n')
        self.command("curl", '''#!/usr/bin/env python3
import os, pathlib, shutil, sys
args = sys.argv[1:]
url = args[-1]
with open(os.environ["FIXTURE_LOG"], "a") as log:
    log.write(url + "\\n")
base = "https://github.com/ygcaicn/findo/releases"
tag = os.environ.get("FIXTURE_TAG", "v0.8.0")
if url == base + "/latest":
    print(base + "/tag/" + tag, end="")
    sys.exit(0)
if not url.startswith(base + "/download/" + tag + "/"):
    sys.exit(22)
source = pathlib.Path(os.environ["FIXTURE_ASSETS"]) / url.rsplit("/", 1)[1]
if not source.exists():
    sys.exit(22)
shutil.copyfile(source, args[args.index("--output") + 1])
''')

    def command(self, name, source):
        path = self.bin / name
        path.write_text(source)
        path.chmod(0o755)

    def install(self, **changes):
        return subprocess.run(
            ["sh", str(ROOT / "install.sh")], env=self.env | changes,
            capture_output=True, text=True, timeout=20,
        )

    def unchanged(self, result):
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual((self.destination / "findo").read_text(), "existing installation")

    def test_latest_is_pinned_and_installs_on_both_architectures(self):
        for architecture in ("arm64", "x86_64"):
            with self.subTest(architecture=architecture):
                result = self.install(FIXTURE_ARCH=architecture)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                binary = self.destination / "findo"
                self.assertEqual(subprocess.check_output([str(binary), "--version"], text=True).strip(), "findo 0.8.0")
                self.assertTrue(os.access(binary, os.X_OK))
                receipt = (self.destination / '.findo-install').read_text()
                self.assertEqual(receipt, 'findo-install-v1\nchannel=github\nrepository=ygcaicn/findo\nsha256=' + hashlib.sha256(binary.read_bytes()).hexdigest() + '\n')
        urls = (self.root / "requests.log").read_text().splitlines()
        self.assertEqual(sum(url.endswith("/latest") for url in urls), 2)
        self.assertEqual(sum("/download/v0.8.0/" in url for url in urls), 4)
        self.assertFalse(list(self.destination.glob(".findo.*")))

    def test_installer_registers_official_rules_from_verified_snapshot(self):
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / "rules.log").read_text().strip(),
                         "update official")
        self.assertIn('pkgshare.install "official.yaml"', (self.assets / "findo.rb").read_text())
        self.assertIn('pkgshare.install "macos-caches.yaml"', (self.assets / "findo.rb").read_text())
        self.assertIn('def post_install', (self.assets / "findo.rb").read_text())

    def test_rule_seed_failure_preserves_working_binary_and_reports_retry(self):
        result = self.install(FIXTURE_RULE_FAIL="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("findo rule update", result.stderr)
        self.assertTrue(os.access(self.destination / "findo", os.X_OK))

    def test_explicit_version_skips_latest_lookup(self):
        result = self.install(FINDO_VERSION="0.8.0")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("/latest", (self.root / "requests.log").read_text())

    def test_corrupt_archive_preserves_existing_installation(self):
        with (self.assets / "findo_darwin_arm64.tar.gz").open("ab") as output:
            output.write(b"corrupt")
        result = self.install()
        self.unchanged(result)
        self.assertIn("SHA-256 mismatch", result.stderr)

    def test_missing_and_duplicate_checksum_are_rejected(self):
        checksums = self.assets / "SHA256SUMS"
        valid = checksums.read_text()
        for content in ("", valid + valid):
            checksums.write_text(content)
            self.unchanged(self.install())

    def test_binary_version_must_match_the_tag(self):
        archive(self.assets / "findo_darwin_arm64.tar.gz", version="9.9.9")
        generate(self.assets, "ygcaicn/findo", "v0.8.0")
        result = self.install()
        self.unchanged(result)
        self.assertIn("binary version", result.stderr)

    def test_missing_asset_preserves_existing_installation(self):
        (self.assets / "findo_darwin_arm64.tar.gz").unlink()
        self.unchanged(self.install())

    def test_pre_release_can_be_installed_by_explicit_tag(self):
        for architecture in ("arm64", "amd64"):
            archive(self.assets / f"findo_darwin_{architecture}.tar.gz", version="0.9.0-rc.1")
        generate(self.assets, "ygcaicn/findo", "v0.9.0-rc.1")
        result = self.install(FIXTURE_TAG="v0.9.0-rc.1", FINDO_VERSION="v0.9.0-rc.1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("findo 0.9.0-rc.1", result.stdout)

    def test_directory_at_installation_target_is_preserved(self):
        target = self.destination / "findo"
        target.unlink()
        target.mkdir()
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("target is a directory", result.stderr)
        self.assertEqual(list(target.iterdir()), [])

    def test_unsupported_platform_and_invalid_inputs(self):
        for changes in (
            {"FIXTURE_OS": "Linux"}, {"FIXTURE_ARCH": "riscv64"},
            {"FIXTURE_MACOS": "13.7"}, {"FINDO_VERSION": "../bad"},
            {"FINDO_REPOSITORY": "owner/repo/extra"},
            {"FINDO_REPOSITORY": "../repo"}, {"FINDO_INSTALL_DIR": "relative"},
        ):
            with self.subTest(changes=changes):
                self.unchanged(self.install(**changes))

    def test_formula_uses_the_actual_archive_checksums(self):
        formula = (self.assets / "findo.rb").read_text()
        for architecture in ("arm64", "amd64"):
            path = self.assets / f"findo_darwin_{architecture}.tar.gz"
            self.assertIn(hashlib.sha256(path.read_bytes()).hexdigest(), formula)
            self.assertIn(f"/v0.8.0/{path.name}", formula)
        self.assertIn('license "MIT"', formula)

    def test_metadata_rejects_invalid_tags_and_archive_members(self):
        for repository, tag in (("bad/repo/extra", "v0.8.0"), ("owner/repo", "vbad")):
            with self.assertRaises(ValueError):
                generate(self.assets, repository, tag)
        with tarfile.open(self.assets / "findo_darwin_arm64.tar.gz", "w:gz") as output:
            link = tarfile.TarInfo("findo")
            link.type = tarfile.SYMTYPE
            link.linkname = "/bin/sh"
            output.addfile(link)
        with self.assertRaises(ValueError):
            generate(self.assets, "ygcaicn/findo", "v0.8.0")


if __name__ == "__main__":
    unittest.main()
