// Package pyjson reads and spells JSON the way CPython does.
//
// Two things live here, because both are decided by the same reference: what json.loads accepts, and
// what repr() writes when a decoded value reaches a message. Neither rule looks at a manifest record,
// a request body or this application's storage - a caller keeps those shapes and its own wording on
// top of them, which is why catalog names a line number where this package names only a document.
//
// The accepted spellings were read off the interpreter the app runs on (CPython 3.11.9 on the app
// host, confirmed against 3.12.3 on the gate host) and are replayed from recorded cases:
//   - NaN / Infinity / -Infinity are literals json.dumps itself writes, so they decode to float64
//     values instead of failing. They are carried through Go's decoder as a placeholder string (see
//     prepareNonFinite), which exists only inside a parse and never reaches a value a caller keeps.
//   - numeric literals keep their text (encoding/json's Number) so a later dump reproduces exactly.
//     Two spellings of that text are kept apart on purpose: FloatRepr writes what json.dumps writes
//     (NaN / Infinity), while Repr and reprFloat write what repr() shows (nan / inf). A value read
//     back through NumberText takes the json spelling, because that is the one a later load accepts.
//   - an integer literal past MaxIntegerDigits is refused under the same condition CPython raises its
//     ValueError on; the message here is this port's own wording, not interpreter text. A lone
//     surrogate in a \u escape is refused unless the caller asked to hold those aside.
//   - trailing content after a value is a separate error from the value itself being wrong.
package pyjson

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/hglasswater-boop/pytext"
)

// DecodeValue parses one JSON document the way CPython's json.loads does: NaN,
// Infinity and -Infinity become float64 values instead of an error (they are
// literals json.dumps itself writes), and numeric literals keep their text as
// json.Number so a later canonical dump reproduces them exactly. It reports a
// leading value only; use DecodeOne when trailing content must fail.
func DecodeValue(text string) (any, error) {
	value, _, err := decodeText(text)
	if err != nil {
		return nil, err
	}
	return value, nil
}

// ErrExtraContent marks trailing data after a JSON value, the refusal CPython's
// decoder raises as "Extra data" for such a document.
var ErrExtraContent = errors.New("extra content after the JSON value")

// DecodeOne parses exactly one JSON document with DecodeValue's leniency and
// refuses anything but whitespace after the value - what json.loads does when the
// text must hold one value and nothing else. It is the strict reading of the pair
// this package offers, the one that stops at an unpaired surrogate; a caller that
// has to hold such a character for itself - a payload read from a request - goes
// to DecodeOneKeepingLoneSurrogates instead, because refusing it there would
// answer a document the reference reads past this point.
func DecodeOne(text string) (any, error) {
	value, extra, err := decodeText(text)
	if err != nil {
		return nil, err
	}
	if extra {
		return nil, ErrExtraContent
	}
	return value, nil
}

func decodeText(text string) (any, bool, error) {
	return decodeDocument(text, false)
}

// DecodeLeading is the answer DecodeValue and DecodeOne are built from: the first JSON value in text,
// whether anything but whitespace follows it, and whatever error the document itself gave. A reader
// that has to word trailing content as a failure of its own - a line-based reader names the line it
// stopped on - reaches for this instead of matching on ErrExtraContent.
func DecodeLeading(text string) (any, bool, error) {
	return decodeText(text)
}

