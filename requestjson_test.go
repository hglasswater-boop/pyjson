package pyjson

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"unicode/utf8"
)

// The two halves of a surrogate pair, spelled as the three octets a Go string uses for them: Go's
// own source refuses a \uXXXX escape of a surrogate code point ("escape sequence is invalid Unicode
// code point"), while the bytes below are exactly what CPython's "surrogatepass" handler reads out
// of a body and what internal/websettings hands on after decoding one. Every expectation in this
// file names those characters, and the documents name their escapes - the two spellings are the same
// character, which is the point of the reader under test.
const (
	surrogateHigh = "\xed\xa0\x80" // U+D800
	surrogateTop  = "\xed\xbf\xbf" // U+DFFF, the last of the block
	secondHigh    = "\xed\xa0\x81" // U+D801
	surrogateLow  = "\xed\xb0\x80" // U+DC00
	// astral and joined are real characters outside the block, which both decoders build from an
	// adjacent pair: U+10000 from D800+DC00 and U+10400 from D801+DC00.
	astral = "\U00010000"
	joined = "\U00010400"
)

// nulText is one U+0000 spelled the only way a JSON string can hold it, written out here so that
// the documents testing the tags can be read without counting backslashes.
const nulText = `\u0000`

// markerText is what the OLD shape of this reader's placeholder looked like - the body and its hex
// between NULs - so that a document can spell one and be shown to keep it. The two bodies this file
// names are those old shapes; nothing under test reads them as a marker any more, which is exactly
// what these rows hold (see TestTheDocumentOwnTextStandsBesideTheTagsThatHoldSurrogates).
const (
	surrogateMarker = `gb:su:d800`
	nonFiniteMarker = `gb:nf:0`
)

