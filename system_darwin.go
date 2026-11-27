//go:build darwin

package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
)

// Foundation uses the native Trash operation, including Finder's Put Back
// metadata. JXA ships with macOS, so the Go binary needs no helper installation,
// cgo, or permission to automate Finder. Paths are argv values, never source.
const trashScript = `ObjC.import("Foundation");
function run(argv) {
    return JSON.stringify(argv.map(function(path) {
        try {
            var error = Ref();
            var url = $.NSURL.fileURLWithPath(path);
            var ok = $.NSFileManager.defaultManager.trashItemAtURLResultingItemURLError(url, null, error);
            return {
                ok: Boolean(ok),
                error: ok ? "" : ObjC.unwrap(error[0].localizedDescription)
            };
        } catch (error) {
            return {ok: false, error: String(error)};
        }
    }));
}`

func systemTrash(paths []string) trashResult {
	args := append([]string{"-l", "JavaScript", "-e", trashScript, "--"}, paths...)
	output, err := exec.Command("/usr/bin/osascript", args...).Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			err = commandError(err, exitErr.Stderr)
		}
		return failedBatch(paths, err)
	}
	return decodeTrashResult(paths, output)
}

func decodeTrashResult(paths []string, output []byte) trashResult {
	var records []struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(output, &records); err != nil {
		return failedBatch(paths, fmt.Errorf("无法读取废纸篓操作结果，请重新扫描核实：%w", err))
	}
	if len(records) != len(paths) {
		return failedBatch(paths, fmt.Errorf("废纸篓操作结果不完整，请重新扫描核实"))
	}
	var result trashResult
	for index, record := range records {
		if record.OK {
			result.removed = append(result.removed, paths[index])
		} else {
			detail := record.Error
			if detail == "" {
				detail = "系统未能移入废纸篓"
			}
			result.failures = append(result.failures, fileFailure{paths[index], fmt.Errorf("%s", detail)})
		}
	}
	return result
}

func failedBatch(paths []string, err error) trashResult {
	var result trashResult
	for _, path := range paths {
		result.failures = append(result.failures, fileFailure{path, err})
	}
	return result
}