// decodeDocument is the parse itself. keepSurrogates is the only difference between the two readings
// this package offers, and the choice is a caller's: refusing an unpaired surrogate is right when the
// decoded text will be stored, because Go's decoder would write U+FFFD there and index a changed value
// without a word (firstLoneSurrogateEscape's note holds that), while keeping the character is right
// when the caller only holds a payload in memory, exactly as CPython does. Everything else is decided
// the same way whatever asked: the conversion limit on an integer literal and the trailing content
// after a value are refusals in both languages.
func decodeDocument(text string, keepSurrogates bool) (any, bool, error) {
	prepared, table := prepareNonFinite(text)
	value, extra, consumed, err := decodePrefix(prepared)
	if err != nil {
		return nil, false, err
	}
	// The refusals below judge what the parser actually reached. CPython
	// converts and validates each token *as it reads* that token, so trailing
	// garbage after a complete value - which json.loads rejects as "extra
	// data" without ever touching those bytes as values - must not turn the
	// prefix into some other error here either.
	reached := prepared[:consumed]
	if !keepSurrogates {
		if escape := firstLoneSurrogateEscape(reached); escape != "" {
			return nil, false, fmt.Errorf("%s: %w", escape, ErrInvalidSurrogate)
		}
	}
	if integerLiteralTooLong(reached) {
		return nil, false, ErrTooManyDigits
	}
	if len(table) == 0 {
		// Nothing was substituted, so no quoted text may be reinterpreted: a
		// file holding "\u0000gb:nan\u0000" keeps it as a string, as Python does.
		return value, extra, nil
	}
	return resolveNonFinite(value, table), extra, nil
}

// ErrInvalidSurrogate marks a \u escape holding half of a surrogate pair.
var ErrInvalidSurrogate = errors.New("lone surrogate in a \\u escape")

// MaxIntegerDigits is CPython's default integer-string conversion limit, which
// both interpreters here report through sys.get_int_max_str_digits().
const MaxIntegerDigits = 4300

// ErrTooManyDigits marks an integer literal longer than that limit: json.loads
// raises ValueError on it, so a manifest carrying one cannot be loaded by the
// production store and must not be accepted here either - saving it would hand
// Python a file it refuses to read.
var ErrTooManyDigits = fmt.Errorf("integer literal exceeds the %d-digit conversion limit", MaxIntegerDigits)

// firstLoneSurrogateEscape returns the spelling of the first unpaired surrogate
// escape outside a JSON comment - "" when the text holds none. CPython keeps
// such an escape as one surrogate character and only fails later, when sqlite3
// encodes it for a column; Go's decoder would turn it into U+FFFD and index
// that changed text quietly instead of refusing, so the port stops here. This
// is a documented deviation for a value that never reaches a column (Python
// loads and stores those), and no manifest of this app holds such a character.
func firstLoneSurrogateEscape(text string) string {
	for index := 0; index < len(text); {
		if text[index] != '"' {
			index++
			continue
		}
		end := skipJSONString(text, index)
		if escape := loneSurrogateInString(text[index+1 : end]); escape != "" {
			return escape
		}
		index = end
	}
	return ""
}

// loneSurrogateInString looks through the body of one string token for a
// surrogate \uD800-\uDFFF escape that stands alone. CPython's scanner combines
// a high escape with a low one only when they sit *adjacent* in the token text
// ("A\uDBFF\uDFFFC" makes no pair around ordinary text, and "\uD800\uD801\uDC00"
// leaves the first high on its own), so pairing here is limited to the case
// where a low escape follows a high one with nothing between them. Anything
// else that is high or low unpaired is reported; a valid pair is left alone,
// because it becomes one character in both decoders. Malformed escapes are the
// decoder's problem, not this one's.
func loneSurrogateInString(body string) string {
	for index := 0; index < len(body); {
		if body[index] != '\\' {
			index++
			continue
		}
		if index+6 > len(body) || body[index+1] != 'u' {
			index += 2 // \" and \\ protect the character after the backslash
			continue
		}
		digits := body[index+2 : index+6]
		code, ok := parseHex4(digits)
		if !ok {
			index += 6
			continue
		}
		switch {
		case code >= 0xD800 && code <= 0xDBFF:
			if index+12 <= len(body) && body[index+6] == '\\' && body[index+7] == 'u' {
				if low, lowOK := parseHex4(body[index+8 : index+12]); lowOK && low >= 0xDC00 && low <= 0xDFFF {
					index += 12 // an adjacent pair: CPython makes one character of it
					continue
				}
			}
			return `\u` + digits // nothing low right after it: a lone surrogate
		case code >= 0xDC00 && code <= 0xDFFF:
			return `\u` + digits // a low escape with no high before it
		default:
			index += 6
		}
	}
	return ""
}

