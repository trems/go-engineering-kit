package app

import (
	"os"
)

func openFile(name string) (*os.File, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, &os.PathError{Op: "count", Path: name, Err: err}
	}
	return f, nil
}
