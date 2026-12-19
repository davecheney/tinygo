package main

import (
	"fmt"
	"syscall"
)

func platform() {
	var ru syscall.Rusage
	var rl syscall.Rlimit
	var fs syscall.Statfs_t
	var tv syscall.Timeval
	fmt.Println(syscall.Getrusage(0, &ru), syscall.Getrlimit(0, &rl), syscall.Statfs("/", &fs), syscall.Gettimeofday(&tv))
	kq, _ := syscall.Kqueue()
	ev := make([]syscall.Kevent_t, 1)
	fmt.Println(syscall.Kevent(kq, nil, ev, nil))
}
