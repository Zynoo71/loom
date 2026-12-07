package text

import (
	"bufio"
	"bytes"
	"errors"
)

// One chunk may carry a whole base64 image.
const maxSSELineBytes = 32 << 20

var errLineTooLong = errors.New("SSE line exceeds 32 MiB")

// The line keeps its trailing \n, which the last line may lack. It is a copy: the caller owns it.
func readLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			line = append(line, chunk...)
			if len(line) > maxSSELineBytes {
				return line, errLineTooLong
			}
			continue
		}
		if line != nil {
			return append(line, chunk...), err
		}
		return append([]byte(nil), chunk...), err
	}
}

var doneMarker = []byte("[DONE]")

func sseData(line []byte) ([]byte, bool) {
	data, ok := bytes.CutPrefix(line, []byte("data:"))
	if !ok {
		return nil, false
	}
	return bytes.TrimPrefix(data, []byte(" ")), true
}

// Some upstreams stream without saying text/event-stream, so the stream is recognised by how it starts.
func looksLikeSSE(head []byte) bool {
	head = bytes.TrimLeft(head, " \r\n")
	return bytes.HasPrefix(head, []byte("data:")) || bytes.HasPrefix(head, []byte(":")) || bytes.HasPrefix(head, []byte("event:"))
}

type cappedBuffer struct {
	buf        bytes.Buffer
	limitBytes int
}

func (c *cappedBuffer) Write(data []byte) {
	if room := c.limitBytes - c.buf.Len(); room > 0 {
		c.buf.Write(data[:min(len(data), room)])
	}
}
