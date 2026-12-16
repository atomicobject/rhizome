package confidential

import (
	"bufio"
	"bytes"
	"errors"
	"io"
)

func readBoundedLine(reader *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	var line []byte
	for {
		frag, err := reader.ReadSlice('\n')
		if len(line)+len(frag) > maxBytes {
			return nil, false, ErrMessageTooLong
		}
		if err == nil {
			if len(line) == 0 {
				line = bytes.Clone(frag)
			} else {
				line = append(line, frag...)
			}
			line = bytes.TrimSuffix(line, []byte{'\n'})
			line = bytes.TrimSuffix(line, []byte{'\r'})
			if len(line) == 0 {
				return nil, false, ErrMalformedFrame
			}
			return line, false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			line = append(line, frag...)
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line) == 0 && len(frag) == 0 {
				return nil, true, nil
			}
			return nil, false, ErrMalformedFrame
		}
		return nil, false, err
	}
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