// These tests hold the two readings side by side, because the point of the pair is which documents
// each stops at: the strict reading (DecodeOne, and the DecodeLeading call behind it) refuses a lone
// surrogate so that no changed text can reach a stored value - internal/catalog/pysemantics_test.go
// measures that through a record - while the keeping reading holds exactly the character CPython's
// json.loads keeps. Every expectation was
// measured on the app's interpreter and is recorded in evidence/gb_probe_unit15_surrogate.txt
// and its companion gb_probe_unit15_codeclines.txt - among them the spelling that separates two
// characters from one (r'"\ud800\ud801\udc00"' reads back as '\ud800\U00010400') and the repeated
// name that drops the surrogate altogether ({'max_workers': 8}).
func TestTheRequestReadKeepsLoneSurrogates(t *testing.T) {
	for _, spelling := range []struct {
		name string
		text string
		held map[string]any
	}{
		{
			name: "an escaped high half kept as itself",
			text: `{"a":"\ud800"}`,
			held: map[string]any{"a": surrogateHigh},
		},
		{
			name: "an escaped low half kept as itself",
			text: `{"a":"\udc00"}`,
			held: map[string]any{"a": surrogateLow},
		},
		{
			name: "the last of the block, in upper-case hex",
			text: `{"a":"\uDFFF"}`,
			held: map[string]any{"a": surrogateTop},
		},
		{
			name: "the three octets the codec passes under its handler, as one character",
			text: "{\"a\":\"\xed\xa0\x80\"}",
			held: map[string]any{"a": surrogateHigh},
		},
		{
			name: "both halves spelled in octets, which stay two characters",
			text: "{\"a\":\"\xed\xa0\x80\xed\xb0\x80\"}",
			held: map[string]any{"a": surrogateHigh + surrogateLow},
		},
		{
			name: "one set between ordinary text, which keeps its place",
			text: `{"a":"x\ud801y"}`,
			held: map[string]any{"a": "x" + secondHigh + "y"},
		},
		{
			name: "a name made of one, since names are read as text too",
			text: `{"\ud800":1}`,
			held: map[string]any{surrogateHigh: json.Number("1")},
		},
		{
			name: "an adjacent pair still joins into one character",
			text: `{"a":"\ud800\udc00"}`,
			held: map[string]any{"a": astral},
		},
		{
			name: "a high before another high stays alone while the second one pairs",
			text: `{"a":"\ud800\ud801\udc00"}`,
			held: map[string]any{"a": surrogateHigh + joined},
		},
		{
			name: "a repeated name is answered by its last value, surrogate and all",
			text: `{"max_workers":"\ud800","max_workers":8}`,
			held: map[string]any{"max_workers": json.Number("8")},
		},
		{
			name: "one set beside a real replacement character, which is ordinary text",
			text: `{"a":"\ufffd\ud800"}`,
			held: map[string]any{"a": "\ufffd" + surrogateHigh},
		},
		{
			name: "one nested in a list and an object at once",
			text: `{"a":["\ud800",{"b":"\udc00"}],"c":1}`,
			held: map[string]any{
				"a": []any{surrogateHigh, map[string]any{"b": surrogateLow}},
				"c": json.Number("1"),
			},
		},
		{
			name: "one in a document that already spells the old marker shape with NULs around it",
			text: `{"m":"` + nulText + surrogateMarker + nulText + `","b":"\ud800"}`,
			held: map[string]any{"m": "\x00" + surrogateMarker + "\x00", "b": surrogateHigh},
		},
		// The four rows below are the ones a search of the raw text could not answer, which is why
		// this reader tags the request's own NULs instead of counting them (P2-1 of the third
		// review): each of these texts names a marker of some kind and must keep every character of
		// it, while a real surrogate in the same document stays a character.
		{
			name: "a marker whose body is spelled with an escape, so no search sees it",
			text: `{"literal":"` + nulText + `\u0067b:su:d800` + nulText +
				`","real":"\ud800"}`,
			held: map[string]any{"literal": "\x00" + surrogateMarker + "\x00", "real": surrogateHigh},
		},
		{
			name: "a marker standing as a name, since names are read as text too",
			text: `{"` + nulText + surrogateMarker + nulText + `":1,"b":"\ud800"}`,
			held: map[string]any{"\x00" + surrogateMarker + "\x00": json.Number("1"),
				"b": surrogateHigh},
		},
		{
			name: "this reader's own tag spelled by hand, which is a NUL and five characters",
			text: `{"tag":"` + nulText + `Sd800","tail":"` + nulText + `N","s":"\udc00"}`,
			held: map[string]any{"tag": "\x00Sd800", "tail": "\x00N", "s": surrogateLow},
		},
		{
			name: "an escaped backslash before a NUL escape, which names no NUL at all",
			text: `{"escaped":"\\u0000Sd800","nf":"` + nulText + nonFiniteMarker + nulText +
				`","s":"\ud800"}`,
			held: map[string]any{"escaped": `\u0000Sd800`, "nf": "\x00" + nonFiniteMarker + "\x00",
				"s": surrogateHigh},
		},
		// Three shapes of one token that the walk must stay inside: an escaped quote does not close
		// it, a pair of backslashes is one character and consumes both bytes, and a NUL escape after
		// either still holds its character. Every expectation is what the reference reads for exactly
		// these bytes (evidence/gb_probe_unit15_escapes.txt).
		{
			name: "an escaped quote standing before a NUL escape",
			text: `{"q":"a\"b` + nulText + `c","s":"\ud800"}`,
			held: map[string]any{"q": "a\"b\x00c", "s": surrogateHigh},
		},
		{
			name: "a token whose last character is an escaped backslash",
			text: `{"t":"x\\","s":"\udc00"}`,
			held: map[string]any{"t": `x\`, "s": surrogateLow},
		},
		{
			name: "a quote and a brace as the whole value, with the brace beside the closing one",
			text: `{"a":"\"}","b":"\udc00"}`,
			held: map[string]any{"a": `"}`, "b": surrogateLow},
		},
	} {
		value, err := DecodeOneKeepingLoneSurrogates(spelling.text)
		if err != nil {
			t.Errorf("%s: refused with %v", spelling.name, err)
			continue
		}

		object, ok := value.(map[string]any)
		if !ok {
			t.Errorf("%s: read %#v, expected an object", spelling.name, value)
			continue
		}

		for name, want := range spelling.held {
			got, exists := object[name]
			if !exists {
				t.Errorf("%s: no member named %q in %#v", spelling.name, name, object)
				continue
			}

			if !sameReading(got, want) {
				t.Errorf("%s: %q reads %q, expected %q", spelling.name, name, got, want)
			}

			if text, isText := got.(string); isText && want == text {
				if count := strings.Count(text, "\ufffd"); count > 0 &&
					!strings.Contains(spelling.text, "ufffd") {
					t.Errorf("%s: the value holds %d replacement character(s) where each of them"+
						" was a surrogate in the document: Go's decoder writes U+FFFD for both of"+
						" its spellings, and this reader is the place that must have written back"+
						" over them", spelling.name, count)
				}
			}
		}
	}
}

// TestAKeptSurrogateAndANonFiniteLiteralStandTogether asks the two mechanisms of a payload read at
// once, because they share the text of one document: the non-finite placeholders rewrite bare
// literals into strings (decode.go's prepareNonFinite), and these tags rewrite surrogates and the
// request's own NULs inside strings. Neither form is the other's - a tag puts a character after
// every NUL it holds, where a non-finite placeholder puts its body there - so neither can be
// mistaken for it, and a document using both keeps a float where Python puts one and a character
// where Python puts one. The second payload below spells the OTHER reader's marker as ordinary text
// beside a bare NaN and a surrogate: it stays that text, and the literal still becomes a float.
func TestAKeptSurrogateAndANonFiniteLiteralStandTogether(t *testing.T) {
	value, err := DecodeOneKeepingLoneSurrogates(`{"n":NaN,"s":"\ud800","f":1.5,"i":8}`)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}

	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("read %#v, expected an object", value)
	}

	number, isNumber := object["n"].(float64)
	if !isNumber || !math.IsNaN(number) {
		t.Errorf("the NaN literal reads %#v, expected a NaN float", object["n"])
	}

	if text, ok := object["s"].(string); !ok || text != surrogateHigh {
		t.Errorf("the surrogate reads %q, expected the one character", object["s"])
	}

	if held, ok := object["f"].(json.Number); !ok || held.String() != "1.5" {
		t.Errorf("the float token reads %#v, expected its own digits", object["f"])
	}

	if held, ok := object["i"].(json.Number); !ok || held.String() != "8" {
		t.Errorf("the integer token reads %#v, expected its own digits", object["i"])
	}

	// Both mechanisms over one document that also names a marker of the non-finite reader twice:
	// once as text with a NUL in front of it, once inside a list. Neither is a value Python would
	// turn into a float, and the -Infinity literal beside them must still become one.
	together, err := DecodeOneKeepingLoneSurrogates(`{"n":-Infinity,` +
		`"marker":"` + nulText + nonFiniteMarker + nulText + `",` +
		`"list":["` + nulText + nonFiniteMarker + nulText + `","\udc00"],` +
		`"plain":"gb:nf:7","s":"\ud800"}`)
	if err != nil {
		t.Fatalf("the document using both was refused: %v", err)
	}

	combined, ok := together.(map[string]any)
	if !ok {
		t.Fatalf("read %#v, expected an object", together)
	}

	if negative, isNumber := combined["n"].(float64); !isNumber || !math.IsInf(negative, -1) {
		t.Errorf("the -Infinity literal reads %#v, expected negative infinity", combined["n"])
	}

	for name, want := range map[string]string{
		"marker": "\x00" + nonFiniteMarker + "\x00",
		"plain":  "gb:nf:7",
		"s":      surrogateHigh,
	} {
		if got := combined[name]; got != want {
			t.Errorf("%q reads %#v, expected %#v", name, got, want)
		}
	}

	items, isList := combined["list"].([]any)
	if !isList || len(items) != 2 || items[0] != "\x00"+nonFiniteMarker+"\x00" ||
		items[1] != surrogateLow {
		t.Errorf("the list reads %#v, expected its marker text and the low half", combined["list"])
	}
}

