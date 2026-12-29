package pii

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var processorInfo = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetLogicalProcessorInformationEx")

var windowsCoreRecords = func() []byte {
	if processorInfo.Find() != nil {
		return nil
	}
	var size uint32
	_, _, err := processorInfo.Call(relationProcessorCore, 0, uintptr(unsafe.Pointer(&size)))
	if err != windows.ERROR_INSUFFICIENT_BUFFER || size == 0 {
		return nil
	}
	b := make([]byte, size)
	ok, _, _ := processorInfo.Call(relationProcessorCore, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || size > uint32(len(b)) {
		return nil
	}
	return b[:size]
}
