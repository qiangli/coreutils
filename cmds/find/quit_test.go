package findcmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// -quit as GNU find and BSD find document it: stop at once. The actions
// already evaluated for the current file stand; no further test, action,
// file or path operand is processed; the exit status is what the errors
// so far make it. Callers write `find DIR ... -print -quit | grep -q .`.

// quitTree: a/1.j a/2.j a/3.j (journals), a/x.txt, b/4.j.
func quitTree(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, f := range []string{"a/1.j", "a/2.j", "a/3.j", "a/x.txt", "b/4.j"} {
		p := filepath.Join(d, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func lines(s string) []string {
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func TestQuitZeroMatches(t *testing.T) {
	d := quitTree(t)
	out, errOut, code := runFind(t, d, ".", "-name", "*.none", "-print", "-quit")
	if out != "" || errOut != "" || code != 0 {
		t.Fatalf("zero matches: out %q err %q code %d; want empty, empty, 0", out, errOut, code)
	}
}

func TestQuitOneMatch(t *testing.T) {
	d := quitTree(t)
	out, errOut, code := runFind(t, d, ".", "-name", "*.txt", "-print", "-quit")
	if out != "./a/x.txt\n" || errOut != "" || code != 0 {
		t.Fatalf("one match: out %q err %q code %d; want ./a/x.txt, empty, 0", out, errOut, code)
	}
}

func TestQuitManyMatchesPrintsOnlyTheFirst(t *testing.T) {
	d := quitTree(t)
	out, errOut, code := runFind(t, d, ".", "-type", "f", "-name", "*.j", "-print", "-quit")
	if got := lines(out); len(got) != 1 || got[0] != "./a/1.j" || errOut != "" || code != 0 {
		t.Fatalf("many matches: out %q err %q code %d; want exactly ./a/1.j, empty, 0", out, errOut, code)
	}
}

// -quit after a false test is never reached for that file: the walk goes on.
func TestQuitAfterFalseTestIsNotReached(t *testing.T) {
	d := quitTree(t)
	out, _, code := runFind(t, d, ".", "-type", "f", "-name", "*.zzz", "-quit", "-o", "-type", "f", "-print")
	if got := lines(out); len(got) != 5 || code != 0 {
		t.Fatalf("false test before -quit: out %q code %d; want all 5 files, 0", out, code)
	}
	// And a false test with no alternative: nothing printed, the whole tree walked.
	out, _, code = runFind(t, d, ".", "-name", "*.zzz", "-quit")
	if out != "" || code != 0 {
		t.Fatalf("-name nomatch -quit: out %q code %d; want empty, 0", out, code)
	}
}

// Without an explicit action the default -print applies after the whole
// expression, and -quit stops before it (GNU: `find . -quit` prints nothing).
func TestQuitBeforeDefaultPrint(t *testing.T) {
	d := quitTree(t)
	out, _, code := runFind(t, d, ".", "-name", "*.j", "-quit")
	if out != "" || code != 0 {
		t.Fatalf("-quit with the default action: out %q code %d; want empty, 0", out, code)
	}
}

// Later path operands are not visited.
func TestQuitSkipsLaterPathOperands(t *testing.T) {
	d := quitTree(t)
	out, _, code := runFind(t, d, "a", "b", "-name", "*.j", "-print", "-quit")
	if out != "a/1.j\n" || code != 0 {
		t.Fatalf("two operands: out %q code %d; want a/1.j only, 0", out, code)
	}
}

// Actions after -quit in the same conjunction are not evaluated.
func TestQuitStopsTheRestOfTheExpression(t *testing.T) {
	d := quitTree(t)
	out, _, _ := runFind(t, d, ".", "-name", "x.txt", "-quit", "-print")
	if out != "" {
		t.Fatalf("-quit -print: out %q; want empty (nothing after -quit runs)", out)
	}
}

// With -depth the walk still stops at the first match.
func TestQuitWithDepth(t *testing.T) {
	d := quitTree(t)
	out, _, code := runFind(t, d, ".", "-depth", "-type", "f", "-print", "-quit")
	if got := lines(out); len(got) != 1 || code != 0 {
		t.Fatalf("-depth: out %q code %d; want one path, 0", out, code)
	}
}

// Pending -exec ... {} + command lines still run (GNU documents this).
func TestQuitFlushesExecPlus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs echo as an external utility")
	}
	d := quitTree(t)
	out, _, code := runFind(t, d, ".", "-name", "*.j", "-exec", "echo", "{}", "+", "-quit")
	if !strings.Contains(out, "./a/1.j") || code != 0 {
		t.Fatalf("-exec + then -quit: out %q code %d; want the batched path echoed, 0", out, code)
	}
}

// The exit status is unchanged: an error before -quit still makes it 1.
func TestQuitKeepsErrorStatus(t *testing.T) {
	d := quitTree(t)
	_, errOut, code := runFind(t, d, "missing", ".", "-name", "*.j", "-print", "-quit")
	if code != 1 || !strings.Contains(errOut, "missing") {
		t.Fatalf("error then -quit: err %q code %d; want a diagnostic for 'missing', 1", errOut, code)
	}
}

// An unknown predicate stays a loud, non-zero usage error.
func TestUnknownPredicateStaysLoud(t *testing.T) {
	out, errOut, code := runFind(t, "", ".", "-quitt")
	if out != "" || code == 0 || !strings.Contains(errOut, "-quitt") {
		t.Fatalf("unknown predicate: out %q err %q code %d; want empty, a diagnostic naming it, non-zero", out, errOut, code)
	}
}

// The predicates and actions the POSIX harness kit's local scripts use,
// each in the kit's own spelling, on a scratch tree.
func TestHarnessKitFindForms(t *testing.T) {
	d := quitTree(t)
	if err := os.WriteFile(filepath.Join(d, "a", "empty"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "b", "tool"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink("1.j", filepath.Join(d, "a", "link")); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		args []string
		want []string // nil: only check exit 0
	}{
		{[]string{".", "-mindepth", "1", "-maxdepth", "1", "-type", "d", "-print"}, []string{"./a", "./b"}},
		{[]string{"a", "-type", "f", "-name", "*.j", "-print"}, []string{"a/1.j", "a/2.j", "a/3.j"}},
		{[]string{".", "-type", "f", "-size", "0c", "-print", "-quit"}, []string{"./a/empty"}},
		{[]string{".", "-type", "f", "-size", "+0c", "-name", "4.j", "-print", "-quit"}, []string{"./b/4.j"}},
		{[]string{"b", "-type", "f", "-perm", "-0100", "-print"}, []string{"b/tool"}},
		{[]string{".", "-path", "./b/*", "-type", "f", "-print"}, []string{"./b/4.j", "./b/tool"}},
		{[]string{".", "-mindepth", "1", "!", "-type", "d", "!", "-type", "f", "-print", "-quit"}, nil},
		{[]string{"a", "-type", "f", "-name", "x.txt", "-exec", "basename", "{}", ";"}, []string{"x.txt"}},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			args []string
			want []string
		}{[]string{"a", "-type", "l", "-print"}, []string{"a/link"}})
	}
	for _, c := range cases {
		out, errOut, code := runFind(t, d, c.args...)
		if code != 0 || errOut != "" {
			t.Errorf("find %s: err %q code %d; want no error, 0", strings.Join(c.args, " "), errOut, code)
			continue
		}
		if c.want != nil && strings.Join(lines(out), ",") != strings.Join(c.want, ",") {
			t.Errorf("find %s: out %q; want %q", strings.Join(c.args, " "), lines(out), c.want)
		}
	}
	// -print0 terminates each path with NUL.
	out, _, code := runFind(t, d, "b", "-type", "f", "-name", "4.j", "-print0")
	if out != "b/4.j\x00" || code != 0 {
		t.Errorf("-print0: out %q code %d", out, code)
	}
}
