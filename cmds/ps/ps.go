// Package pscmd implements the POSIX ps(1) utility.
//
// Selection and formatting are owned here so their semantics remain testable
// independently of any host ps binary.
package pscmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/user"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"golang.org/x/term"

	"github.com/qiangli/coreutils/cmds/internal/tzenv"
	"github.com/qiangli/coreutils/pkg/locale"
	"github.com/qiangli/coreutils/tool"
)

var cmd = &tool.Tool{
	Name:     "ps",
	Synopsis: "Report process status.",
	Usage:    "ps [-aA] [-defl] [-g grouplist] [-G grouplist] [-n namelist] [-o format]... [-p proclist] [-t termlist] [-u userlist] [-U userlist] [-x] [--json]\n       ps [aeuwx]... [o format] (BSD option word, no dash: ps aux, ps axo pid,command, ps eww -o command= -p PID)",
}

type options struct {
	all, withTerminals, descendants, full, long bool
	// noTTYToo is the BSD/procps -x extension: also select processes with no
	// controlling terminal. -ax selects every process; -x alone, the
	// invoker's own processes on any terminal or none.
	noTTYToo bool
	// The BSD option word (procps ps(1) "BSD options", macOS ps(1)): the
	// letters of a dash-less first word. a lifts the "only yourself"
	// restriction (every process with a terminal, session leaders too), u
	// selects the user-oriented format, e appends the environment to the
	// command, w widens the display to 132 columns and ww removes the limit.
	bsdAll, userFormat, showEnv      bool
	wide                             int
	pids, sids, gids, eusers, rusers map[int]bool
	ttys                             map[string]bool
	format                           []column
	invokerUID                       int
	invokerTTY                       string
}

type process struct {
	pid, ppid, pgid, sid, ruid, euid, rgid, egid, nice int
	command, args, tty, ownerSID                       string
	env                                                string
	ttyUnknown, envKnown                               bool
	start                                              time.Time
	cpu                                                time.Duration
	vsz, sz, rss, memTotal                             uint64
	rssKnown                                           bool
	flags, addr                                        uint64
	state, wchan                                       string
	priority                                           int
	flagsKnown, addrKnown, priorityKnown               bool
	pgidKnown, niceKnown, cpuKnown, vszKnown, szKnown  bool
	wchanKnown                                         bool
	argvKnown                                          bool
}

type processSource interface {
	// processes enumerates the live table; withEnv also reads each
	// process's environment (the BSD e option), which costs one extra read
	// per process on Linux and is skipped otherwise.
	processes(withEnv bool) ([]process, error)
	identity() (uid int, tty string)
}

type liveProcessSource struct{}

func (liveProcessSource) identity() (int, string) { return currentUID(), currentTTY() }

type renderContext struct {
	now       time.Time
	tf        locale.TimeFormatter
	loc       *time.Location
	multibyte bool
	showEnv   bool
}

type column struct {
	name, header string
	minWidth     int
	commandMode  commandMode
}

type commandMode uint8

const (
	commandExplicit commandMode = iota
	commandDefault
	commandFull
)

func init() { cmd.Run = run; tool.Register(cmd) }

func run(rc *tool.RunContext, args []string) int {
	return runWithSource(rc, args, liveProcessSource{}, time.Now)
}

