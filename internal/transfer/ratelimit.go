package transfer

import (
	"io"
	"time"
)

type rateLimitedReader struct {
	r         io.Reader
	bytesPS   int64
	bytesRead int64
	start     time.Time
}

func newRateLimitedReader(r io.Reader, mbps int) io.Reader {
	if mbps <= 0 {
		return r
	}
	return &rateLimitedReader{r: r, bytesPS: int64(mbps) * 1024 * 1024, start: time.Now()}
}

func (r *rateLimitedReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.bytesRead += int64(n)
		elapsed := time.Since(r.start)
		should := time.Duration(float64(r.bytesRead)/float64(r.bytesPS)*float64(time.Second))
		if should > elapsed {
			time.Sleep(should - elapsed)
		}
	}
	return n, err
}
