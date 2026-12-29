package session

import (
	"encoding/json"
	"path/filepath"

	"github.com/taseenb/abox/cli/internal/box"
	"github.com/taseenb/abox/cli/internal/sys"
)

// HomeJSONMax is the most HomeCost reads of the person's file.
const HomeJSONMax = 4 << 20

// The notes HomeCost gives instead of a cost.
const (
	CostNotReported  = "not reported"
	CostSubscription = "covered by the subscription"
)

// HomeCost is the cost the harness wrote in a JSON file of the person's home (the block's cost.home_json): the number
// at at, {folder} the session's folder. Root reads it through the home's opener (the person owns it: no link followed,
// at most HomeJSONMax bytes). Known only when the value is a number. On a box signed in to a subscription (signedIn)
// the note is CostSubscription and no cost is read; else an unread file or value is CostNotReported.
func HomeCost(home *sys.Home, dev box.DevAccount, file string, at []string, folder string, signedIn bool) (usd float64, known bool, note string) {
	if signedIn {
		return 0, false, CostSubscription
	}
	if len(at) == 0 {
		return 0, false, CostNotReported
	}
	// only this folder's entry is read: another project's odd value changes nothing
	var holder map[string]any
	if json.Unmarshal(HomeObject(home, dev, file, at, folder), &holder) != nil {
		return 0, false, CostNotReported
	}
	cost, ok := holder[at[len(at)-1]].(float64)
	if !ok {
		return 0, false, CostNotReported
	}
	return cost, true, ""
}

// HomeObject is the object holding the cost (at less its last key) in the person's file as written (nil when unread),
// read as HomeCost reads it: an object the same before and after a session means the session wrote no cost of its own
// (it ended before the harness saved it), so its cost is an earlier session's.
func HomeObject(home *sys.Home, dev box.DevAccount, file string, at []string, folder string) json.RawMessage {
	data, err := home.ReadRegularLimit(filepath.Join(dev.Home, file), HomeJSONMax)
	if err != nil || len(at) == 0 {
		return nil
	}
	raw := json.RawMessage(data)
	for _, key := range at[:len(at)-1] {
		if key == "{folder}" {
			key = folder
		}
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil {
			return nil
		}
		if raw = object[key]; raw == nil {
			return nil
		}
	}
	return raw
}