// TestTheDocumentOwnTextStandsBesideTheTagsThatHoldSurrogates is the safety half of the tagging:
// every character a document spells for itself must stay exactly as it spelled it, whatever this
// reader does alongside with a real surrogate - including texts that look like a marker of either
// reader, and the tag this reader writes, which a document can spell by hand and mean as ordinary
// text. The rows of TestTheRequestReadKeepsLoneSurrogates ask the same rule one value at a time;
// this one asks several shapes inside one payload, because the rewriting is a whole-document pass.
func TestTheDocumentOwnTextStandsBesideTheTagsThatHoldSurrogates(t *testing.T) {
	spelled := nulText + nulText + nulText + nulText + surrogateMarker + nulText

	text := `{"spell":"` + spelled +
		`","tag":"` + nulText + `Sd800","escaped":"\\u0000Sd800","nf":"` + nulText + nonFiniteMarker +
		nulText + `","keep":"` + nulText + `","real":"\ud800\ud801","plain":"nothing of mine"}`

	value, err := DecodeOneKeepingLoneSurrogates(text)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}

	object, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("read %#v, expected an object", value)
	}

	for name, want := range map[string]string{
		// Four spelled NULs standing before a marker's text is far past anything this application
		// sends, and was the case a salt had to grow for; a tag cannot be mistaken for it.
		"spell":   "\x00\x00\x00\x00" + surrogateMarker + "\x00",
		"tag":     "\x00Sd800",
		"escaped": `\u0000Sd800`,
		"nf":      "\x00" + nonFiniteMarker + "\x00",
		"keep":    "\x00",
		"real":    surrogateHigh + secondHigh,
		"plain":   "nothing of mine",
	} {
		got, exists := object[name]
		if !exists {
			t.Errorf("no member named %q in %#v", name, object)
			continue
		}
		if got != want {
			t.Errorf("%q reads %#v, expected %#v", name, got, want)
		}
	}
}

