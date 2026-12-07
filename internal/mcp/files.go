package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/media"
	"github.com/Zynoo71/loom/internal/upstream"
)

// A caller's links may name public addresses only; an upstream's links are trusted as its base URL is.
var (
	referenceFetchClient = upstream.PublicFetchClient
	outputFetchClient    = upstream.Client
)

const (
	maxReferenceBytes = 100 << 20
	referenceTimeout  = time.Minute
	maxOutputBytes    = 2 << 30
	outputTimeout     = 30 * time.Minute
	contentSniffBytes = 512
	unknownExtension  = ".bin"
)

var extensionByContentType = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif",
	"video/mp4": ".mp4", "video/webm": ".webm", "video/quicktime": ".mov",
}

func isLink(source string) bool {
	return strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://")
}

func isDataURI(source string) bool { return strings.HasPrefix(source, "data:") }

func readSource(ctx context.Context, from caller, source string) (media.EditImage, error) {
	switch {
	case isDataURI(source):
		return decodeDataURI(source)
	case isLink(source):
		return fetchReference(ctx, source)
	}
	path, err := localPath(from, source)
	if err != nil {
		return media.EditImage{}, err
	}
	content, err := readLocalFile(path)
	if err != nil {
		return media.EditImage{}, err
	}
	return media.EditImage{Name: filepath.Base(path), ContentType: contentTypeOf(path, content), Data: content}, nil
}

func sourceAsLinkOrDataURI(from caller, source string) (string, error) {
	if isLink(source) || isDataURI(source) {
		return source, nil
	}
	path, err := localPath(from, source)
	if err != nil {
		return "", err
	}
	content, err := readLocalFile(path)
	if err != nil {
		return "", err
	}
	return "data:" + contentTypeOf(path, content) + ";base64," + base64.StdEncoding.EncodeToString(content), nil
}

func localPath(from caller, source string) (string, error) {
	path := source
	if fileURL, err := url.Parse(source); err == nil && fileURL.Scheme == "file" {
		path = fileURL.Path
	}
	switch {
	case !from.mayNameItsFiles:
		return "", fmt.Errorf("%q: a file path works only for a client on the machine Loom runs on; give a link or a data: URI", source)
	case !filepath.IsAbs(path):
		return "", fmt.Errorf("%q is neither a link, a data: URI nor an absolute file path", source)
	}
	return path, nil
}

func readLocalFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxReferenceBytes+1))
	if err == nil && len(content) > maxReferenceBytes {
		err = fmt.Errorf("%s exceeds the %d MiB limit", path, maxReferenceBytes>>20)
	}
	return content, err
}

func contentTypeOf(path string, content []byte) string {
	if byExtension := mime.TypeByExtension(filepath.Ext(path)); byExtension != "" {
		return withoutParameters(byExtension)
	}
	return http.DetectContentType(content)
}

func decodeDataURI(dataURI string) (media.EditImage, error) {
	header, payload, ok := strings.Cut(strings.TrimPrefix(dataURI, "data:"), ",")
	if !ok {
		return media.EditImage{}, errors.New("a data: URI has a comma before its content")
	}
	contentType, isBase64 := strings.CutSuffix(header, ";base64")
	var content []byte
	if isBase64 {
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return media.EditImage{}, fmt.Errorf("the data: URI's base64: %w", err)
		}
		content = decoded
	} else {
		unescaped, err := url.PathUnescape(payload)
		if err != nil {
			return media.EditImage{}, err
		}
		content = []byte(unescaped)
	}
	if contentType == "" {
		contentType = http.DetectContentType(content)
	}
	return media.EditImage{ContentType: contentType, Data: content}, nil
}

func fetchReference(ctx context.Context, link string) (media.EditImage, error) {
	ctx, cancel := context.WithTimeout(ctx, referenceTimeout)
	defer cancel()
	response, err := get(ctx, referenceFetchClient, link)
	if err != nil {
		return media.EditImage{}, err
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, maxReferenceBytes+1))
	if err != nil {
		return media.EditImage{}, err
	}
	if len(content) > maxReferenceBytes {
		return media.EditImage{}, fmt.Errorf("%s exceeds the %d MiB limit", link, maxReferenceBytes>>20)
	}
	contentType := response.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "image/") {
		contentType = http.DetectContentType(content)
	}
	return media.EditImage{Name: filepath.Base(response.Request.URL.Path), ContentType: contentType, Data: content}, nil
}

