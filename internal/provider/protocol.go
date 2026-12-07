package provider

import (
	"slices"
	"strings"
)

type Protocol string

const (
	Chat      Protocol = "chat"      // OpenAI chat/completions
	Responses Protocol = "responses" // OpenAI responses
	Anthropic Protocol = "anthropic" // Anthropic messages
	Ark       Protocol = "ark"       // Volcengine Ark dialect: image generation and video tasks
	Images    Protocol = "images"    // OpenAI images
	Dreamina  Protocol = "dreamina"  // the local Dreamina CLI; its "base" is the command, not a URL
	SystemOne Protocol = "systemone" // the TypeSafe format, for decision models
	Decisions Protocol = "decisions" // OpenAI decisions: decision models in OpenAI's format
)

// The Dreamina CLI's installer puts it on PATH under this name.
const DreaminaCommand = "dreamina"

// line is the part of Loom a protocol belongs to.
type line int

const (
	textLine line = iota
	decisionLine
	mediaLine
	noLine line = -1
)

type protocolFact struct {
	protocol Protocol
	line     line
	// baseField is the providers.json field holding its base URL; "" when that is the protocol's own name.
	baseField string
	// endpoint comes after the base URL; "" for a media protocol, which has an endpoint for each thing it makes.
	// An Anthropic base stops before /v1, as vendors give it for ANTHROPIC_BASE_URL; SystemOne's is the default,
	// which a vendor may put elsewhere (vendors.Vendor.SystemOne).
	endpoint string
	kinds    []Kind
}

// A protocol new to Loom is a constant above and a row here.
var protocolFacts = []protocolFact{
	{protocol: Chat, line: textLine, endpoint: "/chat/completions", kinds: []Kind{KindText}},
	{protocol: Responses, line: textLine, endpoint: "/responses", kinds: []Kind{KindText}},
	{protocol: Anthropic, line: textLine, endpoint: "/v1/messages", kinds: []Kind{KindText}},
	{protocol: Ark, line: mediaLine, kinds: []Kind{KindImage, KindVideo}},
	{protocol: Images, line: mediaLine, kinds: []Kind{KindImage}},
	{protocol: Dreamina, line: mediaLine, baseField: "cli", kinds: []Kind{KindImage, KindVideo}},
	{protocol: SystemOne, line: decisionLine, endpoint: "/v1/systemone", kinds: []Kind{KindDecision}},
	// Text models too: OpenAI decides with a model under the name it chats under (gpt-6-luna), and refuses the models
	// that cannot.
	{protocol: Decisions, line: decisionLine, endpoint: "/decisions", kinds: []Kind{KindDecision, KindText}},
}

var Protocols = func() []Protocol {
	var protocols []Protocol
	for _, fact := range protocolFacts {
		protocols = append(protocols, fact.protocol)
	}
	return protocols
}()

func (p Protocol) facts() protocolFact {
	for _, fact := range protocolFacts {
		if fact.protocol == p {
			return fact
		}
	}
	return protocolFact{line: noLine}
}

func (p Protocol) IsText() bool { return p.facts().line == textLine }

func (p Protocol) IsDecision() bool { return p.facts().line == decisionLine }

func (p Protocol) IsMedia() bool { return p.facts().line == mediaLine }

// In providers.json.
func (p Protocol) BaseURLField() string {
	if field := p.facts().baseField; field != "" {
		return field
	}
	return string(p)
}

func (p Protocol) Kinds() []Kind { return p.facts().kinds }

func (p Protocol) Endpoint() string { return p.facts().endpoint }

// Kind is what a model produces.
type Kind string

const (
	KindText  Kind = "text"
	KindImage Kind = "image"
	KindVideo Kind = "video"
	// A decision model (TypeSafe's Jev, Cloudflare's Clef, OpenAI's gpt-6-luna on its decisions) answers typed
	// questions with probabilities, over the TypeSafe format or OpenAI's, rather than generating text.
	KindDecision Kind = "decision"
)

var Kinds = []Kind{KindText, KindImage, KindVideo, KindDecision}

// As models.dev names them, from none (reasoning off) up.
var ReasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// GuessKind is for model lists that do not say what a model makes; "" stands for text. It only prefills a choice
// the user can change.
func GuessKind(modelID string) Kind {
	lowered := strings.ToLower(modelID)
	for _, kindWords := range guessWords {
		if slices.ContainsFunc(kindWords.Words, func(word string) bool { return strings.Contains(lowered, word) }) {
			return kindWords.Kind
		}
	}
	return ""
}

type KindWords struct {
	Kind  Kind     `json:"kind"`
	Words []string `json:"words"`
}

// GuessKind tries the kinds in this order: an image-video model is an image one. The generic words are here; each
// vendor's file adds the names of its own models (package vendors).
var guessWords = []KindWords{{KindImage, []string{"image"}}, {KindVideo, []string{"video"}}, {KindDecision, nil}}

// Vendors register theirs at init.
func RegisterKindWords(kind Kind, words ...string) {
	for i := range guessWords {
		if guessWords[i].Kind == kind {
			guessWords[i].Words = append(guessWords[i].Words, words...)
		}
	}
}

// GuessWords lets the app guess with the same words as Loom does.
func GuessWords() []KindWords { return guessWords }
