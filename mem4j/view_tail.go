package main

import (
	"bytes"
	"errors"
	"io"
	"os"
)

type lineTailer struct {
	path   string
	offset int64
}

func newLineTailer(path string) *lineTailer {
	return &lineTailer{path: path}
}

// readAppendedLines checks file size and reads only complete newline-terminated
// lines appended since the last read. If the file shrank or was recreated, reset
// is returned as true and reading restarts from byte 0.
func (t *lineTailer) readAppendedLines() (lines []string, reset bool, err error) {
	if t.path == "" {
		return nil, false, nil
	}
	info, err := os.Stat(t.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	size := info.Size()
	if size < t.offset {
		t.offset = 0
		reset = true
	}
	if size == t.offset {
		return nil, reset, nil
	}

	f, err := os.Open(t.path)
	if err != nil {
		return nil, reset, err
	}
	defer f.Close()

	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil, reset, err
	}
	chunk := make([]byte, size-t.offset)
	n, err := io.ReadFull(f, chunk)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, reset, err
	}
	chunk = chunk[:n]
	lastNL := bytes.LastIndexByte(chunk, '\n')
	if lastNL < 0 {
		return nil, reset, nil
	}
	complete := chunk[:lastNL+1]
	t.offset += int64(len(complete))

	for _, raw := range bytes.Split(complete[:len(complete)-1], []byte{'\n'}) {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) > 0 {
			lines = append(lines, string(trimmed))
		}
	}
	return lines, reset, nil
}
