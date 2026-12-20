//go:build !linux

package main

import (
	"errors"
	"os"
)

const largeBuildMappingSupported = false

func mapStagedBuild(*os.File, int64) ([]byte, func(), error) {
	return nil, func() {}, errors.ErrUnsupported
}
