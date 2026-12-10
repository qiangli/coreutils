package gosed

import (
	"fmt"
	"strconv"
)

// these functions parse the lex'ed tokens (lex.go) and
// build a program for the engine (engine.go) to run.

var zeroBranch = cmd_newBranch(0)

type waitingBranch struct {
	ip     int       // address of the branch to fix up
	label  string    // the target label
	letter rune      // 'b' or 't' branch
	loc    *location // the original parse location
}

const (
	end_of_program_label = "the end" // has a space... no conflicts with user labels
)

type parseState struct {
	opts             Options                // options controlling regexp compilation
	toks             <-chan *token          // our input
	ins              []instruction          // the compiled instructions
	branches         []waitingBranch        // references to fix up
	b_labels         map[string]instruction // named b branch labels
	t_labels         map[string]instruction // named t branch labels
	readFile         ReadFileFunc           // file reader for the r command
	prepareWriteFile PrepareWriteFileFunc   // creates/truncates each wfile before processing
	writeFile        WriteFileFunc          // file writer for the w command
	writeFiles       []string               // wfiles encountered while compiling
	blockLevel       int                    // how deeply nested are our blocks?
	quiet            bool                   // are we building a quiet engine (-n sed)?
	lastRE           string                 // most recent non-null RE, for // (see rememberRE)
	err              error                  // record any errors we encounter
}

// rememberRE records a written-out RE so a later null RE (// or s//repl/) has
// something to compile against. Null REs themselves are not recorded — they
// are not a new RE, they are a reference to the one already remembered.
func (ps *parseState) rememberRE(re string) {
	if re != "" {
		ps.lastRE = re
	}
}

func parse(input <-chan *token, quiet bool, readFile ReadFileFunc, prepareWriteFile PrepareWriteFileFunc, writeFile WriteFileFunc, opts Options) ([]instruction, error) {
	ps := &parseState{opts: opts, toks: input, b_labels: make(map[string]instruction), t_labels: make(map[string]instruction), readFile: readFile, prepareWriteFile: prepareWriteFile, writeFile: writeFile, quiet: quiet}

	ps.ins = append(ps.ins, cmd_fillNext)
	parse_toplevel(ps)
	if ps.err == nil && ps.blockLevel > 0 {
		ps.err = fmt.Errorf("It looks like you are missing a closing brace!")
	}

	// if the parsing failed in some way, just give up now
	if ps.err != nil {
		return nil, ps.err
	}

	ps.b_labels[end_of_program_label] = cmd_newBranch(len(ps.ins))
	ps.t_labels[end_of_program_label] = cmd_newChangedBranch(len(ps.ins))
	if !ps.quiet {
		ps.ins = append(ps.ins, cmd_print)
	}
	ps.ins = append(ps.ins, zeroBranch)
	parse_resolveBranches(ps)
	if ps.err == nil {
		seen := make(map[string]struct{}, len(ps.writeFiles))
		for _, filename := range ps.writeFiles {
			if _, ok := seen[filename]; ok {
				continue
			}
			seen[filename] = struct{}{}
			if err := ps.prepareWriteFile(filename); err != nil {
				ps.err = err
				break
			}
		}
	}

	return ps.ins, ps.err
}

func parse_resolveBranches(ps *parseState) {
	waiting := ps.branches
	for idx := range waiting {
		var (
			ins instruction
			ok  bool
		)
		if waiting[idx].letter == 'b' {
			ins, ok = ps.b_labels[waiting[idx].label]
		} else {
			ins, ok = ps.t_labels[waiting[idx].label]
		}
		if !ok {
			ps.err = fmt.Errorf("unknown label %s %v", waiting[idx].label, waiting[idx].loc)
			break
		}
		ps.ins[waiting[idx].ip] = ins
	}
}

