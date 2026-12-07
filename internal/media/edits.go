package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif" // the shapes of the images to edit
	_ "image/jpeg"
	_ "image/png"
	"maps"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strings"

	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	"github.com/Zynoo71/loom/internal/vendors"
)

const imageEditsPath = "/images/edits"

// Edit is an image edit as OpenAI takes it: the fields of a generation, the images to edit and an optional mask.
type Edit struct {
	Fields map[string]json.RawMessage
	Images []EditImage
	Mask   *EditImage
}

type EditImage struct {
	Name, ContentType string
	Data              []byte
}

// EditImages edits images and answers like GenerateImages. Each upstream gets the images its own way
// (aigc.md §4.3):
//
//   - OpenAI and relays in front of it: OpenAI's multipart form.
//   - xAI: its own /images/edits, which takes JSON only: image (or images) as {type: image_url, url}.
//   - OpenRouter: its generation endpoint with input_references.
//   - SiliconFlow: its generation endpoint with image, image2 and image3.
//   - Ark and the Dreamina CLI: a generation with image, a list.
//
// The images go to all but the first as data: URIs. Only OpenAI's models take a mask; it is refused elsewhere.
func (h *Handler) EditImages(ctx context.Context, userAgent string, edit Edit) ([]byte, error) {
	call := h.newCall(userAgent, edit.recordedSummary())
	defer h.recordCall(&call)
	answer, err := h.editImages(ctx, &call, edit)
	h.settleCall(&call, answer, err)
	return answer, err
}

func (h *Handler) editImages(ctx context.Context, call *store.Call, edit Edit) ([]byte, error) {
	_ = json.Unmarshal(edit.Fields["model"], &call.Model)
	route, err := h.routeCall(call, provider.KindImage)
	if err != nil {
		return nil, err
	}
	var prompt string
	_ = json.Unmarshal(edit.Fields["prompt"], &prompt)
	switch {
	case strings.TrimSpace(prompt) == "":
		return nil, badRequestf("prompt", "prompt is required")
	case len(edit.Images) == 0:
		return nil, badRequestf("image", "image is required: the image(s) to edit")
	}
	p := route.entry.Provider
	var dialect *vendors.ImageDialect
	if route.protocol == provider.Images {
		if dialect = vendors.Of(p).ImageDialect(); dialect == nil {
			return h.relayOpenAIEdit(ctx, call, route, edit)
		}
	}
	if edit.Mask != nil {
		return nil, badRequestf("mask", "%s takes no mask (only OpenAI's image models do); say what to change in the prompt instead", p.ID)
	}
	fields := maps.Clone(edit.Fields)
	imageDataURIs := edit.imageDataURIs()
	upstreamPath := imageGenerationsPath
	if dialect != nil {
		if upstreamPath, err = dialect.Edit(fields, imageDataURIs); err != nil {
			return nil, badRequestf("image", "%s %v", p.ID, err)
		}
	} else { // Ark and the Dreamina CLI
		fields["image"], _ = json.Marshal(imageDataURIs)
		if shaper, ok := h.Backends[route.protocol].(Shaper); ok {
			keepImageShape(fields, edit.Images[0], shaper.EditRatios())
		}
	}
	body, _ := json.Marshal(fields)
	return h.serveImages(ctx, call, route, body, upstreamPath)
}

// keepImageShape gives an edit the ratio among ratios closest to the image it edits, when the caller set no
// ratio and no width x height (see Shaper; size auto means the same as none).
func keepImageShape(fields map[string]json.RawMessage, edited EditImage, ratios []string) {
	var size string
	_ = json.Unmarshal(fields["size"], &size)
	if size == sizeAuto {
		delete(fields, "size")
	}
	if _, hasRatio := fields["ratio"]; hasRatio || widthByHeightPattern.MatchString(strings.ToLower(size)) {
		return
	}
	shape, _, err := image.DecodeConfig(bytes.NewReader(edited.Data))
	if err != nil || shape.Width == 0 || shape.Height == 0 {
		return
	}
	ratio, _ := nearestRatio(shape.Width, shape.Height, ratios)
	fields["ratio"], _ = json.Marshal(ratio)
}

func (h *Handler) relayOpenAIEdit(ctx context.Context, call *store.Call, route upstreamRoute, edit Edit) ([]byte, error) {
	p := route.entry.Provider
	if asksToStream(edit.Fields) {
		return nil, badRequestf("stream", "stream is not supported for image edits yet; omit it")
	}
	if ignoredField := p.FirstRejectedField(edit.Fields); ignoredField != "" {
		return nil, badRequestf(ignoredField, "field %s: %s silently ignores it, so Loom rejects it instead. Remove it, or use a provider that supports it", ignoredField, p.ID)
	}
	body, contentType := edit.multipartFor(route.entry.Model.Upstream)
	answer, err := relay(ctx, p, provider.Images, http.MethodPost, imageEditsPath, body, contentType)
	if err != nil {
		return nil, err
	}
	return h.answerImages(ctx, call, p, answer, keepLinks)
}

func (e Edit) multipartFor(upstreamModel string) (body []byte, contentType string) {
	var buffer bytes.Buffer
	formWriter := multipart.NewWriter(&buffer)
	for _, name := range slices.Sorted(maps.Keys(e.Fields)) {
		value := formValue(e.Fields[name])
		if name == "model" {
			value = upstreamModel
		}
		_ = formWriter.WriteField(name, value)
	}
	imageField := "image"
	if len(e.Images) > 1 {
		imageField = "image[]"
	}
	for _, file := range e.Images {
		file.writeTo(formWriter, imageField)
	}
	if e.Mask != nil {
		e.Mask.writeTo(formWriter, "mask")
	}
	_ = formWriter.Close()
	return buffer.Bytes(), formWriter.FormDataContentType()
}

func formValue(value json.RawMessage) string {
	var text string
	if json.Unmarshal(value, &text) == nil {
		return text
	}
	return string(value)
}

func (e Edit) imageDataURIs() []string {
	dataURIs := make([]string, len(e.Images))
	for i, file := range e.Images {
		dataURIs[i] = "data:" + file.ContentType + ";base64," + base64.StdEncoding.EncodeToString(file.Data)
	}
	return dataURIs
}

func (e Edit) recordedSummary() []byte {
	summary := map[string]any{}
	for name, value := range e.Fields {
		summary[name] = value
	}
	var images []string
	for _, file := range e.Images {
		images = append(images, file.describe())
	}
	summary["image"] = images
	if e.Mask != nil {
		summary["mask"] = e.Mask.describe()
	}
	encoded, _ := json.Marshal(summary)
	return encoded
}

func (e EditImage) describe() string { return fmt.Sprintf("%s, %d bytes", e.ContentType, len(e.Data)) }

func (e EditImage) writeTo(formWriter *multipart.Writer, field string) {
	fileName := e.Name
	if fileName == "" {
		fileName = field + "." + strings.TrimPrefix(e.ContentType, "image/")
	}
	partHeader := textproto.MIMEHeader{}
	partHeader.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, fileName))
	partHeader.Set("Content-Type", e.ContentType)
	if part, err := formWriter.CreatePart(partHeader); err == nil {
		_, _ = part.Write(e.Data)
	}
}
