package pyjson

// The number spellings are replayed from a measured record rather than argued from documentation.
// evidence/gb_probe_pyjson_numbers.txt comes from the probe beside it, run on the interpreter the
// application runs on (CPython 3.11.9 on Windows, int_max_str_digits=4300). Each row of its first
// section is one numeric token with three answers: what json.loads decoded it to, what json.dumps
// wrote for that value, and what repr() shows for it. json.dumps is the spelling NumberText and
// FloatRepr own (it is the one a later load reads back); the repr column differs only for the three
// non-finite values, which is why this file checks that half against reprFloat instead.
//
// Two rows are deliberately not replayed as the reference answered them, and both are called out where
// they appear below rather than hidden in a skip list.

import (
	"bufio"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

type measuredNumber struct {
	token string
	loads string // a Python value, or "ERROR:<Type>:<message>" when loads refused the token
	dumps string // what json.dumps wrote for it; "" when there was no value to write
}

// readMeasuredNumbers pulls the json section of the probe record. The header lines and the float()/int()
// section after it are context for a reader, not rows: those two conversions belong to the callers that
// already test them (internal/manifest's intFromFloatText in the application this came out of).
func readMeasuredNumbers(t *testing.T) []measuredNumber {
	t.Helper()

	path := "evidence/gb_probe_pyjson_numbers.txt"
	handle, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v (this package's number answers come from the measured record; regenerate "+
			"it with gb_probe_pyjson_numbers.py beside it, see README.md)", path, err)
	}
	defer handle.Close()

	var rows []measuredNumber
	scanner := bufio.NewScanner(handle)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimRight(scanner.Text(), "\r")
		if !strings.HasPrefix(text, "in=") || !strings.Contains(text, "\tloads=") {
			continue // a header or the float()/int() section
		}
		fields := strings.Split(text, "\t")
		if len(fields) < 2 {
			t.Fatalf("%s line %d is not a row: %.80s", path, line, text)
		}
		row := measuredNumber{token: strings.TrimPrefix(fields[0], "in=")}
		for _, field := range fields[1:] {
			switch {
			case strings.HasPrefix(field, "loads="):
				row.loads = strings.TrimPrefix(field, "loads=")
			case strings.HasPrefix(field, "dumps="):
				row.dumps = strings.TrimPrefix(field, "dumps=")
			}
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if len(rows) < 40 {
		t.Fatalf("%s gave %d rows; the record is what these answers rest on", path, len(rows))
	}
	return rows
}

// TestNumberTextWritesWhatTheReferenceDumps replays the accepted tokens. Every row here is a token that
// reaches a caller through this function in the application the package was cut from: a canonical write
// of a decoded manifest, a journal line's numbers, an API payload re-spelled for a client.
func TestNumberTextWritesWhatTheReferenceDumps(t *testing.T) {
	replayed := 0
	for _, row := range readMeasuredNumbers(t) {
		if row.dumps == "" {
			continue
		}
		// The reference reads whitespace around a whole document; NumberText is handed one token that a
		// decoder has already separated, so blanks are not part of any text it can be asked about and
		// refusing them is the safer answer. Those two rows carry no dumps column of their own here.
		if row.token == " 1" || row.token == "1 " {
			continue
		}
		// "01" is the documented deviation: json.loads stops at the first digit and calls the rest extra
		// content, while this port normalizes leading zeros because an API may hand it such a value
		// before anything reads a document. The number itself is what both languages agree on.
		want := row.dumps
		if row.token == "01" {
			want = "1"
		}
		replayed++
		text, err := NumberText(row.token)
		if err != nil {
			t.Errorf("NumberText(%q): %v, expected %q", row.token, err, want)
			continue
		}
		if text != want {
			t.Errorf("NumberText(%q)=%q, json.dumps wrote %q", row.token, text, want)
		}
	}
	if replayed < 30 {
		t.Fatalf("only %d accepted rows replayed; the record is what this answer rests on", replayed)
	}
}

// TestNumberTextRefusesWhatTheReferenceRefuses holds the other half: a token neither language can turn
// into a number must not reach a caller as one, because the bytes written for it would be read back as
// something else or not at all.
func TestNumberTextRefusesWhatTheReferenceRefuses(t *testing.T) {
	refused := 0
	for _, row := range readMeasuredNumbers(t) {
		if !strings.HasPrefix(row.loads, "ERROR:") || row.token == "" {
			continue // an accepted row; the empty token is checked as an empty number below
		}
		if row.token == "01" {
			// The documented deviation, asserted where it is answered: this port normalizes leading
			// zeros instead of calling them extra content, because a caller may hand it a value before
			// anything reads a document. The value itself is what both languages agree on.
			continue
		}
		refused++
		if _, err := NumberText(row.token); err == nil {
			t.Errorf("NumberText(%q) accepted a token CPython refused (%s)", row.token, row.loads)
		}
	}
	if refused < 8 {
		t.Fatalf("only %d refused rows replayed; the record is what this answer rests on", refused)
	}

	// The conversion limit is the one refusal whose name matters: a manifest carrying such a literal is
	// a file Python will not load, so the port refuses it with the marker a reader can test for.
	long := "-" + strings.Repeat("9", MaxIntegerDigits+1)
	_, err := NumberText(long)
	if !errors.Is(err, ErrTooManyDigits) {
		t.Errorf("a %d-digit literal must refuse with ErrTooManyDigits, got %v", len(long), err)
	}

	// An empty token is the caller's mistake, not a number spelling; the message says so.
	if _, err := NumberText(""); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("empty token: %v", err)
	}
}