func runWithSource(rc *tool.RunContext, args []string, source processSource, now func() time.Time) int {
	fs := tool.NewFlags(cmd.Name)
	allA := fs.BoolP("all", "A", false, "select all processes")
	alla := fs.BoolP("terminal-processes", "a", false, "include terminal processes (session leaders may be omitted)")
	desc := fs.BoolP("no-leaders", "d", false, "select all processes except session leaders")
	alle := fs.BoolP("every", "e", false, "select all processes")
	full := fs.BoolP("full", "f", false, "show a full listing")
	long := fs.BoolP("long", "l", false, "show a long listing")
	jsonOut := fs.Bool("json", false, "emit a bashy-graph-v1 process stream")
	sids := fs.StringSliceP("group", "g", nil, "select processes by session-leader ID LIST")
	gids := fs.StringSliceP("Group", "G", nil, "select by real group LIST")
	namelist := fs.StringP("name-list", "n", "", "alternate system name list")
	formats := fs.StringSliceP("format", "o", nil, "select output FORMAT")
	pids := fs.StringSliceP("pid", "p", nil, "select processes by PID LIST")
	ttys := fs.StringSliceP("tty", "t", nil, "select processes by terminal LIST")
	eusers := fs.StringSliceP("user", "u", nil, "select by effective user LIST")
	rusers := fs.StringSliceP("User", "U", nil, "select by real user LIST")
	args, bsd := scanBSD(args)
	operands, code := tool.Parse(rc, cmd, fs, args)
	if code >= 0 {
		return code
	}
	if len(operands) != 0 {
		return usage(rc, "unexpected operand "+strconv.Quote(operands[0])+": ps takes no operands; POSIX options take a dash (ps -ef) and a BSD option word uses only the letters a, e, u, w, x and o FORMAT (ps aux, ps axo pid,command)")
	}
	if fs.Changed("name-list") && *namelist == "" {
		return usage(rc, "empty name list")
	}
	for _, list := range []struct {
		name   string
		values []string
	}{
		{"group", *sids}, {"Group", *gids}, {"format", *formats},
		{"pid", *pids}, {"tty", *ttys}, {"user", *eusers}, {"User", *rusers},
	} {
		if fs.Changed(list.name) && len(list.values) == 0 {
			return usage(rc, "empty "+list.name+" list")
		}
	}
	// -n supplies an alternate kernel name list. The proc-backed enumerator
	// needs no namelist, so accepting it as a no-op has the required observable
	// behavior on systems where process data is available without one.
	tf, err := locale.ResolveTime(rc.Env)
	if err != nil {
		fmt.Fprintf(rc.Err, "ps: %v\n", err)
		return 1
	}
	uid, tty := source.identity()
	o := options{all: *allA || *alle, withTerminals: *alla, descendants: *desc, full: *full, long: *long, noTTYToo: bsd.noTTY,
		bsdAll: bsd.all, userFormat: bsd.userFormat, showEnv: bsd.showEnv, wide: bsd.wide,
		invokerUID: uid, invokerTTY: tty}
	*formats = append(*formats, bsd.formats...)
	// err is reused below for all independently validated option lists.
	if o.pids, err = numberSet(*pids, nil); err != nil {
		return usage(rc, err.Error())
	}
	if o.sids, err = numberSet(*sids, nil); err != nil {
		return usage(rc, err.Error())
	}
	if o.gids, err = numberSet(*gids, lookupGroup); err != nil {
		return usage(rc, err.Error())
	}
	if o.eusers, err = numberSet(*eusers, lookupUser); err != nil {
		return usage(rc, err.Error())
	}
	if o.rusers, err = numberSet(*rusers, lookupUser); err != nil {
		return usage(rc, err.Error())
	}
	if o.ttys, err = stringSet(*ttys); err != nil {
		return usage(rc, err.Error())
	}
	o.format, err = parseFormat(*formats, o)
	if err != nil {
		return usage(rc, err.Error())
	}

	procs, err := source.processes(o.showEnv)
	if err != nil {
		fmt.Fprintf(rc.Err, "ps: %v\n", err)
		return 1
	}
	selectedProcs := procs[:0]
	for _, p := range procs {
		if selected(p, o) {
			selectedProcs = append(selectedProcs, p)
		}
	}
	procs = selectedProcs
	sort.Slice(procs, func(i, j int) bool { return procs[i].pid < procs[j].pid })
	if *jsonOut {
		if err := writeProcessGraph(rc.Out, procs); err != nil {
			if tool.IsClosedPipeError(err) && !rc.SIGPIPEIgnored {
				// A reader such as head exited early: end quietly, as cat does.
				return 0
			}
			fmt.Fprintf(rc.Err, "ps: write error: %v\n", err)
			return 1
		}
		return 0
	}
	render := renderContext{now: now(), tf: tf, loc: tzenv.Location(rc.Env), multibyte: utf8Locale(locale.Resolve(rc.Env, locale.CType)), showEnv: o.showEnv}
	columns := displayColumns(rc)
	switch {
	case o.wide >= 2:
		columns = 0 // ww: as many columns as the rows need
	case o.wide == 1 && columns > 0 && columns < 132:
		columns = 132 // w: 132 columns instead of a narrower window
	}
	if err := printTableWithContext(rc, procs, o.format, render, columns); err != nil {
		if tool.IsClosedPipeError(err) && !rc.SIGPIPEIgnored {
			// A reader such as head exited early: end quietly, as cat does.
			return 0
		}
		fmt.Fprintf(rc.Err, "ps: write error: %v\n", err)
		return 1
	}
	return 0
}

