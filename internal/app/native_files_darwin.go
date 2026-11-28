//go:build darwin && cgo

package app

/*
#include <stdlib.h>
#include "native_files.h"
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"unsafe"
)

type nativeMoveRequest struct {
	Source      string `json:"source"`
	Destination string `json:"destination,omitempty"`
}

func nativeFileOperation(requests []nativeMoveRequest, restore bool) ([]byte, error) {
	data, err := json.Marshal(requests)
	if err != nil {
		return nil, err
	}
	input := C.CString(string(data))
	defer C.free(unsafe.Pointer(input))
	var output *C.char
	if restore {
		output = C.FCRestoreFilesJSON(input)
	} else {
		output = C.FCTrashFilesJSON(input)
	}
	if output == nil {
		return nil, fmt.Errorf("%s", tr("无法读取系统文件操作结果"))
	}
	defer C.free(unsafe.Pointer(output))
	return []byte(C.GoString(output)), nil
}
