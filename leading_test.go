package pyjson

// Direct tests for the entry a record reader reaches instead of matching on ErrExtraContent: what the
// first value is, whether anything but whitespace follows it, and which error - if any - the document
// itself gave. The pair that matters here is the last two columns: a value that stands on its own must
// keep its own answer even when what follows it is broken, because CPython's scanner raises "extra
// data" without ever converting those later bytes (the note on decodeDocument holds the reading).
// Nothing below was reasoned out: each row is what this port answers where json.loads would either
// return a value or raise, and the lone-surrogate rows are the interpreter's refusals from
// evidence/gb_probe_unit15_surrogate.txt.

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodeLeadingReportsTheFirstValueAndWhatFollows(t *testing.T) {
	cases := []struct {
		name    string
		text    string
		wantAny bool  // the first value must be an object, whatever its contents
		extra   bool  // anything but whitespace after the value
		fails   error // nil means: no error at all
	}{
		{name: "one object", text: `{}`},
		{name: "a second document after the first", text: `{} {}`, extra: true},
		{name: "plain trailing text", text: "{} junk", extra: true},
		{name: "trailing whitespace only", text: "{} \t\n", extra: false},
		{name: "no value at all", text: "not json", fails: errAny},
		{name: "the first object stays valid past a broken tail", text: `{} "\ud800"`, wantAny: true, extra: true},
		{name: "a lone surrogate in the value itself is refused", text: `"\ud800"`, fails: ErrInvalidSurrogate},
	}
	for _, tc := range cases {
		value, extra, err := DecodeLeading(tc.text)
		if tc.fails != nil {
			if err == nil {
				t.Errorf("%s: accepted, expected a refusal", tc.name)
				continue
			}
			if tc.fails != errAny && !errors.Is(err, tc.fails) {
				t.Errorf("%s: failed with %v, expected it to be marked %v", tc.name, err, tc.fails)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if extra != tc.extra {
			t.Errorf("%s: reported trailing content %v, expected %v", tc.name, extra, tc.extra)
		}
		if tc.wantAny && value == nil {
			t.Errorf("%s: no value reached the caller", tc.name)
		}
	}

	// An integer past the conversion limit behind a complete value is not the head value's failure:
	// CPython converts each literal as it reads that token, so the tail never gets converted.
	long := strings.Repeat("9", MaxIntegerDigits+1)
	value, extra, err := DecodeLeading(`{} ` + long)
	if err != nil || !extra {
		t.Fatalf("a long integer after a value must read as trailing content, got %v (extra=%v)", err, extra)
	}
	if _, isObject := value.(map[string]any); !isObject {
		t.Fatalf("the first value changed: %#v", value)
	}

	// The same digits standing in front of anything else are refused on their own.
	if _, _, err := DecodeLeading(long); !errors.Is(err, ErrTooManyDigits) {
		t.Errorf("a standalone %d-digit literal must be refused, got %v", len(long), err)
	}
}

// errAny marks "some error, whatever it is": the grammar refusal encoding/json answers for a document
// that holds no value has no name this port exports, and naming one here would claim more than the
// reference does.
var errAny = errors.New("any")
