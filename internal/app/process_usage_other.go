//go:build !darwin || !cgo

package app

func platformProcessUsage() processUsageSample { return processUsageSample{} }
