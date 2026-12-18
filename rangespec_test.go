package main

import (
	"reflect"
	"testing"
)

func TestParseRange(t *testing.T) {
	cases := []struct {
		spec string
		want []int
	}{
		{"", []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}},
		{"3-5", []int{3, 4, 5}},
		{"8-", []int{8, 9, 10}},
		{"-3", []int{1, 2, 3}},
		{"7", []int{7}},
		{"9,1,3-4,4", []int{1, 3, 4, 9}},
		{"8-50", []int{8, 9, 10}},
	}
	for _, c := range cases {
		got, err := parseRange(c.spec, 10)
		if err != nil {
			t.Fatalf("%q: %v", c.spec, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: got %v, want %v", c.spec, got, c.want)
		}
	}

	for _, bad := range []string{"0", "11", "5-2", "a-3", "x"} {
		if _, err := parseRange(bad, 10); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}
