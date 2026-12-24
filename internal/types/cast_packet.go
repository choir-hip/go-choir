package types

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ParseCastBody lifts the fields a Cast's packet names into the typed Cast
// body. A packet without hypotheses is an empty Cast body; the packet itself
// stays the record's directive body. The cell's choir.Cast and the reducer's
// records commit both call it, so a malformed packet is refused in the cell
// with the same rule and words the commit uses.
func ParseCastBody(raw string) (*CommitmentCast, error) {
	raw = strings.TrimSpace(raw)
	cast := &CommitmentCast{}
	if raw == "" || raw == "null" {
		return cast, nil
	}
	var probe struct {
		Hypotheses    []CastHypothesis  `json:"hypotheses"`
		Uncertainties []CastUncertainty `json:"uncertainties"`
		Revisions     []CastRevision    `json:"revisions"`
		Withdrawals   []CastWithdrawal  `json:"withdrawals"`
		Captures      []string          `json:"captures"`
		Publish       string            `json:"publish"`
		MainPoint     string            `json:"main_point"`
		Succeeds      string            `json:"succeeds"`
	}
	if err := json.Unmarshal([]byte(raw), &probe); err != nil {
		var wrong *json.UnmarshalTypeError
		if errors.As(err, &wrong) {
			if wrong.Field == "" {
				return nil, fmt.Errorf("a Cast's packet is a JSON %s, not an object; pass the packet as a JSON object (a Go map literal or a JSON string)", wrong.Value)
			}
			return nil, fmt.Errorf("a Cast's packet field %s is a %s; it must be a %s", wrong.Field, wrong.Value, jsonKindName(wrong.Type))
		}
		return nil, fmt.Errorf("a Cast's packet is not JSON: %w; pass the packet as a JSON object (a Go map literal or a JSON string)", err)
	}
	cast.Hypotheses, cast.Uncertainties, cast.Revisions, cast.Withdrawals = probe.Hypotheses, probe.Uncertainties, probe.Revisions, probe.Withdrawals
	// The opening-Cast fields (A6'): capture ids and the publish mode.
	for _, id := range probe.Captures {
		if id = strings.TrimSpace(id); id != "" {
			cast.Captures = append(cast.Captures, id)
		}
	}
	cast.MainPoint, cast.Succeeds = strings.TrimSpace(probe.MainPoint), strings.TrimSpace(probe.Succeeds)
	switch publish := strings.TrimSpace(probe.Publish); publish {
	case "", CastPublishAuto:
		cast.Publish = publish
	default:
		return nil, fmt.Errorf("a Cast's publish is %q; the only publish mode is %q", publish, CastPublishAuto)
	}
	return cast, nil
}

// jsonKindName names the JSON value a Go type decodes from, in the words a
// cell's author writes.
func jsonKindName(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return "list"
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "true or false value"
	case reflect.Struct, reflect.Map:
		return "map"
	default:
		return "number"
	}
}