func selected(p process, o options) bool {
	explicit := o.all || o.withTerminals || o.bsdAll || o.descendants || o.noTTYToo ||
		len(o.pids)+len(o.sids)+len(o.gids)+len(o.eusers)+len(o.rusers)+len(o.ttys) > 0
	if o.all || (o.noTTYToo && (o.withTerminals || o.bsdAll)) {
		return true
	}
	// BSD a: every process that has a controlling terminal, session leaders
	// included (POSIX -a omits them).
	if o.bsdAll && p.tty != "" && p.tty != "?" {
		return true
	}
	if o.noTTYToo && (o.invokerUID < 0 || p.euid == o.invokerUID) {
		return true
	}
	if o.withTerminals && p.pid != p.sid && p.tty != "" && p.tty != "?" {
		return true
	}
	if o.descendants && p.pid != p.sid {
		return true
	}
	if o.pids[p.pid] || o.sids[p.sid] || o.gids[p.rgid] || o.eusers[p.euid] ||
		o.rusers[p.ruid] || o.ttys[terminalKey(p.tty)] {
		return true
	}
	if explicit {
		return false
	}
	// With no selection option, POSIX selects processes with the same effective
	// user and terminal as the invoker. A missing controlling terminal is a
	// terminal identity too, so two "?" processes compare equal here.
	return (o.invokerUID < 0 || p.euid == o.invokerUID) &&
		terminalKey(p.tty) == terminalKey(o.invokerTTY)
}