func parse_toplevel(ps *parseState) {
	for tok := range ps.toks {
		switch tok.typ {
		case tok_CMD, tok_CHANGE:
			compile_cmd(ps, tok)
		case tok_LBRACE:
			// An unaddressed brace list is a grouping construct whose body
			// executes normally. Addressed lists enter through compile_block.
			ps.blockLevel++
			parse_toplevel(ps)
		case tok_LABEL:
			compile_label(ps, tok)
		case tok_NUM:
			n, err := strconv.Atoi(tok.args[0])
			if err != nil {
				ps.err = fmt.Errorf("Bad number <%s> %v", tok.args[0], &tok.location)
				break
			}
			compile_num(ps, tok, n)
		case tok_TILDE:
			ps.err = fmt.Errorf("invalid usage of ~N as first address %v: write first~step with a starting line number (for example 0~2p or 1~2p)", &tok.location)
		case tok_DOLLAR:
			compile_cond(ps, eofcond{})
		case tok_RX:
			var rx condition
			rx, ps.err = newRECondition(ps.opts, tok.args[0], ps.lastRE, &tok.location)
			if ps.err != nil {
				break
			}
			ps.rememberRE(tok.args[0])
			compile_cond(ps, rx)
		case tok_EOL:
			// top level empty lines are OK
		case tok_RBRACE:
			if ps.blockLevel == 0 {
				ps.err = fmt.Errorf("Unexpected brace %v", &tok.location)
			}
			ps.blockLevel--
			return
		default:
			ps.err = fmt.Errorf("Unexpected token '%c' %v", tok.letter, &tok.location)
		}
		if ps.err != nil {
			break
		}
	}
}

func mustGetToken(ps *parseState) (t *token, ok bool) {
	t, ok = <-ps.toks
	if !ok {
		ps.err = fmt.Errorf("Unexpected end of script!")
	}
	return
}

// compile_cond operates when we see a condition. It looks for
// a closing condition and an inverter '!'
func compile_cond(ps *parseState, c condition) {
	tok, ok := mustGetToken(ps)
	if !ok {
		return
	}
	compile_cond_tok(ps, c, tok)
}

func compile_cond_tok(ps *parseState, c condition, tok *token) {
	switch tok.typ {
	case tok_COMMA:
		compile_twocond(ps, c)
	case tok_BANG:
		var ok bool
		tok, ok = mustGetToken(ps)
		if !ok {
			return
		}
		sc := &cmd_simplecond{c, 0, len(ps.ins) + 1}
		ps.ins = append(ps.ins, sc.run)
		compile_block(ps, tok)
		sc.metloc = len(ps.ins)
	default:
		sc := &cmd_simplecond{c, len(ps.ins) + 1, 0}
		ps.ins = append(ps.ins, sc.run)
		compile_block(ps, tok)
		sc.unmetloc = len(ps.ins)
	}
}

// compile_twocond operates when we have a comma-separated
// pair of conditions, and we are expecting to read the second
// condition next.
func compile_twocond(ps *parseState, c1 condition) {
	tok, ok := mustGetToken(ps)
	if !ok {
		return
	}

	var c2 condition

	switch tok.typ {
	case tok_NUM:
		n, err := strconv.Atoi(tok.args[0])
		if err != nil {
			ps.err = fmt.Errorf("Bad number <%s> %v", tok.args[0], &tok.location)
		}
		// GNU accepts a second address of 0: like any number at or before
		// the line that starts the range, it selects that one line.
		c2 = numbercond(n)
	case tok_RELNUM:
		n, err := strconv.Atoi(tok.args[0])
		if err != nil {
			ps.err = fmt.Errorf("Bad relative number <%s> %v", tok.args[0], &tok.location)
			break
		}
		c2 = &relativecond{lines: n}
	case tok_DOLLAR:
		c2 = eofcond{}
	case tok_RX:
		c2, ps.err = newRECondition(ps.opts, tok.args[0], ps.lastRE, &tok.location)
		if ps.err != nil {
			break
		}
		ps.rememberRE(tok.args[0])
	default:
		ps.err = fmt.Errorf("Expected a second condition after comma %v", &tok.location)
	}

	if ps.err != nil {
		return
	}
	compile_range(ps, c1, c2, false)
}

func invalidZeroAddress(ps *parseState, loc *location) {
	ps.err = fmt.Errorf("invalid usage of line address 0 %v: 0 only starts a 0,/regexp/ range or a 0~step address with step > 0; use 1 to address the first line", loc)
}

