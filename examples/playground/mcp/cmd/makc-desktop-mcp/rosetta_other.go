//go:build !darwin || !amd64

package main

func runningUnderRosetta() bool { return false }
