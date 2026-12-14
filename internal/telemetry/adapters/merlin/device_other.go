//go:build !linux

package merlin

import "context"

func InitPage() bool      { return false }
func LockInstall() bool   { return false }
func RemovePage() bool    { return false }
func PrepareViewer() bool { return false }
func CheckViewer() bool   { return false }

func Reply(context.Context, string) string { return "rp1.version" }
