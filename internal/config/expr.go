package config

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Values finds a value by its path, such as "audio.level" or "item.name".
type Values interface {
	Value(path string) any
}

// Expr is a condition: tests joined with " and ". The empty one is false.
type Expr []test

type test struct {
	path string
	not  bool
	op   byte // 0, =, ~ (contains), < or >
	want string
}

// ParseExpr reads tests such as "audio.muted", "!audio.muted", "media.app=spotify", "audio.output~FiiO" and
// "system.cpu>90".
func ParseExpr(text string) (Expr, error) {
	if text == "" {
		return nil, nil
	}
	var e Expr
	for part := range strings.SplitSeq(text, " and ") {
		var t test
		t.path, t.not = strings.CutPrefix(strings.TrimSpace(part), "!")
		if i := strings.IndexAny(t.path, "=~<>"); i >= 0 {
			t.path, t.op, t.want = strings.TrimSpace(t.path[:i]), t.path[i], strings.TrimSpace(t.path[i+1:])
		}
		if t.path == "" || strings.Contains(t.path, " ") {
			return nil, fmt.Errorf("%q is no condition", part)
		}
		if t.op == '<' || t.op == '>' {
			if _, err := strconv.ParseFloat(t.want, 64); err != nil {
				return nil, fmt.Errorf("%q needs a number", part)
			}
		}
		e = append(e, t)
	}
	return e, nil
}

// True checks the condition.
func (e Expr) True(v Values) bool {
	for _, t := range e {
		if t.true(v.Value(t.path)) == t.not {
			return false
		}
	}
	return len(e) > 0
}

func (t test) true(value any) bool {
	switch t.op {
	case '=':
		return Text(value) == t.want
	case '~':
		return strings.Contains(strings.ToLower(Text(value)), strings.ToLower(t.want))
	case '<', '>':
		number, ok := Number(value)
		want, _ := strconv.ParseFloat(t.want, 64) // ParseExpr has checked it
		return ok && (t.op == '<' && number < want || t.op == '>' && number > want)
	}
	switch value := value.(type) {
	case nil:
		return false
	case bool:
		return value
	case string:
		return value != ""
	case []any:
		return len(value) > 0
	}
	number, ok := Number(value)
	return !ok || number != 0
}

// Number is a value as a number.
func Number(value any) (float64, bool) {
	switch value := value.(type) {
	case float64:
		return value, true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	case string:
		number, err := strconv.ParseFloat(value, 64)
		return number, err == nil
	}
	return 0, false
}

// Text is a value as a person reads it: a number has no fraction.
func Text(value any) string {
	switch value := value.(type) {
	case nil:
		return ""
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	case []any:
		return strconv.Itoa(len(value))
	}
	if number, ok := Number(value); ok {
		return strconv.FormatFloat(math.Round(number), 'f', -1, 64)
	}
	return fmt.Sprint(value)
}

// Fill puts values in the place of {path}. quote is for a shell, or nil.
func Fill(text string, v Values, quote func(string) string) string {
	if !strings.Contains(text, "{") {
		return text
	}
	var out strings.Builder
	for {
		before, rest, ok := strings.Cut(text, "{")
		path, after, closed := strings.Cut(rest, "}")
		name, form, _ := strings.Cut(path, "|")
		// The braces of a shell or awk stay: a path has a dot. {to} is the new level of a slider.
		if !ok || !closed || name != "to" && !strings.Contains(name, ".") || strings.ContainsAny(name, " \n\"'$") {
			if ok {
				out.WriteString(before + "{")
				text = rest
				continue
			}
			out.WriteString(text)
			return out.String()
		}
		value := format(v.Value(name), form)
		if quote != nil {
			value = quote(value)
		}
		out.WriteString(before + value)
		text = after
	}
}

// format shows a value in one of the forms of {path|form}.
func format(value any, form string) string {
	number, ok := Number(value)
	if form == "" || !ok {
		return Text(value)
	}
	clock := func(seconds float64) string {
		s := int(max(seconds, 0))
		if s >= 3600 {
			return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
		}
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	age := float64(time.Now().Unix()) - number
	switch form {
	case "time": // seconds
		return clock(number)
	case "since": // from a Unix time
		return clock(age)
	case "ago":
		switch {
		case age < 60:
			return "now"
		case age < 3600:
			return fmt.Sprintf("%d min", int(age/60))
		case age < 48*3600:
			return fmt.Sprintf("%d h", int(age/3600))
		}
		return fmt.Sprintf("%d days", int(age/86400))
	case "size": // bytes
		for _, unit := range []string{"B", "KB", "MB", "GB"} {
			if number < 1000 {
				return fmt.Sprintf("%.0f %s", number, unit)
			}
			number /= 1000
		}
		return fmt.Sprintf("%.1f TB", number)
	}
	return Text(value)
}

// Quote makes one word of a shell from any text.
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
