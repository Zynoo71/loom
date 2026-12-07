// Package jsonobj is a JSON object that keeps its members in the order they were written: Loom changes a few
// members of files people also edit by hand (providers.json, the agents' settings) and leaves the rest as it was.
package jsonobj

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
)

type Object []Member

type Member struct {
	Key   string
	Value json.RawMessage
}

// Parse reads empty text as an empty object.
func Parse(text []byte) (Object, error) {
	object := Object{}
	if len(bytes.TrimSpace(text)) == 0 {
		return object, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(text))
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		object = append(object, Member{key.(string), value})
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("text after the JSON object")
	}
	return object, nil
}

func (o *Object) UnmarshalJSON(text []byte) error {
	parsed, err := Parse(text)
	*o = parsed
	return err
}

func (o Object) MarshalJSON() ([]byte, error) {
	var text bytes.Buffer
	text.WriteByte('{')
	for i, member := range o {
		if i > 0 {
			text.WriteByte(',')
		}
		text.Write(Encode(member.Key))
		text.WriteByte(':')
		text.Write(member.Value)
	}
	text.WriteByte('}')
	return text.Bytes(), nil
}

// Get is nil when the member is absent.
func (o Object) Get(key string) json.RawMessage {
	for _, member := range o {
		if member.Key == key {
			return member.Value
		}
	}
	return nil
}

// String is "" when the member is absent or not a string.
func (o Object) String(key string) string {
	var text string
	_ = json.Unmarshal(o.Get(key), &text)
	return text
}

// Object is empty when the member is absent.
func (o Object) Object(key string) (Object, error) {
	nested, err := Parse(o.Get(key))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", key, err)
	}
	return nested, nil
}

// Set replaces a member in place, or adds it at the end. A json.RawMessage is stored as it is; anything else is
// encoded.
func (o *Object) Set(key string, value any) {
	raw, isRawJSON := value.(json.RawMessage)
	if !isRawJSON {
		raw = Encode(value)
	}
	for i, member := range *o {
		if member.Key == key {
			(*o)[i].Value = raw
			return
		}
	}
	*o = append(*o, Member{key, raw})
}

func (o *Object) Del(key string) {
	for i, member := range *o {
		if member.Key == key {
			*o = slices.Delete(*o, i, i+1)
			return
		}
	}
}

// Encode does not escape <, > and &, which hand-edited files may hold in shell commands (an apiKey of
// "!op read …").
func Encode(value any) json.RawMessage {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return bytes.TrimSpace(encoded.Bytes())
}
