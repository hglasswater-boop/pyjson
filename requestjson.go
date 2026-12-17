package pyjson

import "strings"

// The keeping reading of a JSON document - what a request body gets, where the decoded value only has
// to stand in memory. The difference from the strict reading is CPython's own: json.loads keeps a lone
// surrogate as one character, while DecodeOne stops at such an escape so that no changed text reaches
// an index quietly - the reason,
// and the column it protects, are in firstLoneSurrogateEscape's note. Refusing it here would answer
// a request the reference serves on past this point: its own interpreter reads one as a character
// (measured on the app's, evidence/gb_probe_unit15_surrogate.txt):
//
//	json.loads(b'{"max_workers":"\\ud800","max_workers":8}') = {'max_workers': 8}
//	int('\ud800') raises ValueError: invalid literal for int() with base 10: '\ud800'
//
// That is not to say such a value goes nowhere: two names of this endpoint's payload - exclude_patterns
// and excluded_dir_names - ARE stored, and it is there, where the text is bound for a column, that
// the reference answers with UnicodeEncodeError. The refusal belongs to internal/settings
// (storetext.go), which sees the values after every type and range reading, exactly as sqlite3's
// adapter sees them after _clean_string_list. Nothing about this reader changes that answer; it only
// declines to make it early.
//
// So this reader accepts those spellings and hands back the characters, and every other refusal - an
// integer past the conversion limit, trailing content after the value, a malformed escape - stays
// exactly as DecodeOne makes it, because CPython raises on each of those too.

// DecodeOneKeepingLoneSurrogates parses exactly one JSON document the way request.get_json reads
// a body: DecodeOne in every refusal, but with an unpaired surrogate kept as one character rather
// than refused. Both spellings of one are handled: a \uXXXX escape, and the three octets CPython's
// codec accepts under its "surrogatepass" error handler (Lib/json/__init__.py:43). Go's decoder
// replaces either with U+FFFD - at one replacement per octet for the second - which is why they are
// set aside before the parse and read back after it.
func DecodeOneKeepingLoneSurrogates(text string) (any, error) {
	prepared, holds := setSurrogatesAside(text)
	value, extra, err := decodeDocument(prepared, true)
	if err != nil {
		return nil, err
	}
	if extra {
		return nil, ErrExtraContent
	}
	if !holds {
		return value, nil
	}
	return writeSurrogatesBack(value), nil
}

// How a held character is written. A lone surrogate becomes "\u0000S<hex>" and any U+0000 the
// document itself spelled becomes "\u0000N", so that after the parse every NUL in a decoded text
// carries the character that says where it came from: 'S' with four hex digits names a surrogate,
// 'N' names a NUL of the request. Nothing else can begin one of these, and nothing here writes an
// untagged NUL, which is what makes the form reversible without asking the document anything about
// itself - see the two notes below for what that replaced.
//
//	sentinelNULText is decode.go's spelling of a NUL escape, reused here because it is the only way
//	JSON names that character; the tag stands right after it, inside the same token.
const (
	heldNULTag       = 'N'
	heldSurrogateTag = 'S'
)

// heldNULSpelling and heldSurrogateSpelling are what those tags look like in the prepared text, and
// heldNULRead / heldSurrogateRead what the decoder turns each into. Both spellings are one length
// whatever the document holds, so the intermediate text grows by six octets per escaped surrogate
// and by one per NUL the document spelled, and nothing else.
func heldNULSpelling() string { return sentinelNULText + string(heldNULTag) }

func heldSurrogateSpelling(code int) string {
	return sentinelNULText + string(heldSurrogateTag) + hexadecimal(code)
}

const (
	heldNULRead       = "\x00N"
	heldSurrogateRead = "\x00S"
)

