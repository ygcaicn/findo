#!/usr/bin/env python3
"""Example hooks: recheck Chrome and preserve per-entry recovery context.

Naming and recursive query views are handled in-process. This process
is invoked only for a user-requested file operation. It never deletes entries;
findo performs the move to Trash and native restore.
"""

import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import time


def verify_candidate(entry):
    path = Path(entry["path"])
    if not path.is_absolute() or path.is_symlink():
        raise ValueError("Target must be an absolute, non-symlink path")
    info = path.stat()
    home = Path.home().resolve()
    try:
        parts = path.relative_to(home / "Library/Caches/Google").parts
    except ValueError:
        parts = ()
    inside_cache_data = any(
        parts[index:index + 2] == ("Cache", "Cache_Data")
        for index in range(1, len(parts) - 2)
    )
    if (parts and parts[0].startswith("Chrome") and inside_cache_data
            and entry["type"] == "file" and stat.S_ISREG(info.st_mode)
            and time.time() - info.st_mtime > 7 * 86400):
        return path, info
    raise ValueError("Target no longer satisfies this example's selection policy")


def verify_chrome_idle():
    if sys.platform != "darwin":
        raise RuntimeError("This example requires macOS")
    result = subprocess.run(
        ["/usr/bin/pgrep", "-f", r"/Google Chrome[^/]*\.app/Contents/"],
        stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=1,
    )
    if result.returncode == 0:
        raise RuntimeError("Chrome is running; quit it before cleaning these entries")
    if result.returncode != 1:
        raise RuntimeError("Chrome process state is unknown")


def run(request):
    if request.get("version") != 1:
        raise ValueError("Unsupported hook protocol")
    storage = Path(request["storage_dir"])
    if not storage.is_absolute() or storage.is_symlink() or not storage.is_dir():
        raise ValueError("Missing private entry storage")
    record_file = storage / "context.json"
    operation = request["operation"]
    if operation == "before_trash":
        path, info = verify_candidate(request["entry"])
        verify_chrome_idle()
        # Store context, then allow findo to perform its native Trash move.
        # A hook that additionally cleans a sidecar can put its backup here.
        with record_file.open("x", encoding="utf-8") as stream:
            json.dump({"path": str(path), "type": request["entry"]["type"],
                       "mode": stat.S_IMODE(info.st_mode)}, stream)
            stream.flush()
            os.fsync(stream.fileno())
        return {"allow": True, "state": {"record": "context.json"}}
    if operation == "after_undo_trash":
        with record_file.open(encoding="utf-8") as stream:
            context = json.load(stream)
        path = Path(request["entry"]["path"])
        if str(path) != context["path"] or path.is_symlink() or not path.exists():
            raise ValueError("Restored entry does not match the saved operation")
        # Extra recovery actions would read their backups from this same
        # directory. findo cleans the storage after successful undo commits.
        return {}
    raise ValueError("Unknown hook operation")


if __name__ == "__main__":
    request = json.load(sys.stdin)
    try:
        print(json.dumps(run(request), ensure_ascii=False))
    except Exception as error:
        if request.get("operation") == "before_trash":
            print(json.dumps({"allow": False, "reason": str(error)}, ensure_ascii=False))
        else:
            print(str(error), file=sys.stderr)
            sys.exit(1)