func parseHex4(text string) (int, bool) {
	if len(text) != 4 {
		return 0, false
	}
	value := 0
	for _, char := range text {
		switch {
		case char >= '0' && char <= '9':
			value = value*16 + int(char-'0')
		case char >= 'a' && char <= 'f':
			value = value*16 + int(char-'a') + 10
		case char >= 'A' && char <= 'F':
			value = value*16 + int(char-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

// integerLiteralTooLong reports whether one text holds an integer literal
// longer than CPython converts - checked over the source rather than the
// decoded value because the parser refuses each integer *as it reads it*, so a
// duplicate key that JSON would drop cannot hide an oversized value. Floats
// (anything with a fraction or exponent) are outside the limit, and strings
// are skipped whole, exactly as the parser skips them.
func integerLiteralTooLong(text string) bool {
	for index := 0; index < len(text); {
		char := text[index]
		if char == '"' {
			index = skipJSONString(text, index)
			continue
		}
		if char != '-' && (char < '0' || char > '9') {
			index++
			continue
		}
		if char == '-' && (index+1 >= len(text) || text[index+1] < '0' || text[index+1] > '9') {
			// A "-" that does not begin a literal (the leading one of a bare
			// -Infinity counts here) is not part of any number; the letters of
			// such a literal hold no digits for this scan either way.
			index++
			continue
		}
		end := index
		if char == '-' {
			end++ // the guard above proved a digit follows it
		}
		isFloat := false
		for end < len(text) {
			next := text[end]
			if next >= '0' && next <= '9' {
				end++
				continue
			}
			if next == '.' || next == 'e' || next == 'E' {
				isFloat = true
				end++
				continue
			}
			if (next == '+' || next == '-') && end > index &&
				(text[end-1] == 'e' || text[end-1] == 'E') {
				end++ // the sign of an exponent stays with this literal
				continue
			}
			break
		}
		literal := text[index:end]
		if !isFloat && len(strings.TrimPrefix(literal, "-")) > MaxIntegerDigits {
			return true
		}
		index = end
	}
	return false
}

// decodePrefix decodes the first JSON value in text and reports whether
// anything but whitespace follows it, together with how many bytes of the text
// that first value covered - the reach of a parse that stopped there.
func decodePrefix(text string) (any, bool, int, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber() // keep integer literals exact like Python's int
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false, 0, err
	}
	consumed := int(dec.InputOffset()) // just past the token just decoded
	if consumed > len(text) {
		consumed = len(text)
	}
	var trailing any
	extra := !errors.Is(dec.Decode(&trailing), io.EOF)
	return value, extra, consumed, nil
}

// The non-finite literals are carried through a private string form naming the
// occurrence ("gb:nf:<n>" between U+0000 characters), written escaped because
// Go's decoder rejects raw control characters. Only the placeholders this scan
// emitted are turned back into floats: sentinelSalt picks a count of leading
// NULs that no string of this document spells, so a quoted value that merely
// looks like a marker - "\u0000gb:nf:0\u0000" spelled by hand, or the
// "\u0000gb:nan\u0000" json.dumps writes for text holding NUL bytes - stays
// text, exactly as Python leaves it.
const (
	sentinelBody    = "gb:nf:"
	sentinelTail    = "\x00"
	sentinelNULText = `\u0000` // its spelling in the prepared JSON text
)

// markerValue is the decoded placeholder for one occurrence, and markerSpelling
// the JSON text the decoder reads back as that value.
func markerValue(nulRun, occurrence int) string {
	return strings.Repeat(sentinelTail, nulRun) + sentinelBody + strconv.Itoa(occurrence) + sentinelTail
}

func markerSpelling(nulRun, occurrence int) string {
	return `"` + strings.Repeat(sentinelNULText, nulRun) + sentinelBody +
		strconv.Itoa(occurrence) + sentinelNULText + `"`
}

// sentinelSalt picks how many U+0000 characters this document's placeholders
// start with. A string the document really holds must never be mistaken for one,
// and any JSON string can be spelled with \u escapes, so those strings are
// compared by value: every marker-shaped one is decoded and its leading-NUL
// count recorded. A count none of them has therefore cannot collide, and one
// always exists because only finitely many do.
func sentinelSalt(text string) int {
	taken := map[int]bool{}
	for index := 0; index < len(text); {
		if text[index] != '"' {
			index++
			continue
		}
		end := skipJSONString(text, index)
		bodyEnd := end
		if bodyEnd > index+1 {
			bodyEnd-- // the closing quote, when the token has one
		}
		token := text[index+1 : max(index+1, bodyEnd)]
		index = end
		// A marker value may also be spelled with \u escapes ("\u0067b:nf:.."
		// reads back as gb:nf:..), so only a token with neither a literal
		// "gb:nf:" nor any escape can be skipped without decoding it.
		if !strings.Contains(token, sentinelBody) && !strings.ContainsRune(token, '\\') {
			continue
		}
		value, ok := decodeStringToken(token)
		if !ok || !markerShaped(value) {
			continue
		}
		taken[leadingNULs(value)] = true
	}
	for salt := 1; ; salt++ {
		if !taken[salt] {
			return salt
		}
	}
}

// markerShaped reports whether a decoded string has exactly the placeholder
// shape: some NULs, "gb:nf:", digits, and one closing NUL.
func markerShaped(value string) bool {
	run := leadingNULs(value)
	if run == 0 || !strings.HasPrefix(value[run:], sentinelBody) {
		return false
	}
	rest := value[run+len(sentinelBody):]
	if !strings.HasSuffix(rest, sentinelTail) {
		return false
	}
	return IntegerDigits(rest[:len(rest)-1])
}

func leadingNULs(value string) int {
	run := 0
	for run < len(value) && value[run] == 0 {
		run++
	}
	return run
}

// decodeStringToken unescapes the body of a JSON string token. It is only used
// to compare document strings against a possible placeholder, so it stays
// conservative: an escape this port does not know reports not-decodable rather
// than guessing, and the decoder itself will refuse such a document.
func decodeStringToken(body string) (string, bool) {
	var out strings.Builder
	out.Grow(len(body))
	for index := 0; index < len(body); {
		char := body[index]
		if char != '\\' {
			out.WriteByte(char)
			index++
			continue
		}
		if index+1 >= len(body) {
			return "", false // a trailing backslash cannot close the string
		}
		switch body[index+1] {
		case '"', '\\', '/':
			out.WriteByte(body[index+1])
			index += 2
		case 'b':
			out.WriteByte('\b')
			index += 2
		case 'f':
			out.WriteByte('\f')
			index += 2
		case 'n':
			out.WriteByte('\n')
			index += 2
		case 'r':
			out.WriteByte('\r')
			index += 2
		case 't':
			out.WriteByte('\t')
			index += 2
		case 'u':
			if index+6 > len(body) {
				return "", false
			}
			code, ok := parseHex4(body[index+2 : index+6])
			if !ok {
				return "", false
			}
			if code >= 0xD800 && code <= 0xDBFF && index+12 <= len(body) && body[index+6] == '\\' && body[index+7] == 'u' {
				if low, lowOK := parseHex4(body[index+8 : index+12]); lowOK && low >= 0xDC00 && low <= 0xDFFF {
					out.WriteRune(rune(0x10000 + (code-0xD800)*0x400 + (low - 0xDC00)))
					index += 12
					continue
				}
			}
			if code >= 0xD800 && code <= 0xDFFF {
				// A lone surrogate has no Go string form. U+FFFD stands in for
				// it, which never equals a placeholder (those hold ASCII text
				// between NULs), and such a document is refused by
				// firstLoneSurrogateEscape before anything is stored anyway.
				out.WriteRune('\uFFFD')
			} else {
				out.WriteRune(rune(code))
			}
			index += 6
		default:
			return "", false
		}
	}
	return out.String(), true
}

// prepareNonFinite replaces bare NaN/Infinity/-Infinity *value* tokens with
// placeholders in the spelling above and returns the table mapping each of them
// to its float value. Inside a string the text is copied unchanged, escapes and
// all. The container stack keeps a token in a key position ({"NaN": 1})
// unquoted, so the decoder rejects the document just as json.loads does.
func prepareNonFinite(text string) (string, map[string]float64) {
	if !strings.Contains(text, "NaN") && !strings.Contains(text, "Infinity") {
		return text, nil
	}
	nulRun := sentinelSalt(text)
	var out strings.Builder
	out.Grow(len(text))
	var stack []byte
	lastStructural := byte(0) // previous significant character outside strings
	var table map[string]float64
	occurrence := 0
	for index := 0; index < len(text); {
		char := text[index]
		switch char {
		case '"':
			end := skipJSONString(text, index)
			out.WriteString(text[index:end])
			index = end
			lastStructural = char
			continue
		case '{', '[', '}', ']', ':', ',':
			if char == '{' || char == '[' {
				stack = append(stack, char)
			} else if char == '}' || char == ']' {
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
			out.WriteByte(char)
			index++
			lastStructural = char
			continue
		case ' ', '\t', '\r', '\n':
			out.WriteByte(char)
			index++
			continue
		}
		literal := nonFiniteTokenAt(text, index)
		if literal == "" || !valueAllowed(stack, lastStructural) {
			out.WriteByte(char)
			index++
			continue
		}
		key := markerValue(nulRun, occurrence)
		if table == nil {
			table = map[string]float64{}
		}
		table[key] = nonFiniteValue(literal)
		out.WriteString(markerSpelling(nulRun, occurrence))
		occurrence++
		index += len(literal)
		lastStructural = 'v' // a value was consumed here
	}
	return out.String(), table
}

func nonFiniteValue(literal string) float64 {
	switch literal {
	case "NaN":
		return math.NaN()
	case "-Infinity":
		return math.Inf(-1)
	default:
		return math.Inf(1)
	}
}

// valueAllowed decides whether a bare token at this point is a value: at the
// document root, or an element of an array, or after ':' inside an object. A
// key position (after '{' or ',' inside an object) is never a value.
func valueAllowed(stack []byte, lastStructural byte) bool {
	if len(stack) == 0 {
		return lastStructural == 0 || lastStructural == 'v'
	}
	if stack[len(stack)-1] == '[' {
		return lastStructural == '[' || lastStructural == ',' || lastStructural == 'v' || lastStructural == 0
	}
	return lastStructural == ':'
}

// nonFiniteTokenAt returns the literal starting at index, if one begins there
// and is not followed by more token characters.
func nonFiniteTokenAt(text string, index int) string {
	for _, literal := range []string{"-Infinity", "Infinity", "NaN"} {
		if !strings.HasPrefix(text[index:], literal) {
			continue
		}
		next := index + len(literal)
		if next < len(text) && isTokenChar(text[next]) {
			continue
		}
		return literal
	}
	return ""
}

func isTokenChar(char byte) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
		char >= '0' && char <= '9' || char == '_' || char == '.'
}

// skipJSONString returns the index just past the string starting at index.
func skipJSONString(text string, index int) int {
	for i := index + 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++ // the escaped character cannot close the string
		case '"':
			return i + 1
		}
	}
	return len(text)
}

// resolveNonFinite maps the placeholders in table back to float64 values,
// including a document whose root value is one of them (json.loads hands back a
// float). Text that is not one of this scan's placeholders is left alone, so any
// string a caller holds survives whatever it spells.
func resolveNonFinite(value any, table map[string]float64) any {
	if replaced, ok := placeholderValue(value, table); ok {
		return replaced
	}
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			if replaced, ok := placeholderValue(item, table); ok {
				typed[key] = replaced
				continue
			}
			typed[key] = resolveNonFinite(item, table)
		}
		return typed
	case []any:
		for i, item := range typed {
			if replaced, ok := placeholderValue(item, table); ok {
				typed[i] = replaced
				continue
			}
			typed[i] = resolveNonFinite(item, table)
		}
		return typed
	default:
		return value
	}
}