// setSurrogatesAside rewrites every lone-surrogate occurrence inside a string token into the tag
// above, and every U+0000 spelling of such a document into its own tag so that no text of the
// request can be mistaken for one. It returns the rewritten document and whether it rewrote
// anything; a document holding no unpaired surrogate is handed back untouched, so an ordinary
// request pays neither for this walk nor for reading the tags back. Occurrences outside a string
// belong to the grammar, which refuses them either way.
//
// A placeholder that a document could itself spell was how this worked until the third review of
// this unit, and both of that design's costs came from the same thing: to tell its own markers from
// the document's it had to search the document. First it counted every "\u0000" spelling in it, so a
// payload carrying a few hundred escaped NULs somewhere and two surrogates elsewhere grew by the
// product of those two numbers - 9632 octets measured on such a body, where 44 are enough. Bounding
// the count to runs standing just before the marker body fixed that case but not the shape: a
// request whose NULs really do stand in front of a marker still paid a long salt for every
// surrogate. And a search of the raw text cannot see a marker spelled with escapes anyway -
// `"\u0000\u0067b:su:d800\u0000"` holds no literal body yet reads back as exactly one, so the
// document's own text came out as a character it never carried (evidence/webentry-unit15-
// review-r3.txt holds both). Self-escaping needs neither search: the tag is fixed length, cannot be
// spelled by anything the document holds, and is read by one forward pass with no table of
// occurrences behind it.
func setSurrogatesAside(text string) (string, bool) {
	if !strings.ContainsRune(text, '"') || !textHoldsSurrogateSpelling(text) {
		return text, false
	}
	var prepared strings.Builder
	prepared.Grow(len(text))
	holds := false
	for index := 0; index < len(text); {
		if text[index] != '"' {
			prepared.WriteByte(text[index])
			index++
			continue
		}
		end, wroteTags := copyTokenHoldingSurrogates(text, index, &prepared)
		if wroteTags {
			holds = true
		}
		index = end // the reach of the token: where skipJSONString would have continued from
	}
	if !holds {
		// Nothing was set aside, so nothing may be read back either: a text of this document that
		// spells "\u0000Sd800" keeps its NUL and its five characters, exactly as Python reads it.
		return text, false
	}
	return prepared.String(), true
}

// textHoldsSurrogateSpelling answers whether either spelling of a surrogate appears at all, so an
// ordinary document is returned untouched and no rewriting is attempted for it. It scans bytes rather
// than parsing: over-estimating costs one walk of the tokens, and missing an occurrence would leave a
// character unwritten back - which is why an escape that is not a surrogate keeps the scan going
// instead of ending it.
func textHoldsSurrogateSpelling(text string) bool {
	for index := 0; index < len(text); index++ {
		switch text[index] {
		case 0xed:
			if surrogateOctetsAt(text, index) == 3 {
				return true
			}
		case '\\':
			if index+6 > len(text) || text[index+1] != 'u' {
				continue
			}
			code, ok := parseHex4(text[index+2 : index+6])
			if ok && code >= 0xd800 && code <= 0xdfff {
				return true
			}
		}
	}
	return false
}

// copyTokenHoldingSurrogates writes the string token starting at start into out, tagging each
// unpaired surrogate and each NUL escape it passes, and returns where the token ended together with
// whether it wrote either - the same reach skipJSONString reports, so its caller continues where that
// one would. The walk is the one loneSurrogateInString makes: a two-byte escape copies both bytes so
// that \" cannot close the token early, a high escape joins with a low one only when nothing stands
// between them, and a token that never closes runs to the end of the text as the scanner there reads
// it too. A spelling this grammar refuses is copied rather than rewritten: `\U0000` names no escape
// in JSON, so turning one into a tagged NUL would answer a document the reference refuses.
func copyTokenHoldingSurrogates(text string, start int, out *strings.Builder) (int, bool) {
	out.WriteByte('"')
	holds := false
	for index := start + 1; index < len(text); {
		char := text[index]
		if char == '"' {
			out.WriteByte(char)
			return index + 1, holds
		}
		if char == '\\' {
			width := 2 // the two bytes of \", \\, \n and their friends, so that an escaped
			// quote cannot be read as closing the token. A well-formed \uXXXX is six, and the
			// only six-byte copies below are escapes this scanner understood.
			if index+6 <= len(text) && text[index+1] == 'u' {
				code, ok := parseHex4(text[index+2 : index+6])
				if ok {
					width = 6
					if code == 0 {
						out.WriteString(heldNULSpelling())
						index += 6
						continue
					}
					if code >= 0xd800 && code <= 0xdfff {
						if paired, pairWidth := surrogatePairAt(text, index, code); paired {
							out.WriteString(text[index : index+pairWidth])
							index += pairWidth
							continue
						}
						out.WriteString(heldSurrogateSpelling(code))
						holds = true
						index += 6
						continue
					}
				}
			}
			if index+1 < len(text) {
				out.WriteString(text[index : index+width])
				index += width
				continue
			}
			out.WriteByte(char)
			return index + 1, holds
		}
		if width := surrogateOctetsAt(text, index); width == 3 {
			out.WriteString(heldSurrogateSpelling(surrogateCodeOf(text[index : index+3])))
			holds = true
			index += 3
			continue
		}
		out.WriteByte(char)
		index++
	}
	return len(text), holds // no closing quote: the token ends with its text, as the scanner reads it
}