// compile_num compiles a numeric first address: plain N, GNU's first~step
// stepping address, or GNU's 0,/regexp/ range (the only non-step use of 0).
func compile_num(ps *parseState, firstTok *token, first int) {
	next, ok := mustGetToken(ps)
	if !ok {
		return
	}
	if next.typ == tok_TILDE {
		stepTok, ok := mustGetToken(ps)
		if !ok {
			return
		}
		if stepTok.typ != tok_NUM {
			ps.err = fmt.Errorf("expected a step number after '~' %v: write first~step (for example 1~2p, or 1p without '~')", &next.location)
			return
		}
		step, err := strconv.Atoi(stepTok.args[0])
		if err != nil {
			ps.err = fmt.Errorf("Bad number <%s> %v: step must be a non-negative integer in first~step", stepTok.args[0], &stepTok.location)
			return
		}
		if first == 0 && step == 0 {
			invalidZeroAddress(ps, &firstTok.location)
			return
		}
		if step == 0 {
			compile_cond(ps, numbercond(first))
			return
		}
		compile_cond(ps, stepcond{first: first, step: step})
		return
	}
	if first == 0 {
		compile_zero(ps, firstTok, next)
		return
	}
	compile_cond_tok(ps, numbercond(first), next)
}

// compile_zero compiles GNU's 0,/regexp/ address: a range that is already
// active before line 1, so the regexp can end it on line 1 itself.
func compile_zero(ps *parseState, zero *token, tok *token) {
	if tok.typ != tok_COMMA {
		invalidZeroAddress(ps, &zero.location)
		return
	}
	var ok bool
	if tok, ok = mustGetToken(ps); !ok {
		return
	}
	if tok.typ != tok_RX {
		invalidZeroAddress(ps, &zero.location)
		return
	}
	var end condition
	if end, ps.err = newRECondition(ps.opts, tok.args[0], ps.lastRE, &tok.location); ps.err != nil {
		return
	}
	ps.rememberRE(tok.args[0])
	compile_range(ps, nevercond{}, end, true)
}

// compile_range compiles what follows a two-address range: an optional '!'
// and the command or block. on starts the range already active (0,/re/).
func compile_range(ps *parseState, c1, c2 condition, on bool) {
	// now, we need to get the next token to determine if we're inverting
	// the condition...
	tok, ok := mustGetToken(ps)
	if !ok {
		return
	}

	switch tok.typ {
	case tok_BANG:
		tok, ok = mustGetToken(ps)
		if !ok {
			return
		}
		tc := newTwoCond(c1, c2, 0, len(ps.ins)+1)
		tc.isOn = on
		ps.ins = append(ps.ins, tc.run)
		compile_block(ps, tok)
		tc.metloc = len(ps.ins)
	case tok_CHANGE:
		// special case for 2-condition change command...
		// it has to be able to talk to the condition
		// to know when it's the last line of the change
		tc := newTwoCond(c1, c2, len(ps.ins)+1, 0)
		tc.isOn = on
		ps.ins = append(ps.ins, tc.run, cmd_newChanger(tok.args[0], tc))
		tc.unmetloc = len(ps.ins)
	default:
		tc := newTwoCond(c1, c2, len(ps.ins)+1, 0)
		tc.isOn = on
		ps.ins = append(ps.ins, tc.run)
		compile_block(ps, tok)
		tc.unmetloc = len(ps.ins)
	}
}

// compile_block parses a top-level block if it gets a
// LBRACE, or parses a single CMD as a block otherwise.
// Anything other than LBRACE or CMD is not allowed here.
func compile_block(ps *parseState, cmd *token) {
	switch cmd.typ {
	case tok_LBRACE:
		ps.blockLevel++
		parse_toplevel(ps)
	case tok_CMD, tok_CHANGE:
		compile_cmd(ps, cmd)
	case tok_TILDE:
		ps.err = fmt.Errorf("Unknown command '~' %v: '~' only forms a numeric first~step address (for example 1~2p)", &cmd.location)
	default:
		ps.err = fmt.Errorf("Unexpected token '%c' at start of block  %v", cmd.letter, &cmd.location)
	}
}

