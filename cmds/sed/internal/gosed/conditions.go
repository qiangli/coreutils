package gosed

import "fmt"

// conditions are what I'm calling the '1,10' in
// commands ike '1,10 d'.  They are the line numbers,
// regexps, and '$' that you can use to control when
// commands execute.

type condition interface {
	isMet(svm *vm) (bool, error)
}

// -----------------------------------------------------
// nevercond is the start of a 0,/regexp/ range: the range is active before
// line 1 and, once ended, never starts again.
type nevercond struct{}

func (nevercond) isMet(*vm) (bool, error) { return false, nil }

type numbercond int // for matching line number conditions

func (n numbercond) isMet(svm *vm) (bool, error) {
	return svm.lineno == int(n), nil
}

// stepcond implements GNU's first~step address: every step-th line starting
// with line first (lines first + N*step for N >= 0). A step of 0 selects line
// first alone.
type stepcond struct {
	first int
	step  int
}

func (s stepcond) isMet(svm *vm) (bool, error) {
	if svm.lineno < s.first {
		return false, nil
	}
	if s.step == 0 {
		return svm.lineno == s.first, nil
	}
	return (svm.lineno-s.first)%s.step == 0, nil
}

// relativecond implements GNU's second-address form addr,+N. Its target is
// reset whenever the first address begins a new range.
type relativecond struct {
	lines  int
	target int
}

func (r *relativecond) startRange(svm *vm) bool {
	r.target = svm.lineno + r.lines
	return r.lines == 0
}

func (r *relativecond) isMet(svm *vm) (bool, error) {
	return svm.lineno >= r.target, nil
}

// -----------------------------------------------------
type eofcond struct{} // for matching the condition '$'

func (_ eofcond) isMet(svm *vm) (bool, error) {
	return svm.lastl, nil
}

// -----------------------------------------------------
type regexpcond struct {
	re   sedRegexp // for matching regexp conditions
	null bool      // written as //: resolve against the last RE at run time
}

func (r *regexpcond) isMet(svm *vm) (bool, error) {
	re := resolveNullRE(svm, r.re, r.null)
	answer, err := re.MatchString(svm.pat)
	if err == nil {
		svm.lastRE = re
	}
	return answer, err
}

// newRECondition compiles a context address. An empty RE is POSIX's null RE:
// it stands for the last RE used, so it compiles against last — the most
// recent RE lexically before it — while remembering to prefer whatever RE the
// program has most recently APPLIED once it is running (see resolveNullRE).
func newRECondition(opts Options, s string, last string, loc *location) (*regexpcond, error) {
	null := s == ""
	if null {
		if last == "" {
			return nil, fmt.Errorf("no previous regular expression %v", loc)
		}
		s = last
	}

	re, err := opts.compileRE(s, "") // GNU BRE/ERE → RE2 (was regexp.Compile)
	if err != nil {
		err = fmt.Errorf("Regexp Error: %s %v", err.Error(), loc)
	}
	return &regexpcond{re, null}, err
}

// resolveNullRE implements the null-RE rule for one use of one RE: "the last
// RE used" is dynamic, so a // address or s//repl/ takes the RE the running
// program applied most recently, not the one that lexically precedes it. The
// compiled fallback covers the case where nothing has been applied yet — a
// null RE reachable before its predecessor ever runs, e.g. behind a branch.
//
// Callers record a resolved RE only after its match operation succeeds. This
// keeps a run-time matcher error from changing later null-RE resolution.
func resolveNullRE(svm *vm, re sedRegexp, null bool) sedRegexp {
	if null && svm.lastRE != nil {
		re = svm.lastRE
	}
	return re
}