// TestHoldingCharactersBackCostsWhatTheDocumentCosts is the cost half, which the safety half does
// not show: reading a payload with a few surrogates in it must grow by the tags themselves and
// nothing else, wherever the document's NULs happen to stand. A salt grew by the product of two
// unrelated numbers (how many escaped NULs a body carried somewhere, how many surrogates elsewhere),
// and even the bounded version grew by that product whenever the NULs stood where a marker body
// could be read - the shape P2-2 of the third review names. Under fixed-length tags the two
// documents below differ only in where their NULs sit, and their prepared texts grow by the same
// number of octets: six per escaped surrogate and one per NUL the document spelled.
func TestHoldingCharactersBackCostsWhatTheDocumentCosts(t *testing.T) {
	const nulCount = 512
	const surrogateCount = 64

	nuls := strings.Repeat(nulText, nulCount)
	surrogates := strings.Repeat(`\ud800`, surrogateCount)

	// The same payload contents twice over: once with the NULs standing in front of a text that
	// looks like this reader's old marker, once with them somewhere else entirely.
	adjacent := `{"marker":"` + nuls + surrogateMarker + `","held":"` + surrogates + `"}`
	spaced := `{"padded":"` + nuls + `","marker":"` + surrogateMarker +
		`","held":"` + surrogates + `"}`

	preparedAdjacent, holdsAdjacent := setSurrogatesAside(adjacent)
	preparedSpaced, holdsSpaced := setSurrogatesAside(spaced)

	if !holdsAdjacent || !holdsSpaced {
		t.Fatalf("neither document was rewritten (%t/%t), so nothing here shows what one costs",
			holdsAdjacent, holdsSpaced)
	}

	grown := map[string]int{
		"the NULs before a marker body": len(preparedAdjacent) - len(adjacent),
		"the NULs elsewhere":            len(preparedSpaced) - len(spaced),
	}
	// Each escaped surrogate is six octets standing in for twelve, and each spelled NUL gains its
	// one tag character; the old shape charged a salt of up to 513 NULs per surrogate instead.
	want := surrogateCount*(len(heldSurrogateSpelling(0xd800))-len(`\ud800`)) + nulCount*len("N")

	for name, growth := range grown {
		if growth != want {
			t.Errorf("%s: prepared grew by %d octets, expected %d - %d surrogates at %d each and"+
				" %d NUL spellings at one each", name, growth, want, surrogateCount,
				len(heldSurrogateSpelling(0xd800))-len(`\ud800`), nulCount)
		}
	}

	for _, spelling := range []struct {
		name string
		text string
		key  string
	}{{"adjacent", adjacent, "marker"}, {"spaced", spaced, "padded"}} {
		value, err := DecodeOneKeepingLoneSurrogates(spelling.text)
		if err != nil {
			t.Errorf("%s: refused: %v", spelling.name, err)
			continue
		}
		object, ok := value.(map[string]any)
		if !ok {
			continue
		}
		text, isText := object[spelling.key].(string)
		if !isText || strings.Count(text, "\x00") != nulCount {
			t.Errorf("%s: the padded value reads %d characters, expected its %d NULs and nothing"+
				" swallowed", spelling.name, len(text), nulCount)
		}
		if held, isText := object["held"].(string); !isText ||
			strings.Count(held, surrogateHigh) != surrogateCount {
			t.Errorf("%s: the surrogates read %d characters, expected %d of them",
				spelling.name, len(held), surrogateCount)
		}
	}

	// And a document with no unpaired surrogate in it at all must not be rewritten whatever else it
	// spells, so that an ordinary request keeps its text - and its positions - exactly as it came.
	// The two escapes at the end are the neighbours of the block rather than members of it: D7FF and
	// E000 are characters both decoders build, which is why scanning for "a \uDXXX-looking escape"
	// must not fire on them either.
	ordinary := `{"padded":"` + nuls + surrogateMarker + `","nf":"` + nulText + nonFiniteMarker +
		nulText + `","tag":"` + nulText + `Sd800","pair":"\ud800\udc00",` +
		`"below":"\uD7FF","above":"\uE000"}`

	if prepared, holds := setSurrogatesAside(ordinary); holds || prepared != ordinary {
		t.Errorf("a document holding no unpaired surrogate was rewritten (holds=%t, %d octets vs %d)"+
			": its own marker-shaped texts and its valid pair are nothing to tag", holds,
			len(prepared), len(ordinary))
	}
}

