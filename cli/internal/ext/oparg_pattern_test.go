package ext

import "testing"

// A value its pattern refuses is said with the argument's description, never the value.
func TestAPatternRefusalSaysWhatTheArgumentIs(t *testing.T) {
	o := AdminOp{Args: map[string]OpArg{"app_id": {Type: "string", Pattern: "^[1-9][0-9]*$", Description: "The App's numeric App ID."}}}
	err := DecodeOpArgs(o, map[string]any{"app_id": "my-app"})
	if err == nil || err.Error() != "app_id does not match its pattern: The App's numeric App ID." {
		t.Fatalf("%v", err)
	}
}
