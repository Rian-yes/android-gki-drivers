//go:build linux

package main

import (
	"syscall"
	"unsafe"
)

const (
	pollIn  int16 = 0x0001
	pollErr int16 = 0x0008
	pollHup int16 = 0x0010
)

type pollFD struct {
	fd      int32
	events  int16
	revents int16
}

func linuxPoll(fds []pollFD, timeoutMs int) (int, error) {
	var ptr unsafe.Pointer
	if len(fds) > 0 {
		ptr = unsafe.Pointer(&fds[0])
	}
	var tsPtr unsafe.Pointer
	if timeoutMs >= 0 {
		ts := syscall.Timespec{
			Sec:  int64(timeoutMs / 1000),
			Nsec: int64((timeoutMs % 1000) * 1_000_000),
		}
		tsPtr = unsafe.Pointer(&ts)
	}
	r1, _, errno := syscall.Syscall6(
		syscall.SYS_PPOLL,
		uintptr(ptr),
		uintptr(len(fds)),
		uintptr(tsPtr),
		0,
		0,
		0,
	)
	if errno != 0 {
		return int(r1), errno
	}
	return int(r1), nil
}