func parseFormat(specs []string, o options) ([]column, error) {
	standardLayout := len(specs) == 0
	if standardLayout {
		if o.userFormat {
			// procps ps(1) u, "user-oriented format"; also the macOS ps(1) u
			// column set. Its terminal header is TTY and its start header
			// START, which are not those keywords' default headers.
			specs = []string{"user,pid,pcpu,pmem,vsz,rss,tty=TTY,stat,start_time,time,args"}
		} else if o.long && o.full {
			specs = []string{"f,s,user=UID,pid,ppid,c,pri,nice,addr,sz,wchan,start,tty=TTY,time,args=CMD"}
		} else if o.long {
			specs = []string{"f,s,uid,pid,ppid,c,pri,nice,addr,sz,wchan,tty=TTY,time,comm=CMD"}
		} else if o.full {
			specs = []string{"user=UID,pid,ppid,c,start,tty=TTY,time,args=CMD"}
		} else {
			specs = []string{"pid,tty=TTY,time,comm=CMD"}
		}
	}
	var out []column
	for _, spec := range specs {
		for _, commaPart := range strings.Split(spec, ",") {
			rest := strings.TrimLeft(commaPart, " \t")
			for rest != "" {
				blank := strings.IndexAny(rest, " \t")
				eq := strings.IndexByte(rest, '=')
				var item string
				if eq >= 0 && (blank < 0 || eq < blank) {
					// Once '=' starts a header override, every remaining byte in
					// this comma-delimited component is header text. In particular,
					// blanks in "pid=Process ID" are not field separators.
					item, rest = rest, ""
				} else if blank >= 0 {
					item, rest = rest[:blank], strings.TrimLeft(rest[blank:], " \t")
				} else {
					item, rest = rest, ""
				}
				name, header, override := strings.Cut(item, "=")
				name = strings.ToLower(name)
				if name == "command" {
					// BSD and procps spell args "command"; same column.
					name = "args"
				}
				if !knownColumn(name) {
					return nil, fmt.Errorf("unknown output format %q", name)
				}
				col := column{name: name}
				if override {
					col.header = header
					if header == "" {
						col.minWidth = len(defaultHeader(name))
					}
				} else {
					col.header = defaultHeader(name)
				}
				out = append(out, col)
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty output format")
	}
	if standardLayout && !o.userFormat {
		mode := commandDefault
		if o.full {
			mode = commandFull
		}
		for i := range out {
			if out[i].name == "comm" || out[i].name == "args" {
				out[i].commandMode = mode
			}
		}
	}
	return out, nil
}

// knownColumn accepts the POSIX format keywords plus the procps ps(1)
// keywords the BSD forms need: lstart, etimes, start_time/stime, stat,
// rss and pmem. Their headers are procps's.
func knownColumn(s string) bool {
	return defaultHeader(s) != ""
}

var columnHeaders = map[string]string{"f": "F", "s": "S", "uid": "UID", "user": "USER", "ruser": "RUSER", "gid": "GID", "group": "GROUP", "rgroup": "RGROUP", "pid": "PID", "ppid": "PPID", "pgid": "PGID", "c": "C", "pcpu": "%CPU", "pmem": "%MEM", "pri": "PRI", "nice": "NI", "addr": "ADDR", "vsz": "VSZ", "sz": "SZ", "rss": "RSS", "wchan": "WCHAN", "etime": "ELAPSED", "etimes": "ELAPSED", "start": "STIME", "lstart": "STARTED", "start_time": "START", "stime": "STIME", "stat": "STAT", "time": "TIME", "tty": "TT", "comm": "COMMAND", "args": "COMMAND"}

func defaultHeader(s string) string { return columnHeaders[s] }

func printTable(rc *tool.RunContext, ps []process, cols []column) error {
	tf, _ := locale.ResolveTime([]string{"LC_ALL=C"})
	return printTableWithContext(rc, ps, cols, renderContext{now: time.Now(), tf: tf, loc: time.Local}, 0)
}

func printTableWithContext(rc *tool.RunContext, ps []process, cols []column, render renderContext, columns int) error {
	var output bytes.Buffer
	w := tabwriter.NewWriter(&output, 0, 1, 1, ' ', tabwriter.AlignRight)
	showHeader := false
	for _, c := range cols {
		if c.header != "" {
			showHeader = true
			break
		}
	}
	if showHeader {
		for i, c := range cols {
			if i > 0 {
				// tabwriter right-aligns by padding on the left. Preserve an
				// explicit inter-field blank as POSIX requires as well.
				fmt.Fprint(w, " \t")
			}
			fmt.Fprint(w, c.header)
		}
		fmt.Fprintln(w)
	}
	for _, p := range ps {
		for i, c := range cols {
			if i > 0 {
				if showHeader {
					fmt.Fprint(w, " \t")
				} else {
					fmt.Fprint(w, " ")
				}
			}
			v := columnValue(p, c, render)
			if c.minWidth > len(v) {
				v = strings.Repeat(" ", c.minWidth-len(v)) + v
			}
			fmt.Fprint(w, v)
		}
		fmt.Fprintln(w)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return writeLimited(rc.Out, output.Bytes(), columns, render.multibyte)
}

func value(p process, name string) string {
	tf, _ := locale.ResolveTime([]string{"LC_ALL=C"})
	return valueAt(p, name, renderContext{now: time.Now(), tf: tf, loc: time.Local})
}

func columnValue(p process, col column, render renderContext) string {
	var v string
	if col.commandMode != commandExplicit {
		v = standardCommand(p, col.commandMode == commandFull)
	} else {
		v = valueAt(p, col.name, render)
	}
	// BSD e: the environment follows the command, as procps and macOS ps
	// print it. Processes whose environment the kernel withholds show the
	// command alone.
	if render.showEnv && col.name == "args" && p.envKnown && p.env != "" {
		v += " " + p.env
	}
	return v
}

func standardCommand(p process, full bool) string {
	text := p.command
	if full {
		if p.argvKnown {
			text = p.args
		} else if text != "" {
			text = "[" + text + "]"
		}
	}
	if p.state == "Z" {
		if text == "" {
			return "<defunct>"
		}
		return text + " <defunct>"
	}
	if text == "" {
		return "-"
	}
	return text
}

func valueAt(p process, name string, render renderContext) string {
	switch name {
	case "f":
		if p.flagsKnown {
			return strconv.FormatUint(p.flags, 8)
		}
		return "-"
	case "s":
		if p.state != "" {
			return p.state
		}
		return "-"
	case "pri":
		if p.priorityKnown {
			return strconv.Itoa(p.priority)
		}
		return "-"
	case "addr":
		if p.addrKnown {
			return strconv.FormatUint(p.addr, 16)
		}
		return "-"
	case "wchan":
		if !p.wchanKnown && p.wchan == "" {
			return "-"
		}
		if p.wchan != "0" {
			return p.wchan
		}
		return ""
	case "uid":
		if p.ownerSID != "" {
			return p.ownerSID
		}
		if p.euid < 0 {
			return "-"
		}
		return strconv.Itoa(p.euid)
	case "gid":
		if p.egid < 0 {
			return "-"
		}
		return strconv.Itoa(p.egid)
	case "user", "ruser":
		if name == "user" && p.ownerSID != "" {
			return p.ownerSID
		}
		if name == "ruser" {
			if p.ruid < 0 {
				return "-"
			}
			return userName(p.ruid)
		}
		if p.euid < 0 {
			return "-"
		}
		return userName(p.euid)
	case "group", "rgroup":
		if name == "rgroup" {
			if p.rgid < 0 {
				return "-"
			}
			return groupName(p.rgid)
		}
		if p.egid < 0 {
			return "-"
		}
		return groupName(p.egid)
	case "pid":
		return strconv.Itoa(p.pid)
	case "ppid":
		return strconv.Itoa(p.ppid)
	case "pgid":
		if !p.pgidKnown {
			return "-"
		}
		return strconv.Itoa(p.pgid)
	case "pcpu":
		if !p.cpuKnown {
			return "-"
		}
		age := render.now.Sub(p.start)
		if p.start.IsZero() || age <= 0 {
			return "0.0"
		}
		return fmt.Sprintf("%.1f", 100*float64(p.cpu)/float64(age))
	case "c":
		if !p.cpuKnown {
			return "-"
		}
		age := render.now.Sub(p.start)
		if p.start.IsZero() || age <= 0 {
			return "0"
		}
		return strconv.FormatInt(int64(100*float64(p.cpu)/float64(age)), 10)
	case "nice":
		if !p.niceKnown {
			return "-"
		}
		return strconv.Itoa(p.nice)
	case "vsz":
		if !p.vszKnown {
			return "-"
		}
		return strconv.FormatUint(p.vsz/1024, 10)
	case "sz":
		if !p.szKnown {
			return "-"
		}
		return strconv.FormatUint(p.sz, 10)
	case "etime":
		if p.start.IsZero() {
			return "-"
		}
		return elapsed(render.now.Sub(p.start))
	case "etimes":
		if p.start.IsZero() {
			return "-"
		}
		return strconv.FormatInt(int64(max(render.now.Sub(p.start), 0).Seconds()), 10)
	case "start":
		if !p.start.IsZero() {
			return startTime(p.start.In(render.loc), render.now.In(render.loc), render.tf)
		}
		return "-"
	case "lstart":
		if !p.start.IsZero() {
			return render.tf.FormatAtJobTime(p.start.In(render.loc))
		}
		return "-"
	case "start_time", "stime":
		if !p.start.IsZero() {
			return shortStartTime(p.start.In(render.loc), render.now.In(render.loc), render.tf)
		}
		return "-"
	case "stat":
		return statCodes(p)
	case "rss":
		if !p.rssKnown {
			return "-"
		}
		return strconv.FormatUint(p.rss/1024, 10)
	case "pmem":
		if !p.rssKnown || p.memTotal == 0 {
			return "-"
		}
		return fmt.Sprintf("%.1f", 100*float64(p.rss)/float64(p.memTotal))
	case "time":
		if !p.cpuKnown {
			return "-"
		}
		return cpuTime(p.cpu)
	case "tty":
		if p.ttyUnknown {
			return "-"
		}
		if p.tty == "" {
			return "?"
		}
		return terminalDisplay(p.tty)
	case "comm":
		return p.command
	case "args":
		return p.args
	}
	return ""
}

func numberSet(values []string, lookup func(string) (int, error)) (map[int]bool, error) {
	out := map[int]bool{}
	for _, raw := range values {
		for _, s := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			n, err := strconv.Atoi(s)
			if err != nil && lookup != nil {
				n, err = lookup(s)
			}
			if err != nil || n < 0 {
				return nil, fmt.Errorf("invalid list value %q", s)
			}
			out[n] = true
		}
	}
	if len(values) != 0 && len(out) == 0 {
		return nil, fmt.Errorf("empty list")
	}
	return out, nil
}

func stringSet(values []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, raw := range values {
		for _, s := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
			if s = terminalKey(strings.TrimSpace(s)); s != "" {
				out[s] = true
			}
		}
	}
	if len(values) != 0 && len(out) == 0 {
		return nil, fmt.Errorf("empty list")
	}
	return out, nil
}
func terminalDisplay(s string) string { return strings.TrimPrefix(s, "/dev/") }
func terminalKey(s string) string     { return strings.TrimPrefix(terminalDisplay(s), "tty") }

var (
	lookupUserName  = user.Lookup
	lookupGroupName = user.LookupGroup
	lookupUserID    = user.LookupId
	lookupGroupID   = user.LookupGroupId
)

func lookupUser(s string) (int, error) {
	u, err := lookupUserName(s)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(u.Uid)
}
func lookupGroup(s string) (int, error) {
	g, err := lookupGroupName(s)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(g.Gid)
}
func userName(id int) string {
	if u, err := lookupUserID(strconv.Itoa(id)); err == nil && u.Username != "" {
		return u.Username
	}
	return strconv.Itoa(id)
}
func groupName(id int) string {
	if g, err := lookupGroupID(strconv.Itoa(id)); err == nil && g.Name != "" {
		return g.Name
	}
	return strconv.Itoa(id)
}
func elapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d.Seconds())
	if s >= 86400 {
		return fmt.Sprintf("%d-%02d:%02d:%02d", s/86400, s/3600%24, s/60%60, s%60)
	}
	if s >= 3600 {
		return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}
