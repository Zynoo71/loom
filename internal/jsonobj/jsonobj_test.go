package jsonobj

import "testing"

func TestEditKeepsMemberOrderAndShellCharacters(t *testing.T) {
	object, err := Parse([]byte(`{"b": 1, "a": {"x": "y"}, "c": "!op read a && b > c"}`))
	if err != nil {
		t.Fatal(err)
	}
	object.Set("a", 2)
	object.Set("d", "<new>")
	object.Del("b")
	text, _ := object.MarshalJSON()
	if got := string(text); got != `{"a":2,"c":"!op read a && b > c","d":"<new>"}` {
		t.Errorf("got %s", got)
	}
	if _, err := Parse([]byte(`{"a": 1} {}`)); err == nil {
		t.Error("text after the object should be an error")
	}
	if empty, err := Parse(nil); err != nil || len(empty) != 0 {
		t.Errorf("empty text: %v %v", empty, err)
	}
}
