//go:build !linux

package sys

func StripACL(string) error { return nil }

func HasACL(string) bool { return false }
