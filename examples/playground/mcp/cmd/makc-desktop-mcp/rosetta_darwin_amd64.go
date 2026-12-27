package main

import "golang.org/x/sys/unix"

func runningUnderRosetta() bool {
	translated, err := unix.SysctlUint32("sysctl.proc_translated")
	return err == nil && translated == 1
}
