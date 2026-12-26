package core

import (
	"io"
	"os"
	"path/filepath"
)

// ReadFile uses the same bounded read for a CLI upload and a rooted server import.
func ReadFile(open func(string) (*os.File, error), path string, remaining int) (Attachment, error) {
	f, e := open(path)
	if e != nil {
		return Attachment{}, Invalid
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Size() > int64(remaining) {
		return Attachment{}, Invalid
	}
	data, e := io.ReadAll(io.LimitReader(f, int64(remaining)+1))
	if e != nil || len(data) > remaining {
		return Attachment{}, Invalid
	}
	return Attachment{Name: filepath.Base(path), Data: data}, nil
}
