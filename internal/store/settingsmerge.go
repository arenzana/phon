// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// mergeSettings applies patch to settings, key by key: a nested object is
// merged into the object there, null removes a key, any other value
// replaces it. Each changed key (as its dotted path, "audio.bleep") is
// stamped with at in times, and a change older than the key's stamp is
// ignored: the latest change of each key wins, whatever order devices
// send them in.
func mergeSettings(settings, times map[string]any, patch map[string]any, at int64, prefix string) {
	for k, v := range patch {
		path := prefix + k
		if sub, ok := v.(map[string]any); ok {
			cur, ok := settings[k].(map[string]any)
			if !ok {
				if stamp(times, path) > at {
					continue // a newer change set this key to something else
				}
				cur = map[string]any{}
				settings[k] = cur
			}
			mergeSettings(cur, times, sub, at, path+".")
			continue
		}
		if stamp(times, path) > at || newerBelow(times, path+".", at) {
			continue
		}
		if v == nil {
			delete(settings, k)
		} else {
			settings[k] = v
		}
		times[path] = at
		for p := range times { // the old children are gone with it
			if strings.HasPrefix(p, path+".") {
				delete(times, p)
			}
		}
	}
}

func stamp(times map[string]any, path string) int64 {
	switch t := times[path].(type) {
	case json.Number:
		n, _ := t.Int64()
		return n
	case float64:
		return int64(t)
	case int64:
		return t
	}
	return 0
}

// newerBelow: a key inside path changed after at (replacing the whole
// object then would undo it).
func newerBelow(times map[string]any, prefix string, at int64) bool {
	for p := range times {
		if strings.HasPrefix(p, prefix) && stamp(times, p) > at {
			return true
		}
	}
	return false
}

func decodeObject(b []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var m map[string]any
	if err := d.Decode(&m); err != nil || m == nil {
		return nil, fmt.Errorf("settings must be a JSON object")
	}
	return m, nil
}

// leafTimes stamps every leaf of settings with at (a whole-object replace).
func leafTimes(times map[string]any, settings map[string]any, at int64, prefix string) {
	for k, v := range settings {
		if sub, ok := v.(map[string]any); ok && len(sub) > 0 {
			leafTimes(times, sub, at, prefix+k+".")
			continue
		}
		times[prefix+k] = at
	}
}
