#!/usr/bin/env python3
"""Example findo resolver: discover Darwin caches and identify installed apps.

Uses only Python's standard library and macOS system tools. No cache is changed.
Unknown bundle IDs remain unknown; embedded helpers are linked by bundle paths.
"""

import json
import subprocess
import sys
from pathlib import Path


# argv carries the directory name as data, never as JavaScript source.
APP_LOOKUP = r'''
ObjC.import("AppKit");
function text(value) {
    return value && !value.isNil() ? ObjC.unwrap(value) : "";
}
function run(argv) {
    var id = argv[0];
    var url = $.NSWorkspace.sharedWorkspace.URLForApplicationWithBundleIdentifier(id);
    if (!url || url.isNil()) return "{}";
    url = url.URLByResolvingSymlinksInPath;
    var matched = $.NSBundle.bundleWithURL(url);
    if (!matched || matched.isNil() || text(matched.bundleIdentifier) !== id) return "{}";
    var owner = matched;
    for (var parent = url.URLByDeletingLastPathComponent;
         text(parent.path) !== "/";
         parent = parent.URLByDeletingLastPathComponent) {
        if (text(parent.pathExtension) !== "app") continue;
        var bundle = $.NSBundle.bundleWithURL(parent);
        if (bundle && !bundle.isNil() && text(bundle.bundleIdentifier)) owner = bundle;
    }
    var info = owner.infoDictionary;
    return JSON.stringify({
        app_name: text(info.objectForKey("CFBundleDisplayName")) ||
                  text(info.objectForKey("CFBundleName")) || text(owner.bundleURL.lastPathComponent),
        app_bundle_id: text(owner.bundleIdentifier),
        app_path: text(owner.bundlePath),
        matched_bundle_path: text(url.path),
        app_status: "identified",
        evidence: text(owner.bundlePath) === text(url.path) ? "bundle-id" : "embedded-bundle-id"
    });
}
'''


def cache_root():
    if sys.platform != "darwin":
        raise RuntimeError("This resolver requires macOS")
    result = subprocess.run(
        ["/usr/bin/getconf", "DARWIN_USER_CACHE_DIR"],
        check=True, capture_output=True, text=True, timeout=2,
    )
    path = Path(result.stdout.strip())
    if not path.is_absolute() or not path.is_dir():
        raise RuntimeError("getconf did not return an existing absolute cache directory")
    return path.resolve()


def resolve(request):
    if request.get("version") != 1:
        raise ValueError("Unsupported protocol version")
    root = cache_root()
    if request["operation"] == "roots":
        return {"paths": [str(root)]}
    if request["operation"] != "metadata":
        raise ValueError("Unsupported operation")

    values = {"app_status": "unknown", "evidence": "unresolved"}
    path = Path(request["entry"]["path"]).resolve()
    try:
        relative = path.relative_to(root)
    except ValueError:
        return {"values": values}
    if not relative.parts:
        return {"values": values}

    candidate = relative.parts[0]
    values["cache_id"] = candidate
    values["cache_path"] = str(root / candidate)
    result = subprocess.run(
        ["/usr/bin/osascript", "-l", "JavaScript", "-e", APP_LOOKUP, candidate],
        check=True, capture_output=True, text=True, timeout=2,
    )
    owner = json.loads(result.stdout)
    if owner:
        values.update(owner)
        values["cache_bundle_id"] = candidate
    return {"values": values}


if __name__ == "__main__":
    try:
        print(json.dumps(resolve(json.load(sys.stdin)), ensure_ascii=False))
    except Exception as error:
        print(str(error), file=sys.stderr)
        sys.exit(1)
