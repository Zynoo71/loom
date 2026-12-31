package direct

import (
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zynoo71/loom/internal/listprice"
	"github.com/Zynoo71/loom/internal/provider"
	"github.com/Zynoo71/loom/internal/store"
	_ "modernc.org/sqlite"
)

// antigravityReadRevision changes with what readAntigravity makes of a log, so that the logs read before are read
// again (Source.ParserVersion).
const antigravityReadRevision = "4"

// The Antigravity CLI keeps each conversation in a SQLite database, its steps.metadata and gen_metadata.data rows
// protocol buffers with no published schema. The field numbers are the ones ccusage reads (its GeneratorMetadata);
// the step's time is Loom's own finding, which ccusage does without.
const (
	stepStartedAtField = 1

	generationChatField = 1

	chatUsageField = 4
	// The timestamp in field 4 of field 9 is the generation's time when its step tells none.
	chatTimingField          = 9
	timingTimestampField     = 4
	chatAttemptsField        = 17 // each with its own usage; the attempt that answered is chatUsageField's again
	chatModelNameField       = 19 // the name Antigravity calls the model by: claude-opus-5-5-medium
	chatKeyValuesField       = 20
	chatShownModelNameField  = 21 // the name it shows: Gemini 4 Argon (High)
	attemptUsageField        = 2
	keyValueKeyField         = 1
	keyValueValueField       = 2
	lastStepIndexKey         = "last_step_index"
	usageInputField          = 2
	usageOutputField         = 3
	usageCacheWriteField     = 4
	usageCacheReadField      = 5
	usageMessageIDField      = 7
	usageReasoningField      = 9
	usageVisibleOutputField  = 10
	timestampSecondsField    = 1 // google.protobuf.Timestamp
	timestampNanosecondField = 2
)

func antigravityFiles(dir string) ([]string, error) {
	return filesNamed(filepath.Join(dir, "conversations"), "*.db")
}

// readAntigravity reads a conversation's generations, failed attempts with them. Antigravity calls Google's
// services alone, so none of them went through Loom.
func readAntigravity(path string) ([]store.Direct, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	startByStep, err := readStepStarts(db)
	if err != nil {
		return nil, err
	}
	timeWhenUnknown := time.Now()
	if fileInfo, err := os.Stat(path); err == nil {
		timeWhenUnknown = fileInfo.ModTime()
	}
	conversationID := strings.TrimSuffix(filepath.Base(path), ".db")

	generations, err := db.Query(`SELECT idx, data FROM gen_metadata ORDER BY idx`)
	if err != nil {
		return nil, err
	}
	defer generations.Close()
	var rows []store.Direct
	seenKeys := map[string]bool{}
	for generations.Next() {
		var generationIndex int
		var encoded []byte
		if err := generations.Scan(&generationIndex, &encoded); err != nil {
			return nil, err
		}
		generation, err := decodePB(encoded)
		if err != nil {
			return nil, fmt.Errorf("generation %d: %w", generationIndex, err)
		}
		chat := generation.message(generationChatField)
		model := modelOf(chat)
		at := generationTime(chat, startByStep)
		if at.IsZero() {
			at = timeWhenUnknown
		}
		for usageIndex, usage := range usagesOf(chat) {
			key := fmt.Sprintf("%s:%d:%d", conversationID, generationIndex, usageIndex)
			if messageID := usage.text(usageMessageIDField); messageID != "" {
				key = conversationID + ":" + messageID
			}
			row := store.Direct{Key: key, Time: at, Model: model, Calls: 1, Usage: tokensOf(usage)}
			if row.Usage == (store.Usage{}) || seenKeys[key] {
				continue
			}
			seenKeys[key] = true
			rows = append(rows, row)
		}
	}
	return rows, generations.Err()
}

