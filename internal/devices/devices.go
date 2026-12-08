// Package devices picks physical microphones out of pw-dump output.
package devices

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/i-skidanov/spoka/internal/config"
)

// Mic is a physical microphone that Spoka can filter.
type Mic struct {
	Name        string
	Description string
}

// entry is one object of a pw-dump top-level array.
type entry struct {
	ID   *int   `json:"id"`
	Type string `json:"type"`
	Info struct {
		Props struct {
			Class       string `json:"media.class"`
			Name        string `json:"node.name"`
			Description string `json:"node.description"`
			Virtual     bool   `json:"node.virtual"`
		} `json:"props"`
	} `json:"info"`
}

// Parse returns the physical microphones in the final state of pw-dump JSON output.
func Parse(data []byte) ([]Mic, error) {
	entries, err := finalState(data)
	if err != nil {
		return nil, err
	}
	var mics []Mic
	for _, e := range entries {
		if !isPhysicalMic(e) {
			continue
		}
		p := e.Info.Props
		if p.Description == "" {
			p.Description = p.Name
		}
		mics = append(mics, Mic{Name: p.Name, Description: p.Description})
	}
	// Stable sort keeps duplicates in input order, so Compact keeps the first one.
	slices.SortStableFunc(mics, func(a, b Mic) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(mics, func(a, b Mic) bool { return a.Name == b.Name }), nil
}

// finalState decodes pw-dump output: one or more top-level arrays, where a later
// object with the same id replaces the earlier one and an object with
// "info": null removes it. Entries keep the order their id first appeared in.
func finalState(data []byte) ([]entry, error) {
	var entries []entry
	at := map[int]int{} // id -> index in entries
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var raws []json.RawMessage
		err := dec.Decode(&raws)
		if err == io.EOF {
			break
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			err = errors.New("unexpected end of JSON input")
		}
		if err != nil {
			return nil, fmt.Errorf("parse pw-dump: %w", err)
		}
		for _, raw := range raws {
			var e entry
			// A malformed entry is skipped so one bad node cannot hide the good mics.
			if json.Unmarshal(raw, &e) != nil {
				continue
			}
			// A removal ("info": null) replaces the node with an empty entry, which is no mic.
			if e.ID != nil {
				if i, ok := at[*e.ID]; ok {
					entries[i] = e
					continue
				}
				at[*e.ID] = len(entries)
			}
			entries = append(entries, e)
		}
	}
	return entries, nil
}

// isPhysicalMic reports whether e is a real capture node: not a sink, stream,
// virtual or monitor source, and not Spoka's own output node.
func isPhysicalMic(e entry) bool {
	p := e.Info.Props
	return e.Type == "PipeWire:Interface:Node" && p.Class == "Audio/Source" && !p.Virtual &&
		p.Name != "" && p.Name != config.OwnNode && !strings.HasSuffix(p.Name, ".monitor")
}

// Choose returns the mic whose Name equals saved, or the first mic when saved is not listed.
func Choose(mics []Mic, saved string) (Mic, error) {
	for _, m := range mics {
		if m.Name == saved {
			return m, nil
		}
	}
	if len(mics) == 0 {
		return Mic{}, errors.New("no physical microphone found")
	}
	return mics[0], nil
}
