package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/Zynoo71/loom/internal/provider"
)

const MaxIconBytes = 1 << 20

const svgContentType = "image/svg+xml"

var extensionByContentType = map[string]string{
	"image/png":    ".png",
	"image/jpeg":   ".jpg",
	"image/webp":   ".webp",
	"image/gif":    ".gif",
	svgContentType: ".svg",
}

// SaveIcon names the file by its content, so the same image saved twice is one file, and returns the value for a
// provider's "icon" (icons/<file>).
func (s *Store) SaveIcon(data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxIconBytes {
		return "", fmt.Errorf("an icon must be 1 byte to %d KiB, not %d bytes", MaxIconBytes>>10, len(data))
	}
	extension, isSupported := extensionByContentType[sniffIconContentType(data)]
	if !isSupported {
		return "", errors.New("an icon must be a PNG, JPEG, WebP, GIF or SVG image")
	}
	fileName := shortContentHash(data) + extension
	iconsDirectory := filepath.Join(filepath.Dir(s.providersPath), "icons")
	if err := os.MkdirAll(iconsDirectory, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(iconsDirectory, fileName)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		if err := WriteAtomic(path, data, 0o644); err != nil {
			return "", err
		}
	}
	return "icons/" + fileName, nil
}

func (s *Store) IconPath(fileName string) (string, error) {
	if !provider.IconFilePattern.MatchString("icons/" + fileName) {
		return "", fs.ErrNotExist
	}
	return filepath.Join(filepath.Dir(s.providersPath), "icons", fileName), nil
}

const svgRootSearchBytes = 1024

// http.DetectContentType sees SVG as text, so SVG is recognised by its root element.
func sniffIconContentType(data []byte) string {
	if sniffed := http.DetectContentType(data); sniffed != "text/xml; charset=utf-8" && sniffed != "text/plain; charset=utf-8" {
		return sniffed
	}
	head := data[:min(len(data), svgRootSearchBytes)]
	if bytes.Contains(head, []byte("<svg")) {
		return svgContentType
	}
	return ""
}