func cpuTime(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d.Seconds())
	if s >= 86400 {
		return fmt.Sprintf("%d-%02d:%02d:%02d", s/86400, s/3600%24, s/60%60, s%60)
	}
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

func startTime(start, now time.Time, tf locale.TimeFormatter) string {
	age := now.Sub(start)
	if age >= 0 && age < 24*time.Hour {
		return start.Format("15:04:05")
	}
	// The bounded locale formatter owns month spelling and output encoding.
	// Its final clock component is not part of ps's older-than-24h STIME.
	formatted := tf.FormatMonthDayTime(start)
	if i := strings.LastIndexByte(formatted, ' '); i >= 0 {
		return strings.TrimRight(formatted[:i], " ")
	}
	return formatted
}

// shortStartTime is the procps start_time/stime (BSD START) shape: HH:MM for
// a process started today, MmmDD within the year, otherwise the year.
func shortStartTime(start, now time.Time, tf locale.TimeFormatter) string {
	if start.Year() == now.Year() && start.YearDay() == now.YearDay() {
		return start.Format("15:04")
	}
	if start.Year() == now.Year() {
		if s, err := tf.Format(start, "%b%d"); err == nil {
			return s
		}
		return start.Format("Jan02")
	}
	return strconv.Itoa(start.Year())
}

