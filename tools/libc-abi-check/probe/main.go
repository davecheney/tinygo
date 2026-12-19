package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"
)

func main() {
	fi, _ := os.Stat("/")
	u, _ := user.Current()
	m, _ := filepath.Glob("*")
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	h, _ := os.Hostname()
	wd, _ := os.Getwd()
	fmt.Println(fi, u, m, time.Now(), syscall.Getpagesize(), os.Getpid(), exec.Command("true").Run(), h, wd, os.Getenv("X"), os.Environ())
	ents, _ := os.ReadDir(".")
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	fmt.Println(len(ents), ms.HeapInuse)
	platform()
	debug.SetGCPercent(50)
	time.Sleep(time.Millisecond)
	os.Exit(0)
}
