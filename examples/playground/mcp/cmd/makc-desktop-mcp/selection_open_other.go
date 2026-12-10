//go:build !unix

package main

import "os"

// On Windows, os.Stat obtains the file ID lazily. It is not a pinned identity.
const compareSelectionIdentity = false

func openSelectionFile(path string) (*os.File, error) {
	return os.Open(path)
}