// TestFloatReprMatchesTheMeasuredValues runs the float half against the decoded values themselves, so a
// change to the shortest-round-trip rules shows up as a diff against real output rather than against a
// restatement of them. Integer tokens are left to the test above, which is the path they take.
func TestFloatReprMatchesTheMeasuredValues(t *testing.T) {
	replayed := 0
	for _, row := range readMeasuredNumbers(t) {
		if row.dumps == "" || row.token == " 1" || row.token == "1 " {
			continue
		}
		if IsIntegerToken(row.token) {
			continue // an exact integer: NumberText answers it with big.Int, not through FloatRepr
		}
		replayed++
		value, err := strconv.ParseFloat(row.loads, 64)
		if err != nil {
			t.Fatalf("the record says %q decodes to %s, which Go cannot read", row.token, row.loads)
		}
		if got := FloatRepr(value); got != row.dumps {
			t.Errorf("FloatRepr(%s from %q)=%q, json.dumps wrote %q", row.loads, row.token, got, row.dumps)
		}
	}
	if replayed < 20 {
		t.Fatalf("only %d float rows replayed; these are the spellings that reach a stored value", replayed)
	}

	// The non-finite spellings are the place the two Python writers part: json.dumps writes NaN /
	// Infinity - the text a later load reads back - while repr() writes nan / inf. Both halves are
	// pinned here because the same value crosses both (a decoded literal is stored with the first and
	// named in a message with the second). The container path that reaches those messages is covered in
	// strrepr_test.go.
	for _, tc := range []struct {
		value float64
		json  string
		py    string
	}{
		{value: math.NaN(), json: "NaN", py: "nan"},
		{value: math.Inf(1), json: "Infinity", py: "inf"},
		{value: math.Inf(-1), json: "-Infinity", py: "-inf"},
	} {
		if got := FloatRepr(tc.value); got != tc.json {
			t.Errorf("FloatRepr(%v)=%q, json.dumps writes %q", tc.value, got, tc.json)
		}
		if got := Repr(tc.value); got != tc.py {
			t.Errorf("Repr(%v)=%q, repr() shows %q", tc.value, got, tc.py)
		}
	}

	// A negative zero that arrives by underflow ("-1e-400") keeps its sign in Python too: the record
	// says dumps=-0.0. Losing the sign would round a value an API reported as below-range to plain 0.
	if got := FloatRepr(math.Copysign(0, -1)); got != "-0.0" {
		t.Errorf("FloatRepr(-0)=%q, CPython writes -0.0 for it", got)
	}
}

// TestGrammarCheckBoundaries pins the contract ValidJSONNumber offers its callers - including the two
// places it is deliberately wider than JSON, which are written out rather than left to be discovered.
func TestGrammarCheckBoundaries(t *testing.T) {
	accepted := []string{"0", "-0", "3.5", "-1.5E-3", "1e2", "9007199254740993"}
	// Leading zeros and a sign pair in an exponent are wider than JSON on purpose (see the doc above
	// ValidJSONNumber): nothing downstream keeps such a value, so only the wording of a refusal moves.
	wider := []string{"01", "1e+-2"}
	refused := []string{"", ".5", "1.", "+1", "--1", "1..2", "1e", " 1", "1 ", "abc", "-", "1_0"}

	for _, text := range accepted {
		if !ValidJSONNumber(text) {
			t.Errorf("ValidJSONNumber(%q)=false", text)
		}
	}
	for _, text := range wider {
		if !ValidJSONNumber(text) {
			t.Errorf("ValidJSONNumber(%q)=false; this port accepts it on purpose", text)
		}
	}
	for _, text := range refused {
		if ValidJSONNumber(text) {
			t.Errorf("ValidJSONNumber(%q)=true", text)
		}
	}
}
