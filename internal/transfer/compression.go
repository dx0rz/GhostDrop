package transfer

import (
	"io"

	"github.com/klauspost/compress/zstd"
)

func wrapCompressionReader(r io.Reader, compression string) (io.ReadCloser, error) {
	switch compression {
	case "", "identity":
		return io.NopCloser(r), nil
	case "zstd":
		dec, err := zstd.NewReader(r)
		if err != nil {
			return nil, err
		}
		return dec.IOReadCloser(), nil
	default:
		return io.NopCloser(r), nil
	}
}
