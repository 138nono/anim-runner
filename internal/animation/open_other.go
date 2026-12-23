//go:build !unix

package animation

import (
	"errors"
	"os"
)

func openRegularFileNonBlocking(path string) (*os.File, os.FileInfo, error) {
	preInfo, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if preInfo.IsDir() {
		return nil, preInfo, nil
	}
	if !preInfo.Mode().IsRegular() {
		return nil, preInfo, nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		_ = f.Close()
		return nil, info, errors.New("path is not a regular file")
	}
	return f, info, nil
}
