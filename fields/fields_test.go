package fields

import (
	"errors"
	"math"
	"testing"
)

func TestDecimal(t *testing.T) {
	f := Field{Kind: Decimal, Min: 1, Max: 32}
	if got, err := f.check(1.5); err != nil || got != 1.5 {
		t.Fatalf("fraction rejected: %v %v", got, err)
	}
	for _, n := range []float64{0, 33, math.NaN(), math.Inf(1)} {
		if _, err := f.check(n); err == nil {
			t.Fatalf("accepted %v", n)
		}
	}
}

func TestMultiline(t *testing.T) {
	f := Field{Kind: Multiline, Label: "M"}
	if got, err := f.check(" one\ntwo \n"); err != nil || got != "one\ntwo" {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := f.check(3.0); err == nil {
		t.Fatal("accepted a number")
	}
}

func TestCheck(t *testing.T) {
	s := Section{Fields: []Field{
		{Key: "n", Label: "N", Kind: Number, Min: 1, Max: 5},
		{Key: "t", Label: "T", Kind: Text, CheckText: func(v string) error {
			if v == "bad" {
				return errors.New("bad")
			}
			return nil
		}},
		{Key: "b", Label: "B", Kind: Bool},
	}}
	got, err := s.Check(map[string]any{"n": 3.0, "t": " x ", "b": true})
	if err != nil || got["n"] != 3 || got["t"] != "x" || got["b"] != true {
		t.Fatalf("got %v, %v", got, err)
	}
	good := map[string]any{"n": 3.0, "t": "", "b": false}
	for key, bad := range map[string]any{"n": 6.0, "t": "bad", "b": "yes"} {
		v := map[string]any{}
		for k, x := range good {
			v[k] = x
		}
		v[key] = bad
		if _, err := s.Check(v); err == nil {
			t.Errorf("%s = %v passed", key, bad)
		}
	}
	if _, err := s.Check(map[string]any{"n": 2.5, "t": "", "b": false}); err == nil {
		t.Error("a fraction passed as a whole number")
	}
	if _, err := s.Check(map[string]any{"t": "", "b": false}); err == nil {
		t.Error("a missing field passed")
	}
	extra := map[string]any{"n": 1.0, "t": "", "b": false, "x": 1.0}
	if _, err := s.Check(extra); err == nil {
		t.Error("an unknown key passed")
	}
}

func TestValues(t *testing.T) {
	s := Section{Fields: []Field{
		{Key: "n", Kind: Number, Min: 2},
		{Key: "t", Kind: Text},
		{Key: "b", Kind: Bool},
	}}
	got := s.Values(map[string]any{"t": "kept", "other": 1})
	if got["n"] != 2 || got["t"] != "kept" || got["b"] != false || len(got) != 3 {
		t.Fatalf("got %v", got)
	}
}
