//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Cocoa -framework Quartz -framework AVKit -framework AVFoundation
#include <stdlib.h>
#include "native_preview.h"
*/
import "C"

import (
	"bufio"
	"os"
	"runtime"
	"time"
	"unsafe"
)

const nativePreviewSupported = true

func init() {
	if len(os.Args) != 2 || os.Args[1] != nativePreviewFlag {
		return
	}
	// Go runs package initialization on the initial OS thread. AppKit's run
	// loop stays here; stdin is decoded on a separate Go goroutine.
	runtime.LockOSThread()
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		for scanner.Scan() {
			message := C.CString(scanner.Text())
			C.FCPreviewRequest(message)
			C.free(unsafe.Pointer(message))
		}
		C.FCPreviewStop()
		// The parent can exit before its own timeout runs. A stuck AppKit
		// plugin must not leave an orphaned preview after stdin closes.
		time.AfterFunc(3*time.Second, func() { os.Exit(0) })
	}()
	os.Exit(int(C.FCPreviewRun()))
}
