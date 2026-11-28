//go:build darwin && cgo

package app

/*
#cgo LDFLAGS: -framework CoreServices
#include <stdlib.h>
#include "native_watch.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

const nativeWatchSupported = true

type darwinWatch struct{ handle *C.FCFileWatcher }

func newNativeWatch(roots []string) (nativeWatch, error) {
	return newNativeWatchFrom(roots, ^uint64(0), false)
}

func newNativeWatchFrom(roots []string, since uint64, ignoreSelf bool) (nativeWatch, error) {
	data, err := json.Marshal(roots)
	if err != nil {
		return nil, err
	}
	input := C.CString(string(data))
	defer C.free(unsafe.Pointer(input))
	ignore := C.int(0)
	if ignoreSelf {
		ignore = 1
	}
	handle := C.FCWatchCreateSince(input, C.uint64_t(since), ignore)
	if handle == nil {
		return nil, fmt.Errorf("FSEventStreamStart failed")
	}
	return &darwinWatch{handle: handle}, nil
}

func (watch *darwinWatch) poll() (fileChanges, error) {
	var changes fileChanges
	output := C.FCWatchPoll(watch.handle)
	if output == nil {
		return changes, nil
	}
	defer C.free(unsafe.Pointer(output))
	err := json.Unmarshal([]byte(C.GoString(output)), &changes)
	return changes, err
}

func (watch *darwinWatch) close() { C.FCWatchClose(watch.handle) }

func currentWatchEventID() uint64 { return uint64(C.FCWatchCurrentID()) }
func nativeIndexHostID() string {
	value := C.FCWatchHostID()
	if value == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}
func nativeIndexVolumeID(path string) string {
	input := C.CString(path)
	defer C.free(unsafe.Pointer(input))
	value := C.FCWatchVolumeID(input)
	if value == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}
