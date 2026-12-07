package vendors

import "encoding/json"

// ImageDialect is how a vendor's images API departs from OpenAI's (media relays it, see its images.go).
type ImageDialect struct {
	Name          string
	IgnoredFields []string // OpenAI's
	AspectRatios  []string // it takes aspect_ratio, one of these, instead of size
	// Resolution names the resolution for an image by its long side; "" leaves the upstream's default, 1K, which
	// OpenAI's own sizes keep: not every model takes the steps between.
	Resolution      func(longSidePixels int) (string, error)
	AnswersURLsOnly bool // b64_json is fetched by Loom
	AnswersB64Only  bool // url cannot be had
	// Edit puts the images to edit, as data: URIs, into a generation's fields its own way, and gives the path
	// they go to; an error refuses the edit.
	Edit func(fields map[string]json.RawMessage, dataURIs []string) (path string, err error)
}

const (
	largestOpenAISidePixels = 1536
	sidePixels2K            = 2048
	sidePixels4K            = 4096
)
