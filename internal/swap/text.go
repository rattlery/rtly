package swap

import (
	"bytes"
	"errors"
)

var ErrUTF16 = errors.New("it is UTF-16, so save the file as UTF-8")

// Text drops the UTF-8 byte order mark that some Windows editors write.
func Text(data []byte) ([]byte, error) {
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		return nil, ErrUTF16
	}

	return bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), nil
}
