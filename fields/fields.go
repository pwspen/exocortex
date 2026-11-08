// Package fields describes flat settings once, for both the settings page,
// which draws a form from the descriptors, and the server, which checks what
// the form saves against the same ones. See README.md.
package fields

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// The kinds of field. Number is whole; Decimal also accepts finite fractions.
const (
	Number  = "number"
	Decimal = "decimal"
	Text    = "text"
	Choice  = "choice"
	Bool    = "bool"
)

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Field struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
	Kind  string `json:"kind"`
	// Min and Max bound a number. Max 0 leaves it unbounded.
	Min int `json:"min"`
	Max int `json:"max,omitempty"`
	// Choices are a choice's options.
	Choices     []Option `json:"choices,omitempty"`
	Placeholder string   `json:"placeholder,omitempty"`
	// Suggest offers values for a text field without limiting it to them.
	Suggest []string `json:"suggest,omitempty"`
	// CheckText rejects a text value. Empty text is never checked.
	CheckText func(string) error `json:"-"`
}

// Section is one form: a paragraph about it and its fields.
type Section struct {
	Help   string  `json:"help,omitempty"`
	Fields []Field `json:"fields"`
}

// Check returns the values as their kinds' Go types: int, string or bool. Each
// field needs a value, and nothing else may come.
func (s Section) Check(values map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for _, f := range s.Fields {
		v, ok := values[f.Key]
		if !ok {
			return nil, fmt.Errorf("%s is missing", f.Label)
		}
		clean, err := f.check(v)
		if err != nil {
			return nil, err
		}
		out[f.Key] = clean
	}
	for k := range values {
		if !slices.ContainsFunc(s.Fields, func(f Field) bool { return f.Key == k }) {
			return nil, fmt.Errorf("unknown setting %q", k)
		}
	}
	return out, nil
}

func (f Field) check(v any) (any, error) {
	switch f.Kind {
	case Number, Decimal:
		n, ok := v.(float64)
		if i, isInt := v.(int); isInt {
			n, ok = float64(i), true
		}
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("%s needs a finite number", f.Label)
		}
		if f.Kind == Number && n != math.Trunc(n) {
			return nil, fmt.Errorf("%s needs a whole number", f.Label)
		}
		if n < float64(f.Min) || (f.Max > 0 && n > float64(f.Max)) {
			if f.Max > 0 {
				return nil, fmt.Errorf("%s needs to be from %d to %d", f.Label, f.Min, f.Max)
			}
			return nil, fmt.Errorf("%s needs to be at least %d", f.Label, f.Min)
		}
		if f.Kind == Decimal {
			return n, nil
		}
		return int(n), nil
	case Text:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s needs text", f.Label)
		}
		s = strings.TrimSpace(s)
		if s != "" && f.CheckText != nil {
			if err := f.CheckText(s); err != nil {
				return nil, fmt.Errorf("%s: %w", f.Label, err)
			}
		}
		return s, nil
	case Choice:
		s, ok := v.(string)
		if !ok || !slices.ContainsFunc(f.Choices, func(o Option) bool { return o.Value == s }) {
			return nil, fmt.Errorf("%s needs one of its choices", f.Label)
		}
		return s, nil
	case Bool:
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("%s needs to be on or off", f.Label)
		}
		return b, nil
	}
	return nil, fmt.Errorf("%s has unknown kind %q", f.Label, f.Kind)
}

// Values are a section's current values, from a struct whose json tags are the
// fields' keys, or from saved values, with each missing one at its zero.
func (s Section) Values(v any) map[string]any {
	var saved map[string]any
	if b, err := json.Marshal(v); err == nil {
		_ = json.Unmarshal(b, &saved)
	}
	out := map[string]any{}
	for _, f := range s.Fields {
		if x, ok := saved[f.Key]; ok {
			out[f.Key] = x
			continue
		}
		switch f.Kind {
		case Number, Decimal:
			out[f.Key] = f.Min
		case Bool:
			out[f.Key] = false
		case Choice:
			if len(f.Choices) > 0 {
				out[f.Key] = f.Choices[0].Value
			}
		default:
			out[f.Key] = ""
		}
	}
	return out
}

// Into fills a struct whose json tags are the fields' keys from checked values.
func Into(values map[string]any, dst any) error {
	b, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}