func placeholderValue(value any, table map[string]float64) (float64, bool) {
	text, ok := value.(string)
	if !ok || len(table) == 0 {
		return 0, false
	}
	number, found := table[text]
	return number, found
}

// Repr renders a value the way repr() shows it inside these messages: None,
// True/False, numbers with the spelling repr uses, strings quoted the way
// CPython chooses (' unless the text holds one and no "), and containers
// recursed with their keys sorted. Sorted rather than insertion order is only what a value that was
// decoded into a Go map can answer: json.loads keeps the order a document wrote, so a reader that
// still holds that text spells the members from the text instead - internal/webtask does that for the
// two journal names web.py puts through str() (:837-838 of its web.py), where an object-valued
// operation_id would otherwise reach a client with its members alphabetised. No manifest of this app
// holds a dict in the one place this is reached from here (the writer only ever names records), so
// the sorted spelling stays correct for these messages either way.
func Repr(value any) string {
	switch v := value.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}

		return "False"
	case string:
		return pyStringRepr(v)
	case float64:
		return reprFloat(v)
	case json.Number:
		if text, err := reprNumberToken(v.String()); err == nil {
			return text
		}

		return v.String() // a token Python never produces: show it as read
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}

		sort.Strings(keys)

		items := make([]string, 0, len(v))
		for _, key := range keys {
			items = append(items, pyStringRepr(key)+": "+Repr(v[key]))
		}

		return "{" + strings.Join(items, ", ") + "}"
	case []any:
		items := make([]string, 0, len(v))
		for _, item := range v {
			items = append(items, Repr(item))
		}

		return "[" + strings.Join(items, ", ") + "]"
	}

	return fmt.Sprintf("%v", value)
}

