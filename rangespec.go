package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// parseRange turns a spec like "3-10", "5-", "-4", "1,3,7-9" into sorted,
// deduplicated 1-based indexes within [1, total].
func parseRange(spec string, total int) ([]int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "*" || strings.EqualFold(spec, "all") {
		return seq(1, total), nil
	}
	seen := make(map[int]bool)
	var out []int
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		lo, hi, err := parsePart(part, total)
		if err != nil {
			return nil, err
		}
		for i := lo; i <= hi; i++ {
			if !seen[i] {
				seen[i] = true
				out = append(out, i)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("plage vide : %q", spec)
	}
	slices.Sort(out)
	return out, nil
}

func parsePart(part string, total int) (int, int, error) {
	num := func(s string, def int) (int, error) {
		s = strings.TrimSpace(s)
		if s == "" {
			return def, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 {
			return 0, fmt.Errorf("numéro invalide %q dans %q", s, part)
		}
		return n, nil
	}

	lo, hi := 0, 0
	var err error
	if a, b, ok := strings.Cut(part, "-"); ok {
		if lo, err = num(a, 1); err != nil {
			return 0, 0, err
		}
		if hi, err = num(b, total); err != nil {
			return 0, 0, err
		}
	} else {
		if lo, err = num(part, 0); err != nil {
			return 0, 0, err
		}
		hi = lo
	}

	if lo > total {
		return 0, 0, fmt.Errorf("%q dépasse la playlist (%d vidéos)", part, total)
	}
	if hi > total {
		hi = total
	}
	if lo > hi {
		return 0, 0, fmt.Errorf("plage inversée %q", part)
	}
	return lo, hi, nil
}

func seq(lo, hi int) []int {
	out := make([]int, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		out = append(out, i)
	}
	return out
}