func readStepStarts(db *sql.DB) (map[int]time.Time, error) {
	startByStep := map[int]time.Time{}
	steps, err := db.Query(`SELECT idx, metadata FROM steps WHERE metadata IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer steps.Close()
	for steps.Next() {
		var stepIndex int
		var encoded []byte
		if err := steps.Scan(&stepIndex, &encoded); err != nil {
			return nil, err
		}
		if metadata, err := decodePB(encoded); err == nil {
			startByStep[stepIndex] = pbTime(metadata.message(stepStartedAtField))
		}
	}
	return startByStep, nil
}

// generationTime is when the generation's last step began, else the chat's own timestamp; zero with neither.
func generationTime(chat pbMessage, startByStep map[int]time.Time) time.Time {
	at := pbTime(chat.message(chatTimingField).message(timingTimestampField))
	for _, keyValue := range chat.messages(chatKeyValuesField) {
		if keyValue.text(keyValueKeyField) != lastStepIndexKey {
			continue
		}
		if stepIndex, err := strconv.Atoi(keyValue.text(keyValueValueField)); err == nil && !startByStep[stepIndex].IsZero() {
			at = startByStep[stepIndex]
		}
	}
	return at
}

func usagesOf(chat pbMessage) []pbMessage {
	usages := []pbMessage{chat.message(chatUsageField)}
	for _, attempt := range chat.messages(chatAttemptsField) {
		usages = append(usages, attempt.message(attemptUsageField))
	}
	return usages
}

func tokensOf(usage pbMessage) store.Usage {
	reasoning := usage.integer(usageReasoningField)
	return store.Usage{
		In:         usage.integer(usageInputField),
		Out:        max(usage.integer(usageOutputField), usage.integer(usageVisibleOutputField)+reasoning),
		CacheWrite: usage.integer(usageCacheWriteField),
		CacheRead:  usage.integer(usageCacheReadField),
		Reasoning:  reasoning,
	}
}

// modelOf is a generation's model by the name Antigravity shows, without what follows it in parentheses, the
// effort or the role (Gemini 4 Argon (High) is gemini-4-argon, Gemini 4 Hydrogen (Orchestrator) gemini-4-hydrogen),
// else by the one it calls it by, without the effort or tier after it (claude-opus-5-5-medium,
// gemini-3.8-flash-tiered): that one can be a variant of Antigravity's own, priced nowhere (gemini-4-argon-b).
// Orchestra names its orchestrator the other way round, the role and then the model by its codename alone
// (Orchestrator (Carbon), which it calls gemini-pro-orchestrator): that one is codenamePrefix and the codename, for
// the price book to say which model it is (antigravityCodename).
func modelOf(chat pbMessage) string {
	shownName, parenthesized, _ := strings.Cut(chat.text(chatShownModelNameField), "(")
	shownName = strings.TrimSpace(shownName)
	parenthesized = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(parenthesized), ")")))
	isRoleThenCodename := shownName != "" && !strings.Contains(shownName, " ") && parenthesized != "" &&
		!slices.Contains(provider.ReasoningEfforts, parenthesized)
	if isRoleThenCodename {
		return codenamePrefix + strings.ReplaceAll(parenthesized, " ", "-")
	}
	rawModel := strings.TrimSuffix(withoutEffortSuffix(chat.text(chatModelNameField)), "-tiered")
	if shownName != "" {
		shownModel := strings.ReplaceAll(strings.ToLower(shownName), " ", "-")
		if listprice.IsVersionedFormOf(rawModel, shownModel) {
			return rawModel
		}
		return shownModel
	}
	return rawModel
}

// codenamePrefix marks a model read by its codename alone: a model's own name has no colon.
const codenamePrefix = "codename:"

func antigravityCodename(model string) (string, bool) {
	return strings.CutPrefix(model, codenamePrefix)
}

func withoutEffortSuffix(model string) string {
	if lastDash := strings.LastIndexByte(model, '-'); lastDash >= 0 && slices.Contains(provider.ReasoningEfforts, model[lastDash+1:]) {
		return model[:lastDash]
	}
	return model
}

// pbMessage is a protocol buffer message decoded without its schema: its fields in order.
type pbMessage []pbField

// pbField holds bytes for a length-delimited field (a string or a message, which the encoding does not tell
// apart), else its varint; a fixed-width field holds neither.
type pbField struct {
	number int
	varint uint64
	bytes  []byte
}

const (
	pbWireTypeBits     = 3
	pbWireTypeMask     = 1<<pbWireTypeBits - 1
	pbVarintWire       = 0
	pbFixed64Wire      = 1
	pbLengthPrefixWire = 2
	pbFixed32Wire      = 5
	pbFixed64Bytes     = 8
	pbFixed32Bytes     = 4
)

func decodePB(encoded []byte) (pbMessage, error) {
	var message pbMessage
	rest := encoded
	for len(rest) > 0 {
		tag, tagBytes := binary.Uvarint(rest)
		if tagBytes <= 0 {
			return nil, errors.New("bad protocol buffer tag")
		}
		rest = rest[tagBytes:]
		field := pbField{number: int(tag >> pbWireTypeBits)}
		switch wireType := tag & pbWireTypeMask; wireType {
		case pbVarintWire:
			var varintBytes int
			if field.varint, varintBytes = binary.Uvarint(rest); varintBytes <= 0 {
				return nil, errors.New("bad protocol buffer varint")
			}
			rest = rest[varintBytes:]
		case pbFixed64Wire, pbFixed32Wire:
			fixedBytes := pbFixed64Bytes
			if wireType == pbFixed32Wire {
				fixedBytes = pbFixed32Bytes
			}
			if len(rest) < fixedBytes {
				return nil, errors.New("short protocol buffer field")
			}
			rest = rest[fixedBytes:]
		case pbLengthPrefixWire:
			length, lengthBytes := binary.Uvarint(rest)
			if lengthBytes <= 0 || uint64(len(rest)-lengthBytes) < length {
				return nil, errors.New("bad protocol buffer length")
			}
			end := lengthBytes + int(length)
			field.bytes, rest = rest[lengthBytes:end], rest[end:]
		default:
			return nil, fmt.Errorf("unsupported protocol buffer wire type %d", wireType)
		}
		message = append(message, field)
	}
	return message, nil
}

func (m pbMessage) integer(number int) int64 {
	for _, field := range m {
		if field.number == number && field.bytes == nil {
			return int64(field.varint)
		}
	}
	return 0
}

func (m pbMessage) text(number int) string {
	for _, field := range m {
		if field.number == number && field.bytes != nil {
			return string(field.bytes)
		}
	}
	return ""
}

// message is the first field of that number that decodes as a message; none when there is no such field.
func (m pbMessage) message(number int) pbMessage {
	if all := m.messages(number); len(all) > 0 {
		return all[0]
	}
	return nil
}

func (m pbMessage) messages(number int) []pbMessage {
	var decoded []pbMessage
	for _, field := range m {
		if field.number == number && field.bytes != nil {
			if message, err := decodePB(field.bytes); err == nil {
				decoded = append(decoded, message)
			}
		}
	}
	return decoded
}

// pbTime is zero for a message without seconds.
func pbTime(timestamp pbMessage) time.Time {
	if seconds := timestamp.integer(timestampSecondsField); seconds > 0 {
		return time.Unix(seconds, timestamp.integer(timestampNanosecondField))
	}
	return time.Time{}
}