// surrogatePairAt reports whether the high escape at index is followed by a low one with nothing
// between them, and how many bytes the two spell. Anything else - a high at the end of the text, a
// high before another high, a non-escape - is not a pair, and CPython leaves such a high alone
// (measured: r'"\ud800\ud801\udc00"' reads back as '\ud800\U00010400').
func surrogatePairAt(text string, index, high int) (bool, int) {
	if high < 0xd800 || high > 0xdbff || index+12 > len(text) {
		return false, 0
	}
	if text[index+6] != '\\' || text[index+7] != 'u' {
		return false, 0
	}
	low, ok := parseHex4(text[index+8 : index+12])
	if !ok || low < 0xdc00 || low > 0xdfff {
		return false, 0
	}
	return true, 12
}

// surrogateOctetsAt is the width of the three-octet spelling "surrogatepass" accepts - ED, then
// A0..BF, then 80..BF - or 0 for any other bytes, including an incomplete sequence: that one stays
// in the text for the codec to refuse, which it does under this handler too (measured: a truncated
// ED and a truncated ED A0 both raise UnicodeDecodeError).
func surrogateOctetsAt(text string, index int) int {
	if index+2 >= len(text) || text[index] != 0xed ||
		text[index+1] < 0xa0 || text[index+1] > 0xbf ||
		text[index+2] < 0x80 || text[index+2] > 0xbf {
		return 0
	}
	return 3
}

func surrogateCodeOf(triplet string) int {
	return 0xd000 | int(triplet[1]&0x3f)<<6 | int(triplet[2]&0x3f)
}

func hexadecimal(code int) string {
	const digits = "0123456789abcdef"
	return string([]byte{
		digits[(code>>12)&0xf], digits[(code>>8)&0xf], digits[(code>>4)&0xf], digits[code&0xf],
	})
}

// writeSurrogatesBack reads every tag back, in the values of a decoded document and in the keys of
// an object - CPython reads those as characters too. Numbers, booleans and nulls are handed back as
// they came: a tag lives only inside a string, so this never changes what a value is. It runs only
// where setSurrogatesAside rewrote something, which is the whole guarantee it needs: outside such a
// document no NUL of a decoded text carries one of these tags after it.
func writeSurrogatesBack(value any) any {
	switch typed := value.(type) {
	case string:
		return readTagsIn(typed)
	case map[string]any:
		rebuilt := make(map[string]any, len(typed))
		for key, item := range typed {
			rebuilt[readTagsIn(key)] = writeSurrogatesBack(item)
		}
		return rebuilt
	case []any:
		items := make([]any, len(typed))
		for index, item := range typed {
			items[index] = writeSurrogatesBack(item)
		}
		return items
	default:
		return value
	}
}

// readTagsIn turns each tag of one text back into the character it holds, left to right in a single
// pass: a U+0000 followed by 'S' and four hex digits is a surrogate, one followed by 'N' is a NUL of
// the request, and anything else stands as it came. Nothing here is looked up against the document
// and nothing is tried at every position, so reading back costs what the text costs. A tag of a
// non-finite placeholder (decode.go's, whose body is a different text and which stands for a whole
// value rather than for a character inside one) carries an untagged NUL and is therefore left alone
// here too: those are settled by resolveNonFinite before this runs.
func readTagsIn(text string) string {
	if !strings.ContainsRune(text, 0) {
		return text
	}
	var out strings.Builder
	out.Grow(len(text))
	for index := 0; index < len(text); {
		if text[index] == 0 && index+1 < len(text) {
			switch text[index+1] {
			case heldSurrogateTag:
				if code, ok := hexAt(text, index+2); ok {
					writeSurrogateOctets(&out, code)
					index += len(heldSurrogateRead) + 4
					continue
				}
			case heldNULTag:
				out.WriteByte(0)
				index += len(heldNULRead)
				continue
			}
		}
		out.WriteByte(text[index])
		index++
	}
	return out.String()
}

// hexAt reads the four hexadecimal digits of a tag, accepting either case as JSON's own escapes do.
func hexAt(text string, index int) (int, bool) {
	if index+4 > len(text) {
		return 0, false
	}
	return parseHex4(text[index : index+4])
}

// writeSurrogateOctets writes one code point of the surrogate block as the three bytes that name
// it, which is what a text read with "surrogatepass" holds and what Python's string then carries.
// This is deliberately not WriteRune: measured on this port's Go, both WriteRune and
// utf8.EncodeRune answer U+FFFD for a value in D800..DFFF - utf8.ValidRune calls those code points
// invalid although a decoded text carries them - so the ordinary path would quietly write the wrong
// character, exactly the substitution the manifest reader refuses to make. A test holds that fact
// (TestGoWritesASurrogateAsItsThreeOctets) because nothing else here explains why three bytes are
// spelled out instead of one character written.
func writeSurrogateOctets(out *strings.Builder, code int) {
	out.WriteByte(byte(0xe0 | code>>12))
	out.WriteByte(byte(0x80 | (code>>6)&0x3f))
	out.WriteByte(byte(0x80 | code&0x3f))
}
