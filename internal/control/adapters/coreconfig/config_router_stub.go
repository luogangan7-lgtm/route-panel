//go:build !routepanel_router

package coreconfig

import "errors"

func compileV2(root object, token string) (Bundle, error) {
	return Bundle{}, errors.New("invalid profile header")
}
