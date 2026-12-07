package vendors

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/provider"
)

// Gemini's Decisions API (POST /v1beta/decisions, out 2026-11-11; tried 2026-11-17) is the TypeSafe format under
// other names, so its decision model is served on …/systemone like Jev: state is its input, a noul's true and false
// are its true_description and false_description, image assets are image blocks of its input, and its usage counts
// total_input_tokens. It refuses fields it does not know, so the request is written anew from the ones it has; the
// key goes in x-goog-api-key (Bearer is a 401), and the OpenAI-compatible base has no decisions (404).
// gemini-decision-1 is $0.10 per million input tokens, its output free.

const (
	geminiDecisionModel         = "gemini-decision-1"
	geminiDecisionInputPriceUSD = 0.10
	geminiNativeModelPrefix     = "models/"
)

func (gemini) SystemOne(model string) (string, string) { return "/v1beta/decisions", model }

func (gemini) SystemOneAuth(header http.Header, key string) {
	header.Del("Authorization")
	header.Set("X-Goog-Api-Key", key)
}

func (gemini) ListPrice(model string) (provider.Price, bool) {
	if strings.HasPrefix(strings.TrimPrefix(model, geminiNativeModelPrefix), "gemini-decision") {
		return provider.Price{Unit: provider.UnitMillionTokens, In: geminiDecisionInputPriceUSD, Currency: "USD"}, true
	}
	return provider.Price{}, false
}

// geminiImages are a request's image assets as Gemini's image blocks, by placeholder.
type geminiImages map[string]any

func untranslatable(param, format string, args ...any) error {
	return &Untranslatable{Param: param, Why: fmt.Sprintf(format, args...)}
}

// A TypeSafe value that is not a string goes as its JSON.
func asText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

