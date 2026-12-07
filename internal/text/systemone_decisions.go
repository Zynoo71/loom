package text

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/jsonobj"
	"github.com/Zynoo71/loom/internal/provider"
)

// A request in the TypeSafe format (/v1/systemone) served by a model that speaks only OpenAI's decisions (gpt-6-luna):
// the request is translated to OpenAI's format, and its answers back (text.md §9). The question types are the same
// three under other names, and image assets go as input_image parts where their placeholders are; what has no
// counterpart (box questions, an image in choices or levels) is refused, and an answer OpenAI refused
// fails the request, as the TypeSafe format has no refusal.

// OpenAI's decisions score on 2 to 10 levels.
const minScoreLevels = 2

type typeSafeQuestion struct {
	Type         string          `json:"type"`
	Instructions json.RawMessage `json:"instructions"`
	Criteria     json.RawMessage `json:"criteria"`
}

type openAIAnswer struct {
	Type          string   `json:"type"`
	Name          string   `json:"name"`
	Probability   float64  `json:"probability"`
	Choice        string   `json:"choice"`
	Score         float64  `json:"score"`
	Confidence    *float64 `json:"confidence"`
	Probabilities []struct {
		Value       json.RawMessage `json:"value"`
		Probability float64         `json:"probability"`
	} `json:"probabilities"`
}

func asText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if !isPresent(raw) {
		return ""
	}
	return string(raw)
}

// A TypeSafe score answer echoes its question's criteria back and OpenAI's does not, so the criteria are kept for
// the answer.
func systemOneToDecisions(request map[string]json.RawMessage, model string) (translated map[string]any, scoreCriteriaByQuestion map[string][]string, err error) {
	imageByPlaceholder, err := assetImages(request["assets"])
	if err != nil {
		return nil, nil, err
	}
	var input any
	if s, ok := jsonString(request["state"]); ok {
		input = s
		if parts := splitAtImages(s, imageByPlaceholder); parts != nil {
			input = []any{map[string]any{"role": "user", "content": parts}}
		}
	} else if len(request["state"]) > 0 {
		// Images cannot go inside input_json: they follow it, each after the placeholder that stands for it.
		content := []any{map[string]any{"type": "input_json", "data": request["state"]}}
		for _, placeholder := range placeholdersIn(string(request["state"]), imageByPlaceholder) {
			content = append(content, map[string]any{"type": "input_text", "text": placeholder + " is this image:"},
				map[string]any{"type": "input_image", "image_url": imageByPlaceholder[placeholder]})
		}
		input = []any{map[string]any{"role": "user", "content": content}}
	} else {
		return nil, nil, refuse("state", "state is required")
	}
	questionMembers, err := jsonobj.Parse(request["questions"])
	if err != nil || len(questionMembers) == 0 {
		return nil, nil, refuse("questions", "questions must be an object of one or more questions")
	}
	scoreCriteriaByQuestion = map[string][]string{}
	var questions []any
	for _, member := range questionMembers {
		var question typeSafeQuestion
		if err := json.Unmarshal(member.Value, &question); err != nil {
			return nil, nil, refuse("questions."+member.Key, "not a question")
		}
		instructions := asText(question.Instructions)
		openAIQuestion := map[string]any{"name": member.Key}
		switch question.Type {
		case "noul":
			openAIQuestion["type"] = "predicate"
			var criteria struct{ True, False json.RawMessage }
			if json.Unmarshal(question.Criteria, &criteria) == nil {
				if t := asText(criteria.True); t != "" {
					instructions += "\n\nTrue means: " + t
				}
				if f := asText(criteria.False); f != "" {
					instructions += "\n\nFalse means: " + f
				}
			}
		case "choice":
			choiceMembers, err := jsonobj.Parse(question.Criteria)
			if err != nil || len(choiceMembers) == 0 {
				return nil, nil, refuse("questions."+member.Key+".criteria", "a choice question needs criteria, an object of the choices")
			}
			var choices []any
			for _, choiceMember := range choiceMembers {
				choice := map[string]any{"value": choiceMember.Key}
				if description := asText(choiceMember.Value); description != "" {
					choice["description"] = description
				}
				choices = append(choices, choice)
			}
			openAIQuestion["type"], openAIQuestion["choices"] = "choice", choices
		case "score":
			var levelCriteria []json.RawMessage
			if json.Unmarshal(question.Criteria, &levelCriteria) != nil || len(levelCriteria) < minScoreLevels {
				return nil, nil, refuse("questions."+member.Key+".criteria", "OpenAI's decisions score on 2 to 10 levels; give criteria at least two")
			}
			var levels []any
			for _, c := range levelCriteria {
				scoreCriteriaByQuestion[member.Key] = append(scoreCriteriaByQuestion[member.Key], asText(c))
				levels = append(levels, map[string]any{"label": asText(c)})
			}
			openAIQuestion["type"], openAIQuestion["levels"] = "score", levels
		default:
			return nil, nil, refuse("questions."+member.Key+".type", "OpenAI's decisions have no %q question; noul, choice and score translate", question.Type)
		}
		if question.Type != "noul" && len(placeholdersIn(string(question.Criteria), imageByPlaceholder)) > 0 {
			return nil, nil, refuse("questions."+member.Key+".criteria", "OpenAI's choices and levels are text only; an image in them does not translate")
		}
		openAIQuestion["instructions"] = instructions
		if parts := splitAtImages(instructions, imageByPlaceholder); parts != nil {
			openAIQuestion["instructions"] = parts
		}
		questions = append(questions, openAIQuestion)
	}
	return map[string]any{"model": model, "input": input, "questions": questions}, scoreCriteriaByQuestion, nil
}