// statCodes is the procps multi-character STAT: the one-letter state and
// the modifiers this source can observe (< high priority, N low priority,
// s session leader). The foreground (+), locked (L) and multi-threaded (l)
// modifiers need data the enumerators do not read and are not shown.
func statCodes(p process) string {
	if p.state == "" {
		return "-"
	}
	var b strings.Builder
	b.WriteString(p.state)
	if p.niceKnown && p.nice < 0 {
		b.WriteByte('<')
	}
	if p.niceKnown && p.nice > 0 {
		b.WriteByte('N')
	}
	if p.pid == p.sid {
		b.WriteByte('s')
	}
	return b.String()
}

func displayColumns(rc *tool.RunContext) int {
	for i := len(rc.Env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(rc.Env[i], "COLUMNS="); ok {
			n, err := strconv.Atoi(v)
			if err == nil && n > 0 {
				return n
			}
			break
		}
	}
	if f, ok := rc.Out.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		if width, _, err := term.GetSize(int(f.Fd())); err == nil && width > 0 {
			return width
		}
	}
	return 0
}

func utf8Locale(name string) bool {
	name, _, _ = strings.Cut(name, "@")
	_, codeset, ok := strings.Cut(name, ".")
	if !ok {
		return false
	}
	codeset = strings.ToUpper(strings.NewReplacer("-", "", "_", "").Replace(codeset))
	return codeset == "UTF8"
}

func writeAll(out io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := out.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}

func writeLimited(out io.Writer, data []byte, columns int, multibyte bool) error {
	if columns <= 0 {
		return writeAll(out, data)
	}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		var line []byte
		if i < 0 {
			line, data = data, nil
		} else {
			line, data = data[:i], data[i+1:]
		}
		limited := line
		if !multibyte && len(limited) > columns {
			// In the single-byte C/POSIX locale every byte is one text
			// column, including bytes that happen to form UTF-8 elsewhere.
			limited = limited[:columns]
		} else if multibyte {
			used, at := 0, 0
			for at < len(line) {
				r, size := utf8.DecodeRune(line[at:])
				width := runewidth.RuneWidth(r)
				if width < 0 {
					width = 0
				}
				if used+width > columns {
					limited = line[:at]
					break
				}
				used += width
				at += size
			}
		}
		if err := writeAll(out, limited); err != nil {
			return err
		}
		if i >= 0 {
			if err := writeAll(out, []byte{'\n'}); err != nil {
				return err
			}
		}
	}
	return nil
}
func usage(rc *tool.RunContext, msg string) int {
	fmt.Fprintf(rc.Err, "ps: %s\nUsage: %s\n", msg, cmd.Usage)
	return 2
}