func isMissingOrNull(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

func geminiTextBlock(text string) map[string]string {
	return map[string]string{"type": "text", "text": text}
}

func (gemini) SystemOneRequest(request map[string]json.RawMessage) error {
	images, err := geminiAssets(request["assets"])
	if err != nil {
		return err
	}
	state := request["state"]
	if isMissingOrNull(state) {
		return untranslatable("state", "state is required")
	}
	questions, err := geminiQuestions(request["questions"], images)
	if err != nil {
		return err
	}
	clear(request)
	request["input"], request["questions"] = jsonobj.Encode(geminiInput(state, images)), jsonobj.Encode(questions)
	return nil
}

func geminiInput(state json.RawMessage, images geminiImages) any {
	var text string
	if json.Unmarshal(state, &text) == nil {
		if blocks := images.splitIntoBlocks(text); blocks != nil {
			return blocks
		}
		return text
	}
	// An object or array goes as its JSON; an image cannot go inside it, so each follows, after its placeholder.
	placeholders := images.placeholdersIn(string(state))
	if len(placeholders) == 0 {
		return string(state)
	}
	blocks := []any{geminiTextBlock(string(state))}
	for _, placeholder := range placeholders {
		blocks = append(blocks, geminiTextBlock(placeholder+" is this image:"), images[placeholder])
	}
	return blocks
}

func geminiQuestions(raw json.RawMessage, images geminiImages) (jsonobj.Object, error) {
	members, err := jsonobj.Parse(raw)
	if err != nil || len(members) == 0 {
		return nil, untranslatable("questions", "questions must be an object of one or more questions")
	}
	var questions jsonobj.Object
	for _, member := range members {
		question, err := geminiQuestion("questions."+member.Key, member.Value, images)
		if err != nil {
			return nil, err
		}
		questions.Set(member.Key, question)
	}
	return questions, nil
}

// geminiQuestion translates one question; param is where it is in the request, for errors.
func geminiQuestion(param string, raw json.RawMessage, images geminiImages) (jsonobj.Object, error) {
	var question struct {
		Type         string          `json:"type"`
		Instructions json.RawMessage `json:"instructions"`
		Criteria     json.RawMessage `json:"criteria"`
	}
	if json.Unmarshal(raw, &question) != nil {
		return nil, untranslatable(param, "not a question")
	}
	if len(images.placeholdersIn(string(question.Instructions))) > 0 || len(images.placeholdersIn(string(question.Criteria))) > 0 {
		return nil, untranslatable(param, "Gemini's questions are text only; an image in one does not translate")
	}
	translated := jsonobj.Object{}
	translated.Set("type", question.Type)
	translated.Set("instructions", asText(question.Instructions))
	switch question.Type {
	case "noul":
		var descriptions struct{ True, False json.RawMessage }
		_ = json.Unmarshal(question.Criteria, &descriptions)
		criteria := map[string]string{}
		if description := asText(descriptions.True); !isMissingOrNull(descriptions.True) && description != "" {
			criteria["true_description"] = description
		}
		if description := asText(descriptions.False); !isMissingOrNull(descriptions.False) && description != "" {
			criteria["false_description"] = description
		}
		if len(criteria) > 0 {
			translated.Set("criteria", criteria)
		}
	case "choice":
		choiceMembers, err := jsonobj.Parse(question.Criteria)
		if err != nil || len(choiceMembers) < 2 {
			return nil, untranslatable(param+".criteria", "Gemini chooses among 2 to 255 choices; give criteria, an object of them")
		}
		var choices jsonobj.Object
		for _, choice := range choiceMembers {
			description := ""
			if !isMissingOrNull(choice.Value) {
				description = asText(choice.Value)
			}
			choices.Set(choice.Key, description)
		}
		translated.Set("criteria", choices)
	case "score":
		var rawLevels []json.RawMessage
		if json.Unmarshal(question.Criteria, &rawLevels) != nil || len(rawLevels) < 2 {
			return nil, untranslatable(param+".criteria", "Gemini scores on 2 to 255 levels; give criteria at least two")
		}
		levels := make([]string, len(rawLevels))
		for i, rawLevel := range rawLevels {
			levels[i] = asText(rawLevel)
		}
		translated.Set("criteria", levels)
	default:
		return nil, untranslatable(param+".type", "Gemini's decisions have no %q question; noul, choice and score translate", question.Type)
	}
	return translated, nil
}

// geminiAssets takes images given as data_base64 only. A part of a multipart request is not one: Loom reads JSON
// requests only.
func geminiAssets(raw json.RawMessage) (geminiImages, error) {
	var assetByPlaceholder map[string]struct {
		Type, Format string
		DataBase64   string `json:"data_base64"`
	}
	if isMissingOrNull(raw) {
		return nil, nil
	}
	if json.Unmarshal(raw, &assetByPlaceholder) != nil {
		return nil, untranslatable("assets", "assets must be an object of assets by placeholder")
	}
	images := geminiImages{}
	for placeholder, asset := range assetByPlaceholder {
		if asset.Type != "image" || asset.DataBase64 == "" || placeholder == "" {
			return nil, untranslatable("assets."+placeholder, "only image assets given as data_base64 translate")
		}
		format := strings.ToLower(asset.Format)
		if format == "jpg" {
			format = "jpeg"
		}
		images[placeholder] = map[string]string{"type": "image", "data": asset.DataBase64, "mime_type": "image/" + format}
	}
	return images, nil
}

// firstPlaceholder is the first placeholder in text and where it starts, the longest of those that start there (one
// may contain another); "" when text has none.
func (g geminiImages) firstPlaceholder(text string) (start int, placeholder string) {
	start = len(text)
	for candidate := range g {
		candidateStart := strings.Index(text, candidate)
		if candidateStart < 0 {
			continue
		}
		if candidateStart < start || candidateStart == start && len(candidate) > len(placeholder) {
			start, placeholder = candidateStart, candidate
		}
	}
	return start, placeholder
}

// placeholdersIn lists each placeholder once, in the order they first come.
func (g geminiImages) placeholdersIn(text string) []string {
	var found []string
	isFound := map[string]bool{}
	for {
		start, placeholder := g.firstPlaceholder(text)
		if placeholder == "" {
			return found
		}
		if !isFound[placeholder] {
			isFound[placeholder], found = true, append(found, placeholder)
		}
		text = text[start+len(placeholder):]
	}
}

// splitIntoBlocks cuts text at the placeholders into Gemini's text and image blocks; nil when text has none.
func (g geminiImages) splitIntoBlocks(text string) []any {
	if _, placeholder := g.firstPlaceholder(text); placeholder == "" {
		return nil
	}
	var blocks []any
	for text != "" {
		start, placeholder := g.firstPlaceholder(text)
		if before := text[:start]; strings.TrimSpace(before) != "" {
			blocks = append(blocks, geminiTextBlock(before))
		}
		if placeholder == "" {
			break
		}
		blocks = append(blocks, g[placeholder])
		text = text[start+len(placeholder):]
	}
	return blocks
}

// Gemini's answers are the TypeSafe format's as they come; the model is named, as TypeSafe's reply names it, and
// the usage is told in its words.
func (gemini) SystemOneResult(model string, body []byte) []byte {
	reply, err := jsonobj.Parse(body)
	if err != nil || reply.Get("answers") == nil {
		return body
	}
	var usage struct {
		InputTokens  int64 `json:"total_input_tokens"`
		OutputTokens int64 `json:"total_output_tokens"`
	}
	_ = json.Unmarshal(reply.Get("usage"), &usage)
	result := jsonobj.Object{}
	result.Set("model", strings.TrimPrefix(model, geminiNativeModelPrefix))
	result.Set("answers", reply.Get("answers"))
	result.Set("usage", map[string]int64{"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens})
	encoded, err := json.Marshal(result)
	if err != nil {
		return body
	}
	return encoded
}
