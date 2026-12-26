package deck

import (
	"strconv"
	"strings"
	"time"
)

// store is the newest values of all sources.
type store map[string]map[string]any

// update takes news of a source: nil values mean that it is gone.
func (s store) update(name string, values map[string]any) {
	if values == nil {
		delete(s, name)
		return
	}
	if s[name] == nil {
		s[name] = map[string]any{}
	}
	for field, value := range values {
		if value == nil {
			delete(s[name], field)
		} else {
			s[name][field] = value
		}
	}
}

// Value finds "source.field", and deeper with more dots.
func (s store) Value(path string) any {
	first, rest, more := strings.Cut(path, ".")
	table, ok := s[first]
	if !ok {
		return nil
	}
	if !more {
		return table
	}
	return find(table, rest)
}

func find(in any, path string) any {
	for step := range strings.SplitSeq(path, ".") {
		switch at := in.(type) {
		case map[string]any:
			in = at[step]
		case []any:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(at) {
				return nil
			}
			in = at[i]
		default:
			return nil
		}
	}
	return in
}

// tellTime sets the values of the clock.
func (s store) tellTime(now time.Time) {
	digits := []any{}
	for _, digit := range now.Format("1504") {
		digits = append(digits, string(digit))
	}
	s["clock"] = map[string]any{
		"digits": digits,
		"time":   now.Format("15:04"), "hour": now.Format("15"), "minute": now.Format("04"),
		"day": now.Format("Monday"), "date": now.Format("2 Jan"),
	}
}

// scope is the store together with the item that a key shows, and the level that a slider sets.
type scope struct {
	store
	item any
	to   any
}

func (s scope) Value(path string) any {
	if path == "to" {
		return s.to
	}
	if rest, ok := strings.CutPrefix(path, "item."); ok {
		return find(s.item, rest)
	}
	return s.store.Value(path)
}