// TestBothReadsRefuseWhatCPythonRefusesOnEitherPath holds the boundary of the pair: whatever raises
// in json.loads on either path - an integer past the conversion limit, a second document after the
// first, an escape the grammar does not know, no document at all - is refused by both readers. The
// last block asks the same surrogate documents of each one to show that the single difference
// between them is still there: the manifest path must go on refusing, because that is where such a
// value would be stored.
func TestBothReadsRefuseWhatCPythonRefusesOnEitherPath(t *testing.T) {
	long := strings.Repeat("9", MaxIntegerDigits+1)

	for _, spelling := range []struct {
		name  string
		text  string
		marks error
	}{
		{"an integer longer than CPython converts", `{"a":` + long + `}`, ErrTooManyDigits},
		{"the same inside a document holding a surrogate",
			`{"a":"\ud800","b":` + long + `}`, ErrTooManyDigits},
		{"another document after the first", `{"a":1} {"b":"\ud800"}`, ErrExtraContent},
		{"a truncated object", `{"a":"\ud800"`, nil},
		{"an escape the grammar does not know", `{"a":"\q\ud800"}`, nil},
		// The two above are refusals the tag pass must not talk its way out of: an uppercase U names
		// no escape and a raw control byte is not allowed inside a string, whatever else the document
		// holds, so both are copied untouched rather than turned into a tagged NUL (measured on the
		// app's interpreter: "Invalid \escape" and "Invalid control character at", both with a valid
		// surrogate in the same body - evidence/gb_probe_unit15_tags.txt).
		{"an uppercase U where JSON wants a lowercase one", `{"a":"\U0000","b":"\ud800"}`, nil},
		{"a raw NUL octet inside a string", "{\"a\":\"\x00\",\"b\":\"\\ud800\"}", nil},
		{"a raw control byte inside a string", "{\"a\":\"\x01\",\"b\":\"\\ud800\"}", nil},
		{"four hex digits that name nothing", `{"a":"\uZZZZ\ud800"}`, nil},
		{"no document at all", ``, nil},
		{"a bare word", `not json`, nil},
	} {
		_, err := DecodeOneKeepingLoneSurrogates(spelling.text)
		if err == nil {
			t.Errorf("%s: accepted, expected a refusal", spelling.name)
			continue
		}

		if spelling.marks != nil && !errors.Is(err, spelling.marks) {
			t.Errorf("%s: failed with %v, expected it to be marked %v", spelling.name, err,
				spelling.marks)
		}
	}

	for _, text := range []string{
		`"\ud800"`, `{"a":"x\udc00y"}`, `["\ud800"]`,
	} {
		if _, err := DecodeOneKeepingLoneSurrogates(text); err != nil {
			t.Errorf("%s: the payload read refused it (%v), where CPython keeps the character",
				text, err)
		}

		if _, err := DecodeOne(text); !errors.Is(err, ErrInvalidSurrogate) {
			t.Errorf("%s: the manifest read answered %v; such a value would be stored there, so"+
				" that reader must go on refusing rather than indexing changed text", text, err)
		}
	}

	// The octet spelling of a surrogate is the one case where the two readers agree by accident
	// rather than by design: a manifest file cannot carry it at all, because the byte-level reader
	// that opens one refuses the surrogate block just as Python's strict utf-8 does - the rule is
	// internal/catalog/lines.go's continuationAllowed. Asked directly, DecodeOne hands U+FFFD for it,
	// the substitution Go's own decoder makes, while the payload read keeps the character: both
	// answers stay what their caller needs.
	const octetSpelled = "{\"a\":\"\xed\xa0\x80\"}"

	kept, err := DecodeOneKeepingLoneSurrogates(octetSpelled)
	if err != nil {
		t.Fatalf("the payload read refused the octet spelling: %v", err)
	}

	if object, ok := kept.(map[string]any); !ok || object["a"] != surrogateHigh {
		t.Errorf("the octet spelling reads %#v, expected the one character", kept)
	}

	if plain, err := DecodeOne(octetSpelled); err != nil {
		t.Logf("DecodeOne refuses the octet spelling outright (%v), which is more than its"+
			" documented substitution; noted rather than asserted", err)
	} else if text, isText := plain.(map[string]any)["a"].(string); !isText ||
		text == surrogateHigh {
		t.Errorf("the manifest read turned the octets into %q; Go's decoder substitutes one"+
			" U+FFFD per octet of such a sequence, so three of them are what that reader hands"+
			" back - the substitution this package avoids by refusing an escaped one, and the"+
			" reason the payload read cannot share this code path", text)
	}
}

