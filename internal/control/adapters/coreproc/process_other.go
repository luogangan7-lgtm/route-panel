//go:build !linux

package coreproc

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("core process management requires Linux")

func Check(context.Context, Spec) error { return errUnsupported }

func Start(context.Context, Spec) (*Process, error) { return nil, errUnsupported }
