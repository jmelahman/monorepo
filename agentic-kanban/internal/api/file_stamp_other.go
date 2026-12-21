//go:build !linux

package api

import "os"

func statTicketFile(path, _ string) (fileStamp, bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return fileStamp{}, false
	}
	return stampOf(fi), true
}