// An asset given as a part of a multipart request is refused: Loom reads JSON requests only.
func assetImages(raw json.RawMessage) (map[string]string, error) {
	var assets map[string]struct {
		Type, Format, Part string
		DataBase64         string `json:"data_base64"`
	}
	if !isPresent(raw) {
		return nil, nil
	}
	if json.Unmarshal(raw, &assets) != nil {
		return nil, refuse("assets", "assets must be an object of assets by placeholder")
	}
	imageByPlaceholder := map[string]string{}
	for placeholder, asset := range assets {
		if asset.Type != "image" || asset.DataBase64 == "" {
			return nil, refuse("assets."+placeholder, "only image assets given as data_base64 translate")
		}
		format := strings.ToLower(asset.Format)
		if format == "jpg" {
			format = "jpeg"
		}
		imageByPlaceholder[placeholder] = "data:image/" + format + ";base64," + asset.DataBase64
	}
	return imageByPlaceholder, nil
}

// Longest first: one placeholder may contain another.
func placeholdersIn(text string, imageByPlaceholder map[string]string) []string {
	var found []string
	for placeholder := range imageByPlaceholder {
		if strings.Contains(text, placeholder) {
			found = append(found, placeholder)
		}
	}
	slices.SortFunc(found, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	return found
}

// Nil when the text holds no image placeholder.
func splitAtImages(text string, imageByPlaceholder map[string]string) []any {
	found := placeholdersIn(text, imageByPlaceholder)
	if len(found) == 0 {
		return nil
	}
	var parts []any
	for text != "" {
		nearest, nearestPlaceholder := len(text), ""
		for _, placeholder := range found {
			if i := strings.Index(text, placeholder); i >= 0 && i < nearest {
				nearest, nearestPlaceholder = i, placeholder
			}
		}
		if before := text[:nearest]; strings.TrimSpace(before) != "" {
			parts = append(parts, map[string]any{"type": "input_text", "text": before})
		}
		if nearestPlaceholder == "" {
			break
		}
		parts = append(parts, map[string]any{"type": "input_image", "image_url": imageByPlaceholder[nearestPlaceholder]})
		text = text[nearest+len(nearestPlaceholder):]
	}
	return parts
}

func jsonString(raw json.RawMessage) (string, bool) {
	var s string
	return s, json.Unmarshal(raw, &s) == nil
}

func decisionsToSystemOne(answers []openAIAnswer, scoreCriteriaByQuestion map[string][]string) (answersByQuestion map[string]any, refusedQuestion string) {
	answersByQuestion = map[string]any{}
	for _, answer := range answers {
		probabilityByValue := map[string]float64{}
		for _, p := range answer.Probabilities {
			var value string
			if json.Unmarshal(p.Value, &value) != nil {
				value = string(p.Value) // a score's level is its index
			}
			probabilityByValue[value] = p.Probability
		}
		switch answer.Type {
		case "predicate":
			answersByQuestion[answer.Name] = map[string]any{"type": "noul", "noul": answer.Probability}
		case "choice":
			answersByQuestion[answer.Name] = map[string]any{"type": "choice", "choice": answer.Choice, "confidence": answer.Confidence, "probabilities": probabilityByValue}
		case "score":
			legend := map[string]string{}
			for i, c := range scoreCriteriaByQuestion[answer.Name] {
				legend[strconv.Itoa(i)] = c
			}
			answersByQuestion[answer.Name] = map[string]any{"type": "score", "score": answer.Score, "confidence": answer.Confidence, "legend": legend, "probabilities": probabilityByValue}
		default: // refusal
			return nil, answer.Name
		}
	}
	return answersByQuestion, ""
}

func (h *Passthrough) systemOneViaDecisions(ex *exchange, catalog *provider.Catalog, entry provider.Entry, request map[string]json.RawMessage) {
	p := entry.Provider
	ex.call.UpstreamProtocol = string(provider.Decisions)
	translated, scoreCriteriaByQuestion, err := systemOneToDecisions(request, entry.Model.Upstream)
	var refusal *untranslatable
	if errors.As(err, &refusal) { // the alias's next model may speak the TypeSafe format itself
		message := fmt.Sprintf("%s: %s", refusal.param, refusal.why)
		if !ex.leaveToNextModel(http.StatusBadRequest, message, "cannot take "+refusal.param) {
			ex.failParam(http.StatusBadRequest, "untranslatable", refusal.param, message)
		}
		return
	}
	body, err := json.Marshal(translated)
	if err != nil {
		ex.fail(http.StatusInternalServerError, "server_error", "rewrite_failed", "translate request: "+err.Error())
		return
	}
	response := h.dispatch(ex, p, provider.Decisions, provider.Decisions.Endpoint(), body, "application/json")
	if response == nil {
		return
	}
	defer response.Body.Close()
	replyBody, err := io.ReadAll(io.LimitReader(response.Body, maxBufferedReplyBytes))
	ex.call.TTFB = time.Since(ex.startedAt)
	var reply struct {
		Model   string          `json:"model"`
		Answers []openAIAnswer  `json:"answers"`
		Usage   json.RawMessage `json:"usage"`
	}
	if err == nil {
		err = json.NewDecoder(bytes.NewReader(replyBody)).Decode(&reply)
	}
	if err != nil {
		ex.sentBody.Write(replyBody)
		ex.fail(http.StatusBadGateway, "upstream_error", "bad_upstream_reply", p.ID+": read its decisions answer: "+err.Error())
		return
	}
	h.recordUsageAndPrice(ex, p, catalog, reply.Usage) // charged whether or not the answers can be used
	var usage struct {
		In  int64 `json:"input_tokens"`
		Out int64 `json:"output_tokens"`
	}
	_ = json.Unmarshal(reply.Usage, &usage)
	answers, refusedQuestion := decisionsToSystemOne(reply.Answers, scoreCriteriaByQuestion)
	if refusedQuestion != "" {
		ex.sentBody.Write(replyBody)
		message := fmt.Sprintf("%s refused to answer question %s, and the TypeSafe format has no refusal", entry.Name, refusedQuestion)
		if !ex.leaveToNextModel(http.StatusBadGateway, message, "refused question "+refusedQuestion) {
			ex.fail(http.StatusBadGateway, "upstream_error", "refused", message)
		}
		return
	}
	ex.replyJSON(map[string]any{"model": ex.responseModel(reply.Model), "answers": answers, "usage": map[string]int64{"input_tokens": usage.In, "output_tokens": usage.Out}})
}