// Str is the built-in str() over a decoded JSON value. Text is what str() answers already - no
// quotes, no escapes, the characters as they were read - and every other value takes repr()'s spelling
// below: None, True, False, the digits of an int at full precision, a float's shortest round-trip form
// with the lowercase words for the non-finite ones, and containers with each of their items' reprs
// inside brackets. Measured on the application's interpreter (a decoded 1e2 is named "100.0", a
// decoded -0 is named "0", NaN is "nan" where json.dumps would write "NaN"): these are the strings a
// caller sees when web.py puts a stored value through str() rather than into a template.
//
// One order this cannot reproduce: a map[string]any was decoded into a Go map, so its keys are spelled
// in sorted order while Python names them in the order the document wrote them (measured again for
// round two: str() and repr() of json.loads('{"b": 1, "a": 2}') both answer {'b': 1, 'a': 2}, nested
// containers included - evidence/gb_probe_unit17b.txt). A list keeps its order exactly. Where
// that distinction reaches a client, the reading has to carry the order itself, and two places do:
// internal/webtask spells the two names of a journal entry from the text that file held (its
// strOfReadValue walks the members standing under the name), which is what web.py:837-838 answers, and
// Question.ValueKeyOrder carries one object's member order to the two read views' list() of it.
func Str(value any) string {
	if text, isText := value.(string); isText {
		return text
	}

	return Repr(value)
}

