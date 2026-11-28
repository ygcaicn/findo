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
	Secure      bool
}

func nativeFileOperation(requests []nativeMoveRequest, restore bool) ([]byte, error) {
	type rawRequest struct {
		Source      []byte `json:"source_bytes"`
		Destination []byte `json:"destination_bytes,omitempty"`
		Secure      bool   `json:"secure,omitempty"`
	}
	wire := make([]rawRequest, 0, len(requests))
	for _, request := range requests {
		wire = append(wire, rawRequest{[]byte(request.Source), []byte(request.Destination), request.Secure})
	}
	data, err := json.Marshal(wire)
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
