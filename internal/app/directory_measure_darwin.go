//go:build darwin && cgo

package app

/*
#include <stdlib.h>
#include "directory_measure.h"
*/
import "C"

import (
	"context"
	"os"
	"syscall"
	"time"
	"unsafe"
)

func measureDirectoryNative(ctx context.Context, root string, cached map[string]directorySize, emit func(string, directorySize)) (directorySize, error) {
	path := C.CString(root)
	defer C.free(unsafe.Pointer(path))
	var code C.int
	walk := C.FindoSizeOpen(path, &code)
	if walk == nil {
		return directorySize{}, &os.PathError{Op: "fts_open", Path: root, Err: syscall.Errno(code)}
	}
	defer C.FindoSizeClose(walk)
	var total directorySize
	var event C.FindoSizeEvent
	// Only earlier walks can provide reusable subtrees. Totals emitted during
	// this walk will not be encountered again in a physical traversal.
	reuse := len(cached) > 0
	for {
		if err := ctx.Err(); err != nil {
			return directorySize{}, err
		}
		switch C.FindoSizeNext(walk, &event) {
		case C.FINDO_SIZE_DONE:
			return total, nil
		case C.FINDO_SIZE_YIELD:
			continue
		case C.FINDO_SIZE_ENTER:
			if !reuse {
				continue
			}
			if known, ok := cached[C.GoString(event.path)]; ok {
				if code := C.FindoSizeSkip(walk, C.int64_t(known.size), C.int64_t(known.modified.Unix()), C.int64_t(known.modified.Nanosecond())); code != 0 {
					return directorySize{}, &os.PathError{Op: "fts_set", Path: C.GoString(event.path), Err: syscall.Errno(code)}
				}
			}
		case C.FINDO_SIZE_TOTAL:
			total = directorySize{size: int64(event.size), modified: time.Unix(int64(event.seconds), int64(event.nanos))}
			if emit != nil {
				emit(C.GoString(event.path), total)
			}
		default:
			return directorySize{}, &os.PathError{Op: "fts_read", Path: C.GoString(event.path), Err: syscall.Errno(event.error)}
		}
	}
}