func get(ctx context.Context, client *http.Client, link string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("GET %s: HTTP %d", link, response.StatusCode)
	}
	return response, nil
}

// The directories to try in turn, each proved writable now: after the paid work it is too late to find out.
func (s *Server) outputDirs(from caller, requestedDir string) ([]string, error) {
	switch {
	case requestedDir == "":
		return []string{s.DefaultOutputDir}, proveWritable(s.DefaultOutputDir)
	case !from.mayNameItsFiles:
		return nil, errors.New("output_dir works only for a client on the machine Loom runs on; leave it out")
	case !filepath.IsAbs(requestedDir):
		return nil, fmt.Errorf("output_dir %q is not an absolute path", requestedDir)
	}
	if err := proveWritable(requestedDir); err != nil {
		return nil, fmt.Errorf("output_dir: %w", err)
	}
	if proveWritable(s.DefaultOutputDir) != nil || requestedDir == s.DefaultOutputDir {
		return []string{requestedDir}, nil
	}
	return []string{requestedDir, s.DefaultOutputDir}, nil
}

func proveWritable(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	probe, err := os.CreateTemp(dir, ".loom-*")
	if err != nil {
		return err
	}
	probe.Close()
	return os.Remove(probe.Name())
}

func saveIntoFirst(dirs []string, saveInto func(dir string) (string, error)) (path string, err error) {
	for _, dir := range dirs {
		if path, err = saveInto(dir); err == nil {
			return path, nil
		}
	}
	return "", err
}

var unsafeFileNameCharacters = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeFileName(name string) string {
	return strings.Trim(unsafeFileNameCharacters.ReplaceAllString(name, "-"), "-.")
}

// newOutputBaseName ends in random digits: two generations with one model can finish in the same millisecond.
func newOutputBaseName(model string) string {
	now := time.Now()
	return fmt.Sprintf("%s%03d-%s-%04x", now.Format("20060102-150405"), now.Nanosecond()/int(time.Millisecond), safeFileName(model), rand.IntN(1<<16))
}

func taskFileBaseName(taskID string) string { return safeFileName(taskID) }

func writeInto(content []byte, dir, baseName string) (string, error) {
	path := outputPath(dir, baseName, http.DetectContentType(content))
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	if _, err := file.Write(content); err != nil {
		file.Close()
		os.Remove(path)
		return "", err
	}
	return path, file.Close()
}

const partialDownloadSuffix = ".part"

// A file of the same name is replaced: only a task's video has a name that comes again, with the same video.
func downloadInto(ctx context.Context, link, dir, baseName string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, outputTimeout)
	defer cancel()
	response, err := get(ctx, outputFetchClient, link)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	body := bufio.NewReaderSize(response.Body, contentSniffBytes)
	head, _ := body.Peek(contentSniffBytes)
	contentType := withoutParameters(response.Header.Get("Content-Type"))
	if _, isKnown := extensionByContentType[contentType]; !isKnown {
		contentType = http.DetectContentType(head)
	}
	partial, err := os.CreateTemp(dir, baseName+".*"+partialDownloadSuffix)
	if err != nil {
		return "", err
	}
	copiedBytes, err := io.Copy(partial, io.LimitReader(body, maxOutputBytes+1))
	if err == nil && copiedBytes > maxOutputBytes {
		err = fmt.Errorf("exceeds the %d GiB limit", maxOutputBytes>>30)
	}
	if closeErr := partial.Close(); err == nil {
		err = closeErr
	}
	path := outputPath(dir, baseName, contentType)
	if err == nil {
		err = os.Rename(partial.Name(), path)
	}
	if err != nil {
		os.Remove(partial.Name())
		return "", err
	}
	_ = os.Chmod(path, 0o644)
	return path, nil
}

func savedOutput(dirs []string, baseName string) (path string, isSaved bool) {
	extensions := append(slices.Collect(maps.Values(extensionByContentType)), unknownExtension)
	for _, dir := range dirs {
		for _, extension := range extensions {
			path := filepath.Join(dir, baseName+extension)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path, true
			}
		}
	}
	return "", false
}

func outputPath(dir, baseName, contentType string) string {
	extension, isKnown := extensionByContentType[withoutParameters(contentType)]
	if !isKnown {
		extension = unknownExtension
	}
	return filepath.Join(dir, baseName+extension)
}

func withoutParameters(contentType string) string {
	return strings.TrimSpace(strings.Split(contentType, ";")[0])
}
