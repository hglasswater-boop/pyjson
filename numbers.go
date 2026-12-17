package pyjson

// Number spelling that matches CPython. Both the writer side (the canonical
// JSON in internal/manifest) and these parser diagnostics (Python prints a bad
// record_type with repr) need the same bytes for one decoded number, and every
// reader and writer imports this package rather than the other way round, so
// the rules live here. Nothing here knows what a record is: it turns a decoded
// value into the text CPython's str() would show.

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// NumberText returns the bytes CPython's json.dumps writes for a decoded numeric token. For every
// finite value that is also the text repr() shows - Python parses each number before writing it, so
// "1E+00" becomes "1.0", "-0" becomes "0", and an out-of-range literal such as "1e400" becomes
// Infinity (float() overflow, then dumped). Integers keep their exact value with arbitrary precision.
// The three non-finite literals are where the two spellings part: json.dumps writes NaN / Infinity
// while repr writes nan / inf, and FloatRepr is the json side of that. Passing raw text through would
// emit bytes neither implementation can read back after a save.
func NumberText(text string) (string, error) {
	if text == "" {
		return "", fmt.Errorf("canonical JSON: empty number")
	}
	switch text {
	case "NaN", "Infinity", "-Infinity":
		// The non-finite literals CPython's json writes and reads.
		return text, nil
	}
	if !ValidJSONNumber(text) {
		return "", fmt.Errorf("canonical JSON: not a JSON number: %q", text)
	}
	body := strings.TrimPrefix(text, "-")
	if IntegerDigits(body) {
		value, ok := new(big.Int).SetString(text, 10)
		if !ok {
			return "", fmt.Errorf("canonical JSON: bad integer %q", text)
		}
		// The conversion limit applies to the decimal text str(int) produces,
		// which is the canonical form - leading zeros in a supplied token are
		// gone by then. A value that really is that long cannot be written.
		canonical := value.String()
		if len(strings.TrimPrefix(canonical, "-")) > MaxIntegerDigits {
			return "", ErrTooManyDigits
		}
		return canonical, nil
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err != nil {
		// Range errors still yield the correct boundary value (+/-Inf, 0),
		// which is exactly what Python's float() produces for these literals.
		if !strings.Contains(err.Error(), "out of range") {
			return "", fmt.Errorf("canonical JSON: bad number %q", text)
		}
	}
	return FloatRepr(parsed), nil
}

// ValidJSONNumber applies the JSON number grammar (Go's ParseFloat is looser:
// it takes "1.", "+1", hex floats and Go's underscore rules). Leading zeros
// are accepted here so an API-supplied "01" normalizes to "1" instead of
// failing; a file written by json.dumps never contains them. Reading the
// exponent is looser than the grammar in one place too: a "+" is stripped and
// then a "-" from it, so "1e+-2" passes here while strict JSON refuses it. No
// caller keeps such a value - NumberText above, and internal/manifest's
// intFromFloatText, both convert after this check and refuse it (measured:
// NumberText says bad number "1e+-2"). What differs is which refusal a caller
// reports, not whether anything stands, and it is the first thing to tighten
// if this becomes a package other projects read.
func ValidJSONNumber(text string) bool {
	body := strings.TrimPrefix(text, "-")
	if body == "" {
		return false
	}
	mantissa := body
	exponent := ""
	if index := strings.IndexAny(body, "eE"); index >= 0 {
		mantissa = body[:index]
		exponent = body[index+1:]
		exp := strings.TrimPrefix(exponent, "+")
		exp = strings.TrimPrefix(exp, "-")
		if !IntegerDigits(exp) {
			return false
		}
	}
	if dot := strings.Index(mantissa, "."); dot >= 0 {
		whole, frac := mantissa[:dot], mantissa[dot+1:]
		if !IntegerDigits(frac) {
			return false
		}
		if dot == 0 {
			return false // ".5" is not JSON
		}
		return IntegerDigits(whole)
	}
	return IntegerDigits(mantissa)
}

// IsIntegerToken matches JSON's integer grammar: optional '-', then digits.
func IsIntegerToken(text string) bool {
	body := strings.TrimPrefix(text, "-")
	return body != "" && IntegerDigits(body)
}

// IntegerDigits reports a non-empty run of ASCII decimal digits.
func IntegerDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// FloatRepr is the float text of json.dumps - the spelling a later json.loads reads back. repr() uses
// the lowercase words (nan, inf) for the same values, and this package keeps that second spelling in
// reprFloat for the messages Python builds with repr(). Shortest round-trip digits, exponential when
// |v| >= 1e16 or 0 < |v| < 1e-4, and always a decimal point in fixed form. encoding/json's null for
// a non-finite value would match neither language.
func FloatRepr(v float64) string {
	if math.IsInf(v, 1) {
		return "Infinity"
	}
	if math.IsInf(v, -1) {
		return "-Infinity"
	}
	if math.IsNaN(v) {
		return "NaN"
	}
	abs := math.Abs(v)
	if v != 0 && (abs >= 1e16 || abs < 1e-4) {
		// Go's 'e' short form already matches ("1e+16", "-1e-05").
		return strconv.FormatFloat(v, 'e', -1, 64)
	}
	out := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.ContainsAny(out, ".eE") {
		out += ".0" // repr(2.0) == "2.0"
	}
	return out
}