// TestGoWritesASurrogateAsItsThreeOctets holds the Go-side fact both this package and
// internal/websettings write their code around: writing a code point of the surrogate block with
// Go's ordinary helpers substitutes U+FFFD, while the three octets that name it survive in a string
// untouched. That is why requestjson.go and jsonbytes.go write those bytes by hand rather than
// calling WriteRune, and why this file spells the expected characters as octets too. Asked of
// Go 1.24 on this machine; nothing here depends on a version newer than the one the port builds
// with.
func TestGoWritesASurrogateAsItsThreeOctets(t *testing.T) {
	var written strings.Builder

	written.WriteRune(rune(0xd800))

	if written.String() != "\ufffd" {
		t.Errorf("WriteRune of D800 wrote % x, expected the substitution Go documents",
			[]byte(written.String()))
	}

	buffer := make([]byte, 4)

	if width := utf8.EncodeRune(buffer, rune(0xdfff)); width != 3 ||
		string(buffer[:width]) != "\ufffd" {
		t.Errorf("utf8.EncodeRune of DFFF wrote % x, expected U+FFFD as well", buffer[:width])
	}

	if utf8.ValidRune(rune(0xd800)) {
		t.Error("utf8.ValidRune called D800 valid, which is why writing one substitutes")
	}

	const carried = "\xed\xa0\x80"

	if len(carried) != 3 || utf8.ValidString(carried) {
		t.Errorf("a hand-written surrogate octet sequence reads % x (valid=%t): the string form"+
			" this port carries such a character in is not valid UTF-8 by Go's test, but its bytes"+
			" must survive", []byte(carried), utf8.ValidString(carried))
	}

	first, width := utf8.DecodeRuneInString(carried)
	if first != utf8.RuneError || width != 1 {
		t.Errorf("reading that string as runes gives U+%X of size %d, which is why neither side"+
			" of this port iterates one as runes", first, width)
	}

	var built strings.Builder

	built.WriteByte(0xed)
	built.WriteByte(0xa0)
	built.WriteByte(0x80)
	built.WriteRune('Z')

	if built.String() != carried+"Z" {
		t.Errorf("three WriteByte calls then WriteRune wrote % x, expected the octets to stand"+
			" beside an ordinary character unharmed", []byte(built.String()))
	}

	if !utf8.ValidString(astral) {
		t.Error("a real astral character written through a pair is valid UTF-8 and is left alone")
	}
}

// sameReading compares a decoded member against what the reference hands back, allowing for the two
// spellings one value has here: a number is its own token, and a list or an object is compared
// member by member.
func sameReading(got, want any) bool {
	switch expected := want.(type) {
	case string:
		text, ok := got.(string)
		return ok && text == expected
	case json.Number:
		number, ok := got.(json.Number)
		return ok && number.String() == expected.String()
	case []any:
		items, ok := got.([]any)
		if !ok || len(items) != len(expected) {
			return false
		}
		for index := range items {
			if !sameReading(items[index], expected[index]) {
				return false
			}
		}
		return true
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok || len(object) != len(expected) {
			return false
		}
		for name, item := range expected {
			held, exists := object[name]
			if !exists || !sameReading(held, item) {
				return false
			}
		}
		return true
	default:
		return got == want
	}
}