// reprFloat is repr() of a float: the same shortest round-trip digits json
// writes, but with the lowercase words Python's repr uses for non-finite values
// (json.dumps emits NaN/Infinity, repr hands back nan and inf).
func reprFloat(value float64) string {
	switch {
	case math.IsNaN(value):
		return "nan"
	case math.IsInf(value, 1):
		return "inf"
	case math.IsInf(value, -1):
		return "-inf"
	default:
		return FloatRepr(value)
	}
}

// reprNumberToken renders a number literal the way repr() shows the value
// CPython parses it to: integers keep every digit, floats take the repr
// spelling, so an overflowing literal such as 1e400 prints "inf" here while
// json.dumps would write Infinity in a saved record.
func reprNumberToken(text string) (string, error) {
	switch text {
	case "NaN":
		return "nan", nil
	case "Infinity":
		return "inf", nil
	case "-Infinity":
		return "-inf", nil
	}
	if IsIntegerToken(text) {
		return NumberText(text)
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err != nil {
		// An out-of-range literal is the boundary value Python's float() gives.
		if !strings.Contains(err.Error(), "out of range") {
			return "", err
		}
	}
	return reprFloat(parsed), nil
}

// pyStringRepr quotes a string like CPython's repr: single quotes unless the text contains one and no
// double quote, backslash escapes for the quote and itself, \n \r \t by name, and \x/\u/\U for the
// characters str.isprintable() refuses. That predicate is asked of pytext.Printable rather than of Go's
// unicode.IsPrint, and the difference is the version of the tables, not the rule: the two agree on every
// character this function was measured on - the two controls below U+0100 (\xa0, \x85), the surrogate
// block, a combining mark, a halfwidth hangul filler, an astral character, private use and U+FFFF, on
// both the interpreter's isprintable and IsPrint (evidence/gb_probe_unit17b.txt) - but this
// toolchain declares unicode.Version 17.0.0 while the application's interpreter carries 14.0.0, and over
// all 1,114,112 code points Go calls 15,097 of them printable that it does not
// (evidence/gb_probe_unit17c_printable.txt). Those are written with \x, \u or \U here exactly
// as the reference writes them; nothing older than the reference changes its spelling.
//
// What does need something other than Go's ordinary range over a string is the counting: an unpaired
// surrogate survives the reader as three octets (requestjson.go keeps it there because Go's own encoder
// refuses it), and Python names the ONE character it holds - repr of 'a' then U+D800 then 'b' is
// 'a\ud800b', four lowercase hex digits after the u, measured as UTF-8 octets 27 61 5c 75 64 38 30
// 30 62 27. Stepping with pytext.ScalarAt is what gives that one character; a range would hand back
// U+FFFD three times, which is the very difference round two's finding pointed at.
func pyStringRepr(text string) string {
	quote := byte('\'')
	if strings.ContainsRune(text, '\'') && !strings.ContainsRune(text, '"') {
		quote = '"'
	}
	var out strings.Builder
	out.Grow(len(text) + 2)
	out.WriteByte(quote)
	for index := 0; index < len(text); {
		code, width := pytext.ScalarAt(text, index)
		character := text[index : index+width]
		index += width
		switch {
		case code == -1:
			// No code point stands here: a stray continuation octet, an overlong or cut-off sequence.
			// Nothing the reference decoded holds one (its codec refuses those while reading), so no
			// spelling is invented for them and the octet is written as it came.
			out.WriteString(character)
		case code == '\\':
			out.WriteString(`\\`)
		case code == int(quote):
			out.WriteByte('\\')
			out.WriteByte(quote)
		case code == '\n':
			out.WriteString(`\n`)
		case code == '\r':
			out.WriteString(`\r`)
		case code == '\t':
			out.WriteString(`\t`)
		case code < 0x20 || code == 0x7f:
			fmt.Fprintf(&out, `\x%02x`, code)
		case !pytext.Printable(code):
			// A surrogate of the held form lands here: a Cs code is unprintable in the reference's
			// predicate and in this one, so it takes the \uXXXX spelling of any other BMP character.
			switch {
			case code < 0x100:
				fmt.Fprintf(&out, `\x%02x`, code)
			case code < 0x10000:
				fmt.Fprintf(&out, `\u%04x`, code)
			default:
				fmt.Fprintf(&out, `\U%08x`, code)
			}
		default:
			out.WriteString(character)
		}
	}
	out.WriteByte(quote)
	return out.String()
}
