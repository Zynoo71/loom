package text

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const maxZstdWindowBytes = 8 << 20

type unsupportedEncoding string

func (e unsupportedEncoding) Error() string {
	return fmt.Sprintf("Content-Encoding %q is not supported: send the body as is, or in one layer of gzip or zstd", string(e))
}

// TypeSafe's SDKs send bodies of 1 KiB or more in zstd, as its API takes them, and gzip too (checked 2026-10-15).
// The size limit holds both before and after decompression.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	limited := http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var body io.Reader = limited
	switch encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))); encoding {
	case "", "identity":
	case "gzip", "x-gzip":
		gzipReader, err := gzip.NewReader(limited)
		if err != nil {
			return nil, err
		}
		body = gzipReader
	case "zstd":
		zstdReader, err := zstd.NewReader(limited, zstd.WithDecoderMaxWindow(maxZstdWindowBytes), zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		defer zstdReader.Close()
		body = zstdReader
	default:
		return nil, unsupportedEncoding(encoding)
	}
	decompressed, err := io.ReadAll(io.LimitReader(body, maxRequestBodyBytes+1))
	if err == nil && len(decompressed) > maxRequestBodyBytes {
		err = &http.MaxBytesError{Limit: maxRequestBodyBytes}
	}
	return decompressed, err
}

// TypeSafe's own request headers change what it does: TypeSafe-Danger-Zone-Long-Context raises its context limits.
func copyTypeSafeHeaders(dst, src http.Header) {
	for name, values := range src {
		if strings.HasPrefix(strings.ToLower(name), "typesafe-") {
			dst[name] = values
		}
	}
}
