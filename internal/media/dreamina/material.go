package dreamina

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/upstream"
)

// The CLI only takes local paths, so Loom writes every input to disk.
const maxInputBytes = 100 << 20

const (
	inputFileMode = 0o600
	dataURIScheme = "data:"
	base64Marker  = ";base64"
)

// writeInputFile writes one input (data: URI or http(s) URL) into dir and returns its path. The CLI tells file
// types apart by extension, so the extension comes from the MIME type.
func (b *Backend) writeInputFile(ctx context.Context, ref media.Reference, dir, baseName, param string) (string, error) {
	switch {
	case strings.HasPrefix(ref.URL, dataURIScheme):
		return writeDataURI(ref.URL, dir, baseName, param)
	case strings.HasPrefix(ref.URL, "http://"), strings.HasPrefix(ref.URL, "https://"):
		return b.download(ctx, ref.URL, dir, baseName, param)
	}
	return "", &media.BadRequestError{Param: param, Message: param + ": must be an http(s) URL or a data: URI"}
}

func writeDataURI(dataURI, dir, baseName, param string) (string, error) {
	mediaType, payload, hasPayload := strings.Cut(strings.TrimPrefix(dataURI, dataURIScheme), ",")
	if !hasPayload {
		return "", &media.BadRequestError{Param: param, Message: param + ": data URI has no payload"}
	}
	var content []byte
	var err error
	if strings.HasSuffix(mediaType, base64Marker) {
		content, err = base64.StdEncoding.DecodeString(payload)
	} else {
		var unescaped string
		unescaped, err = url.PathUnescape(payload)
		content = []byte(unescaped)
	}
	if err != nil {
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: cannot decode data URI: %v", param, err)}
	}
	if len(content) > maxInputBytes {
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: %d bytes exceeds the %d MiB limit", param, len(content), maxInputBytes>>20)}
	}
	path := filepath.Join(dir, baseName+extensionFor(strings.TrimSuffix(mediaType, base64Marker)))
	return path, os.WriteFile(path, content, inputFileMode)
}

func (b *Backend) download(ctx context.Context, link, dir, baseName, param string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: bad URL: %v", param, err)}
	}
	response, err := b.fetchClient.Do(request)
	if err != nil {
		if blocked, ok := upstream.IsBlocked(err); ok {
			return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: %v", param, blocked)}
		}
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: cannot fetch %s: %v", param, link, err)}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: fetching %s returned HTTP %d", param, link, response.StatusCode)}
	}
	path := filepath.Join(dir, baseName+extensionFor(response.Header.Get("Content-Type")))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, inputFileMode)
	if err != nil {
		return "", err
	}
	defer file.Close()
	// One byte past the limit tells a file that is too large from one that is exactly at it.
	writtenBytes, err := io.Copy(file, io.LimitReader(response.Body, maxInputBytes+1))
	if err != nil {
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: download interrupted: %v", param, err)}
	}
	if writtenBytes > maxInputBytes {
		return "", &media.BadRequestError{Param: param, Message: fmt.Sprintf("%s: exceeds the %d MiB limit", param, maxInputBytes>>20)}
	}
	return path, nil
}

func extensionFor(contentType string) string {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "audio/mpeg":
		return ".mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	}
	switch {
	case strings.HasPrefix(mediaType, "video/"):
		return ".mp4"
	case strings.HasPrefix(mediaType, "audio/"):
		return ".mp3"
	}
	return ".png"
}
