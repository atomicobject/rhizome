package confidential

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func readBoundedLine(reader *bufio.Reader, maxBytes int) ([]byte, bool, error) {
	var line []byte
	for {
		frag, err := reader.ReadSlice('\n')
		if len(line)+len(frag) > maxBytes {
			return nil, false, readerwire.ErrMessageTooLong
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
				return nil, false, readerwire.ErrMalformedFrame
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
			return nil, false, readerwire.ErrMalformedFrame
		}
		return nil, false, err
	}
}

func readFrameLength(r io.Reader) (uint32, bool, error) {
	var hdr [4]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return 0, true, nil
		}
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return 0, false, readerwire.ErrMalformedFrame
		}
		return 0, false, err
	}
	return binary.BigEndian.Uint32(hdr[:]), false, nil
}

func readBoundedFrame(r io.Reader, maxBytes uint32) ([]byte, bool, error) {
	length, eof, err := readFrameLength(r)
	if err != nil || eof {
		return nil, eof, err
	}
	if length == 0 {
		return nil, false, readerwire.ErrMalformedFrame
	}
	if length > maxBytes {
		return nil, false, readerwire.ErrMessageTooLong
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, false, readerwire.ErrMalformedFrame
		}
		return nil, false, err
	}
	return buf, false, nil
}

func writeFramed(w io.Writer, payload []byte) error {
	if len(payload) == 0 || uint64(len(payload)) > uint64(^uint32(0)) {
		return readerwire.ErrInvalidInput
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(payload)))
	if err := writeAll(w, hdr[:]); err != nil {
		return err
	}
	return writeAll(w, payload)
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
