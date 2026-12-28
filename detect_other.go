//go:build !windows && !darwin && !linux

package main

const localDetectSupported = false

func listJavaProcs() []javaProc              { return nil }
func inspectProcess(int32) (procInfo, bool)  { return procInfo{}, false }
func gameConns([]int32) map[int32][]gameConn { return nil }