// compile_cmd compiles the individual sed commands
// into instructions.
func compile_cmd(ps *parseState, cmd *token) {
	switch cmd.letter {
	case '=':
		ps.ins = append(ps.ins, cmd_lineno)
	case 'l':
		ps.ins = append(ps.ins, cmd_list)
	case 'D':
		ps.ins = append(ps.ins, cmd_deleteFirstLine)
	case 'G':
		ps.ins = append(ps.ins, cmd_getapp)
	case 'H':
		ps.ins = append(ps.ins, cmd_holdapp)
	case 'N':
		ps.ins = append(ps.ins, cmd_fillNextAppend)
	case 'P':
		ps.ins = append(ps.ins, cmd_printFirstLine)
	case 'a':
		ps.ins = append(ps.ins, cmd_newAppender(cmd.args[0]))
	case 'b', 't':
		compile_branchTarget(ps, len(ps.ins), cmd)
		ps.ins = append(ps.ins, zeroBranch) // placeholder
	case 'c':
		ps.ins = append(ps.ins, cmd_newChanger(cmd.args[0], nil))
	case 'd':
		ps.ins = append(ps.ins, zeroBranch)
	case 'g':
		ps.ins = append(ps.ins, cmd_get)
	case 'h':
		ps.ins = append(ps.ins, cmd_hold)
	case 'i':
		ps.ins = append(ps.ins, cmd_newInserter(cmd.args[0]))
	case 'n':
		if !ps.quiet {
			ps.ins = append(ps.ins, cmd_print)
		}
		ps.ins = append(ps.ins, cmd_fillNext)
	case 'p':
		ps.ins = append(ps.ins, cmd_print)
	case 'q':
		if !ps.quiet {
			ps.ins = append(ps.ins, cmd_print)
		}
		ps.ins = append(ps.ins, cmd_quit)
	case 'r':
		ps.ins = append(ps.ins, cmd_newReader(cmd.args[0], ps.readFile))
	case 's':
		subst, err := newSubstitution(ps.opts, cmd.args[0], cmd.args[1], cmd.args[2], cmd.args[3], ps.lastRE, ps.writeFile)
		if err != nil {
			ps.err = fmt.Errorf("Substitution parse: %s %v", err.Error(), &cmd.location)
			break
		}
		ps.rememberRE(cmd.args[0])
		if cmd.args[3] != "" {
			ps.writeFiles = append(ps.writeFiles, cmd.args[3])
		}
		ps.ins = append(ps.ins, subst)
	case 'w':
		ps.writeFiles = append(ps.writeFiles, cmd.args[0])
		ps.ins = append(ps.ins, cmd_newWriter(cmd.args[0], ps.writeFile))
	case 'x':
		ps.ins = append(ps.ins, cmd_swap)
	case 'y':
		trans, err := newTranslation(cmd.args[0], cmd.args[1])
		if err != nil {
			ps.err = fmt.Errorf("Translation parse: %s %v", err.Error(), &cmd.location)
			break
		}
		ps.ins = append(ps.ins, trans)
	default:
		ps.err = fmt.Errorf("Unknown command '%c' %v", cmd.letter, &cmd.location)
	}
}

func compile_branchTarget(ps *parseState, ip int, cmd *token) {
	label := cmd.args[0]
	if len(label) == 0 {
		label = end_of_program_label
	}

	ps.branches = append(ps.branches, waitingBranch{ip, label, cmd.letter, &cmd.location})
}

func compile_label(ps *parseState, lbl *token) {
	name := lbl.args[0]
	if len(name) == 0 {
		ps.err = fmt.Errorf("Bad label name %v", &lbl.location)
		return
	}

	// store a branch instruction to jump to the current location.
	// They will be inserted into the instruction stream in
	// the parse_resolveBranches function.
	ps.b_labels[name] = cmd_newBranch(len(ps.ins))
	ps.t_labels[name] = cmd_newChangedBranch(len(ps.ins))
}