// bsdOptions are the BSD/procps letters that have no POSIX short option:
// -x inside a dash cluster, and every letter of a dash-less option word.
type bsdOptions struct {
	noTTY, all, userFormat, showEnv bool
	formatMissing                   bool
	wide                            int
	formats                         []string
}

// scanBSD removes what pflag cannot parse before it runs: the BSD/procps -x
// extension inside short-option clusters (-x, -ax, -axo FORMAT), and the
// dash-less BSD option word (ps aux, ps axo pid,command, ps eww -o command=).
// A word is a BSD option word when it is made only of the letters a, e, u,
// w, x and o, where o takes the rest of the word or the next argument as its
// FORMAT; any other operand is left for the usage error. Option arguments
// are never scanned: after an option that takes a value, the rest of the
// cluster (or the next argument) is that value. Neither form has a long
// spelling, and coreutils never invents one.
func scanBSD(args []string) ([]string, bsdOptions) {
	const valued = "gGnoptuU"
	valuedLong := []string{"group", "Group", "name-list", "format", "pid", "tty", "user", "User"}
	var bsd bsdOptions
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, args[i:]...)
			break
		}
		if strings.HasPrefix(a, "--") {
			out = append(out, a)
			if name := a[2:]; name != "" && !strings.Contains(name, "=") {
				for _, long := range valuedLong {
					if strings.HasPrefix(long, name) && i+1 < len(args) {
						i++
						out = append(out, args[i])
						break
					}
				}
			}
			continue
		}
		if len(a) >= 2 && a[0] == '-' {
			kept := []byte{'-'}
			takesNext := false
			for j := 1; j < len(a); j++ {
				c := a[j]
				if c == 'x' {
					bsd.noTTY = true
					continue
				}
				kept = append(kept, c)
				if strings.IndexByte(valued, c) >= 0 {
					if j == len(a)-1 {
						takesNext = true
					} else {
						kept = append(kept, a[j+1:]...)
					}
					break
				}
			}
			if len(kept) > 1 {
				out = append(out, string(kept))
			}
			if takesNext && i+1 < len(args) {
				i++
				out = append(out, args[i])
			}
			continue
		}
		word, format, consumed := parseBSDWord(a, args[i+1:])
		if word == nil {
			out = append(out, a)
			continue
		}
		bsd.noTTY = bsd.noTTY || word.noTTY
		bsd.all = bsd.all || word.all
		bsd.userFormat = bsd.userFormat || word.userFormat
		bsd.showEnv = bsd.showEnv || word.showEnv
		bsd.wide += word.wide
		if format != nil {
			bsd.formats = append(bsd.formats, *format)
		}
		if word.formatMissing {
			out = append(out, "-o")
		}
		i += consumed
	}
	return out, bsd
}

// parseBSDWord reads one dash-less option word. It returns nil when the
// word is not one (so the caller reports it as an operand), else the letters
// seen, the o FORMAT if present, and how many following arguments it used.
func parseBSDWord(word string, rest []string) (*bsdOptions, *string, int) {
	if word == "" {
		return nil, nil, 0
	}
	var o bsdOptions
	for j := 0; j < len(word); j++ {
		switch word[j] {
		case 'a':
			o.all = true
		case 'x':
			o.noTTY = true
		case 'u':
			o.userFormat = true
		case 'e':
			o.showEnv = true
		case 'w':
			o.wide++
		case 'o':
			if j+1 < len(word) {
				format := word[j+1:]
				return &o, &format, 0
			}
			if len(rest) == 0 {
				// "o" with nothing after it: hand pflag a bare -o so it
				// reports the missing FORMAT with its own diagnostic.
				o.formatMissing = true
				return &o, nil, 0
			}
			format := rest[0]
			return &o, &format, 1
		default:
			return nil, nil, 0
		}
	}
	return &o, nil, 0
}
