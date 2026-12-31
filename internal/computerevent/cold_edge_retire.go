package computerevent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

const ColdEdgeRetireMaxItems = 1024

// ColdEdgeRetireProjection names candidates. Only the graph at this tape
// position determines which rows are still eligible.
type ColdEdgeRetireProjection struct {
	OwnerID    string   `json:"owner_id"`
	ComputerID string   `json:"computer_id"`
	Mode       string   `json:"mode"`
	EdgeIDs    []string `json:"edge_ids"`
}

func (p ColdEdgeRetireProjection) Validate() error {
	clean := func(s string) bool { return s != "" && utf8.ValidString(s) && strings.TrimSpace(s) == s }
	if !clean(p.OwnerID) || !clean(p.ComputerID) || len(p.EdgeIDs) < 1 || len(p.EdgeIDs) > ColdEdgeRetireMaxItems {
		return errors.New("cold edge retirement: invalid scope or size")
	}
	if p.Mode != "orphan" && p.Mode != "wm_unused" {
		return errors.New("cold edge retirement: invalid mode")
	}
	prev := ""
	for i, id := range p.EdgeIDs {
		if !clean(id) || id <= prev {
			return fmt.Errorf("cold edge retirement: invalid or unordered ID %d", i)
		}
		prev = id
	}
	return nil
}

// Reject invalid wire bytes before encoding/json can replace them with U+FFFD,
// including when the projection is nested in a host request.
func (p *ColdEdgeRetireProjection) UnmarshalJSON(raw []byte) error {
	if !utf8.Valid(raw) {
		return errors.New("cold edge retirement: invalid UTF-8")
	}
	type wire ColdEdgeRetireProjection
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode((*wire)(p))
}

func DecodeColdEdgeRetire(body json.RawMessage) (ColdEdgeRetireProjection, error) {
	var p ColdEdgeRetireProjection
	d := json.NewDecoder(bytes.NewReader(body))
	if err := d.Decode(&p); err != nil {
		return p, err
	}
	if d.Decode(new(json.RawMessage)) != io.EOF {
		return p, errors.New("cold edge retirement: trailing data")
	}
	return p, p.Validate()
}
