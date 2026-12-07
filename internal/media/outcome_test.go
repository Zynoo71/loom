package media

import "encoding/json"

// outcome is a call's result as the tests check it: a status, and the answer or {"error": {"message"}}.
func outcome(answer []byte, err error) (int, map[string]any) {
	if err != nil {
		return StatusOf(err), map[string]any{"error": map[string]any{"message": err.Error()}}
	}
	var out map[string]any
	_ = json.Unmarshal(answer, &out)
	return 200, out
}

func taskOutcome(taskID string, err error) (int, map[string]any) {
	answer, _ := json.Marshal(map[string]string{"id": taskID})
	return outcome(answer, err)
}
