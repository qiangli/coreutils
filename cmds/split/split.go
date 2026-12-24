// Package splitcmd implements split(1) per the GNU coreutils manual:
// split a file into pieces.
//
// Implemented flags: -a -b -C -d -e -l -n -t --additional-suffix
// --hex-suffixes --separator --verbose.
// Suffix naming follows GNU exactly.
package splitcmd

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/qiangli/coreutils/tool"
)

var cmd = &tool.Tool{
	Name:     "split",
	Synopsis: "Output pieces of FILE to PREFIXaa, PREFIXab, ...;\ndefault size is 1000 lines, and default PREFIX is 'x'.\nWith no FILE, or when FILE is -, read standard input.",
	Usage:    "split [OPTION]... [FILE [PREFIX]]",
}

func init() { cmd.Run = run; tool.Register(cmd) }

func run(rc *tool.RunContext, args []string) int {
	args = rewriteObsoleteNum(args)

	fs := tool.NewFlags(cmd.Name)
	posix := envPresent(rc.Env, "POSIXLY_CORRECT")
	suffixLen := fs.IntP("suffix-length", "a", 0, "generate suffixes of length N (default 2)")
	bytesV := fs.StringP("bytes", "b", "", "put SIZE bytes per output file")
	hexSuffixes := fs.StringP("hex-suffixes", "", "", "use hexadecimal suffixes, optionally starting at FROM")
	fs.Lookup("hex-suffixes").NoOptDefVal = "0"
	elideEmpty := fs.BoolP("elide-empty-files", "e", false, "do not generate empty output files with -n")
	lineBytes := fs.StringP("line-bytes", "C", "", "put at most SIZE bytes of lines per output file")
	numeric := fs.StringP("numeric-suffixes", "d", "", "use numeric suffixes starting at 0, not alphabetic")
	fs.Lookup("numeric-suffixes").NoOptDefVal = "0"
	linesV := fs.StringP("lines", "l", "", "put NUMBER lines/records per output file")
	chunksV := fs.StringP("number", "n", "", "generate CHUNKS output files; supported forms: N, K/N, l/N, l/K/N, r/N, r/K/N")
	separator := fs.StringP("separator", "t", "", "use SEP as record separator instead of newline")
	additionalSuffix := fs.StringP("additional-suffix", "", "", "additional suffix to append to output file names")
	verbose := fs.BoolP("verbose", "", false, "print a diagnostic just before each output file is opened")
	unbuffered := fs.BoolP("unbuffered", "u", false, "immediately copy input to output with '-n r/...'")
	filter := fs.StringP("filter", "", "", "write to shell COMMAND; file name is $FILE")
	hexSuffix := fs.BoolP("", "x", false, "use hexadecimal suffixes (shorthand for --hex-suffixes)")
	var operands []string
	var code int
	if posix {
		operands, code = tool.ParseRequireOrder(rc, cmd, fs, args)
	} else {
		operands, code = tool.Parse(rc, cmd, fs, args)
	}
	if code >= 0 {
		return code
	}

	if *hexSuffix {
		*hexSuffixes = "0"
		for _, f := range []string{"numeric-suffixes"} {
			if fs.Changed(f) {
				return tool.UsageError(rc, cmd, "cannot combine -x with --numeric-suffixes")
			}
		}
	}

	if *filter != "" {
		return tool.NotSupported(rc, cmd, "--filter (shell command output)")
	}

	if fs.Changed("numeric-suffixes") && *numeric != "0" {
		return tool.NotSupported(rc, cmd, "--numeric-suffixes=FROM with a nonzero start value")
	}

	if fs.Changed("hex-suffixes") {
		start, err := strconv.Atoi(*hexSuffixes)
		if err != nil || start < 0 {
			return tool.UsageError(rc, cmd, "invalid hex suffix start: %q", *hexSuffixes)
		}
	}

	nModes := 0
	for _, on := range []bool{fs.Changed("lines"), fs.Changed("bytes"), fs.Changed("number"), fs.Changed("line-bytes")} {
		if on {
			nModes++
		}
	}
	if nModes > 1 {
		return tool.UsageError(rc, cmd, "cannot split in more than one way")
	}

	if fs.Changed("suffix-length") && *suffixLen < 1 {
		return tool.UsageError(rc, cmd, "invalid suffix length: %q", strconv.Itoa(*suffixLen))
	}

	file := "-"
	prefix := "x"
	switch len(operands) {
	case 0:
	case 1:
		file = operands[0]
	case 2:
		file, prefix = operands[0], operands[1]
	default:
		return tool.UsageError(rc, cmd, "extra operand %q", operands[2])
	}

	var in io.Reader
	if file == "-" {
		in = rc.In
		if in == nil {
			in = strings.NewReader("")
		}
	} else {
		path := rc.Path(file)
		if fs.Changed("number") && !strings.HasPrefix(*chunksV, "r/") && !chunkInputHasKnownSize(path) {
			fmt.Fprintf(rc.Err, "split: %s: cannot determine file size\n", file)
			return 1
		}
		f, err := os.Open(path)
		if err != nil {
			fmt.Fprintf(rc.Err, "split: cannot open '%s' for reading: %v\n", file, sysErr(err))
			return 1
		}
		defer f.Close()
		in = f
	}

	radix := 26
	hexStart := 0
	useHex := false
	if fs.Changed("numeric-suffixes") {
		radix = 10
	}
	if fs.Changed("hex-suffixes") || *hexSuffix {
		radix = 16
		useHex = true
		hexStart, _ = strconv.Atoi(*hexSuffixes)
	}
	sfx := &suffixer{radix: radix, fixed: *suffixLen, useHex: useHex, hexStart: hexStart}
	// Issue 7 fixes the omitted -a suffix length at two characters and
	// requires failure after the resulting namespace is exhausted.  Preserve
	// GNU's auto-widening extension outside the explicitly requested POSIX
	// execution mode.
	if !fs.Changed("suffix-length") && envPresent(rc.Env, "POSIXLY_CORRECT") {
		sfx.fixed = 2
	}
	out := &outFiles{
		rc:      rc,
		prefix:  prefix,
		sfx:     sfx,
		suffix:  *additionalSuffix,
		verbose: *verbose,
	}
	defer out.close()

	var err error
	switch {
	case fs.Changed("bytes"):
		size, perr := parseSize(*bytesV)
		if perr != nil || size < 1 {
			return tool.UsageError(rc, cmd, "invalid number of bytes: %q", *bytesV)
		}
		err = splitBytes(in, out, size)
	case fs.Changed("line-bytes"):
		size, perr := parseSize(*lineBytes)
		if perr != nil || size < 1 {
			return tool.UsageError(rc, cmd, "invalid number of bytes: %q", *lineBytes)
		}
		err = splitLineBytes(in, out, size, *separator)
	case fs.Changed("number"):
		var mode chunkMode
		var k, n int64
		mode, k, n, code = parseChunks(rc, *chunksV)
		if code >= 0 {
			return code
		}
		if !fs.Changed("suffix-length") && !posix && k == 0 {
			w := 2
			capacity := int64(radix) * int64(radix)
			for capacity < n {
				w++
				if capacity > math.MaxInt64/int64(radix) {
					break
				}
				capacity *= int64(radix)
			}
			sfx.fixed = w
		}
		_ = *unbuffered
		err = splitChunks(in, out, rc.Out, k, n, mode, *elideEmpty, []byte(*separator))
	default:
		lines := int64(1000)
		if fs.Changed("lines") {
			v, perr := strconv.ParseInt(*linesV, 10, 64)
			if perr != nil || v < 1 {
				return tool.UsageError(rc, cmd, "invalid number of lines: %q", *linesV)
			}
			lines = v
		}
		if fs.Changed("separator") {
			err = splitRecords(in, out, lines, []byte(*separator))
		} else {
			err = splitLines(in, out, lines)
		}
	}
	if err != nil {
		fmt.Fprintf(rc.Err, "split: %v\n", err)
		return 1
	}
	if err := out.close(); err != nil {
		fmt.Fprintf(rc.Err, "split: %v\n", err)
		return 1
	}
	return 0
}

func envPresent(env []string, name string) bool {
	prefix := name + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return true
		}
	}
	return false
}

// chunkInputHasKnownSize reports whether a named input is safe to materialize
// for -n. Regular files have a meaningful stat size. The null device is also
// safe because it is defined to be empty; other devices and special files may
// produce an unbounded stream despite reporting a size of zero.
func chunkInputHasKnownSize(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		// Preserve the normal open diagnostic for missing or inaccessible paths.
		return true
	}
	if info.Mode().IsRegular() {
		return true
	}
	nullInfo, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(info, nullInfo)
}

func rewriteObsoleteNum(args []string) []string {
	if len(args) == 0 {
		return args
	}
	a := args[0]
	if len(a) < 2 || a[0] != '-' {
		return args
	}
	for i := 1; i < len(a); i++ {
		if a[i] < '0' || a[i] > '9' {
			return args
		}
	}
	return append([]string{"--lines=" + a[1:]}, args[1:]...)
}

type chunkMode int

const (
	chunkBytes chunkMode = iota
	chunkLines
	chunkRoundRobin
)

func parseChunks(rc *tool.RunContext, s string) (mode chunkMode, k, n int64, code int) {
	parts := strings.Split(s, "/")
	switch len(parts) {
	case 1:
		v, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || v < 1 {
			return 0, 0, 0, tool.UsageError(rc, cmd, "invalid number of chunks: %q", s)
		}
		return chunkBytes, 0, v, -1
	case 2:
		switch parts[0] {
		case "l":
			mode = chunkLines
		case "r":
			mode = chunkRoundRobin
		default:
			// K/N byte chunk to stdout; non-numeric prefixes are unsupported kinds.
			kv, kerr := strconv.ParseInt(parts[0], 10, 64)
			if kerr != nil {
				return 0, 0, 0, tool.NotSupported(rc, cmd, fmt.Sprintf("-n %s (only the N, K/N, l/N, l/K/N, r/N and r/K/N chunk forms are supported)", s))
			}
			nv, nerr := strconv.ParseInt(parts[1], 10, 64)
			if nerr != nil || kv < 1 || nv < 1 || kv > nv {
				return 0, 0, 0, tool.UsageError(rc, cmd, "invalid chunk number: %q", s)
			}
			return chunkBytes, kv, nv, -1
		}
		nv, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || nv < 1 {
			return 0, 0, 0, tool.UsageError(rc, cmd, "invalid number of chunks: %q", s)
		}
		return mode, 0, nv, -1
	case 3:
		switch parts[0] {
		case "l":
			mode = chunkLines
		case "r":
			mode = chunkRoundRobin
		default:
			return 0, 0, 0, tool.NotSupported(rc, cmd, fmt.Sprintf("-n %s (only the N, K/N, l/N, l/K/N, r/N and r/K/N chunk forms are supported)", s))
		}
		kv, kerr := strconv.ParseInt(parts[1], 10, 64)
		nv, nerr := strconv.ParseInt(parts[2], 10, 64)
		if kerr != nil || nerr != nil || kv < 1 || nv < 1 || kv > nv {
			return 0, 0, 0, tool.UsageError(rc, cmd, "invalid chunk number: %q", s)
		}
		return mode, kv, nv, -1
	default:
		return 0, 0, 0, tool.NotSupported(rc, cmd, fmt.Sprintf("-n %s (only the N, K/N, l/N, l/K/N, r/N and r/K/N chunk forms are supported)", s))
	}
}

type suffixer struct {
	radix    int
	fixed    int
	idx      int
	useHex   bool
	hexStart int
}

func (s *suffixer) symbol(d int) byte {
	if s.radix == 10 {
		return '0' + byte(d)
	}
	if s.radix == 16 {
		hd := d
		if hd < 10 {
			return '0' + byte(hd)
		}
		return 'a' + byte(hd-10)
	}
	return 'a' + byte(d)
}

func (s *suffixer) next() (string, error) {
	if s.useHex {
		idx := s.idx + s.hexStart
		s.idx++
		if s.fixed > 0 {
			limit := int64(1)
			for i := 0; i < s.fixed; i++ {
				limit *= 16
			}
			if int64(idx) >= limit {
				return "", errors.New("output file suffixes exhausted")
			}
			return fmt.Sprintf("%0*x", s.fixed, idx), nil
		}
		return fmt.Sprintf("%02x", idx), nil
	}
	idx := s.idx
	s.idx++
	if s.fixed > 0 {
		limit := int64(1)
		for i := 0; i < s.fixed; i++ {
			limit *= int64(s.radix)
			if limit > math.MaxInt32 {
				limit = math.MaxInt32
				break
			}
		}
		if int64(idx) >= limit {
			return "", errors.New("output file suffixes exhausted")
		}
		buf := make([]byte, s.fixed)
		v := idx
		for i := s.fixed - 1; i >= 0; i-- {
			buf[i] = s.symbol(v % s.radix)
			v /= s.radix
		}
		return string(buf), nil
	}
	remaining := idx
	sub := (s.radix - 1) * s.radix
	nd := 2
	for remaining >= sub {
		remaining -= sub
		sub *= s.radix
		nd++
	}
	buf := make([]byte, nd)
	v := remaining
	for i := nd - 1; i >= 0; i-- {
		buf[i] = s.symbol(v % s.radix)
		v /= s.radix
	}
	fill := strings.Repeat(string(s.symbol(s.radix-1)), nd-2)
	return fill + string(buf), nil
}

type outFiles struct {
	rc      *tool.RunContext
	prefix  string
	sfx     *suffixer
	f       *os.File
	w       *bufio.Writer
	suffix  string
	verbose bool
}

func (o *outFiles) nextFile() error {
	if err := o.close(); err != nil {
		return err
	}
	suf, err := o.sfx.next()
	if err != nil {
		return err
	}
	name := o.prefix + suf + o.suffix
	if o.verbose {
		fmt.Fprintf(o.rc.Err, "%s\n", name)
	}
	f, err := os.Create(o.rc.Path(name))
	if err != nil {
		return fmt.Errorf("%s: %v", name, sysErr(err))
	}
	o.f = f
	o.w = bufio.NewWriter(f)
	return nil
}

func (o *outFiles) write(p []byte) error {
	_, err := o.w.Write(p)
	return err
}

func (o *outFiles) close() error {
	if o.f == nil {
		return nil
	}
	var err error
	if ferr := o.w.Flush(); ferr != nil {
		err = ferr
	}
	if cerr := o.f.Close(); cerr != nil && err == nil {
		err = cerr
	}
	o.f, o.w = nil, nil
	return err
}

func splitLines(in io.Reader, out *outFiles, perFile int64) error {
	br := bufio.NewReader(in)
	var inFile int64
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			if inFile == 0 {
				if nerr := out.nextFile(); nerr != nil {
					return nerr
				}
			}
			if werr := out.write(line); werr != nil {
				return werr
			}
			inFile++
			if inFile == perFile {
				inFile = 0
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func splitRecords(in io.Reader, out *outFiles, perFile int64, sep []byte) error {
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	var lastEnd int
	var count int64
	for i := 0; i < len(data); {
		j := bytes.Index(data[i:], sep)
		if j < 0 {
			if lastEnd == 0 && count == 0 {
				if nerr := out.nextFile(); nerr != nil {
					return nerr
				}
			}
			return out.write(data[lastEnd:])
		}
		end := i + j + len(sep)
		if count == 0 {
			if nerr := out.nextFile(); nerr != nil {
				return nerr
			}
		}
		if werr := out.write(data[lastEnd:end]); werr != nil {
			return werr
		}
		lastEnd = end
		i = end
		count++
		if count == perFile {
			count = 0
		}
	}
	return nil
}

func splitBytes(in io.Reader, out *outFiles, perFile int64) error {
	buf := make([]byte, 64*1024)
	var remaining int64
	for {
		n, err := in.Read(buf)
		chunk := buf[:n]
		for len(chunk) > 0 {
			if remaining == 0 {
				if nerr := out.nextFile(); nerr != nil {
					return nerr
				}
				remaining = perFile
			}
			take := int64(len(chunk))
			if take > remaining {
				take = remaining
			}
			if werr := out.write(chunk[:take]); werr != nil {
				return werr
			}
			remaining -= take
			chunk = chunk[take:]
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func splitLineBytes(in io.Reader, out *outFiles, perFile int64, sepStr string) error {
	sep := byte('\n')
	if sepStr != "" && len(sepStr) == 1 {
		sep = sepStr[0]
	}
	br := bufio.NewReader(in)
	var inFile int64
	for {
		line, err := br.ReadBytes(sep)
		n := int64(len(line))
		for len(line) > 0 {
			if inFile == 0 {
				if nerr := out.nextFile(); nerr != nil {
					return nerr
				}
			}
			take := n
			remaining := perFile - inFile
			if take > remaining {
				take = remaining
			}
			if werr := out.write(line[:take]); werr != nil {
				return werr
			}
			inFile += take
			line = line[take:]
			n -= take
			if inFile >= perFile {
				inFile = 0
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

var readChunkInput = io.ReadAll

func splitChunks(in io.Reader, out *outFiles, stdout io.Writer, k, n int64, mode chunkMode, elideEmpty bool, separator []byte) error {
	data, err := readChunkInput(in)
	if err != nil {
		return err
	}
	size := int64(len(data))
	if mode == chunkBytes {
		base := size / n
		rem := size % n
		var start int64
		for i := int64(0); i < n; i++ {
			sz := base
			if i < rem {
				sz++
			}
			end := start + sz
			b := data[start:end]
			start = end
			if k > 0 {
				if i+1 == k && len(b) > 0 {
					_, err := stdout.Write(b)
					return err
				}
				continue
			}
			if elideEmpty && len(b) == 0 {
				continue
			}
			if err := out.nextFile(); err != nil {
				return err
			}
			if err := out.write(b); err != nil {
				return err
			}
		}
		return nil
	}
	if len(separator) == 0 {
		separator = []byte{'\n'}
	}
	if mode == chunkRoundRobin {
		buckets := make([][]byte, n)
		var pos, idx int64
		for pos < size {
			nl := int64(-1)
			if i := bytes.Index(data[pos:], separator); i >= 0 {
				nl = pos + int64(i) + int64(len(separator))
			}
			end := size
			if nl >= 0 {
				end = nl
			}
			b := idx % n
			buckets[b] = append(buckets[b], data[pos:end]...)
			pos = end
			idx++
		}
		if k > 0 {
			if len(buckets[k-1]) > 0 {
				_, err := stdout.Write(buckets[k-1])
				return err
			}
			return nil
		}
		for i := int64(0); i < n; i++ {
			if elideEmpty && len(buckets[i]) == 0 {
				continue
			}
			if err := out.nextFile(); err != nil {
				return err
			}
			if len(buckets[i]) > 0 {
				if err := out.write(buckets[i]); err != nil {
					return err
				}
			}
		}
		return nil
	}
	base := size / n
	rem := size % n
	chunkEnd := func(i int64) int64 {
		if i < rem {
			return (i + 1) * (base + 1)
		}
		return rem*(base+1) + (i-rem+1)*base
	}
	if size == 0 {
		if k > 0 || elideEmpty {
			return nil
		}
		for i := int64(0); i < n; i++ {
			if err := out.nextFile(); err != nil {
				return err
			}
		}
		return nil
	}
	cur := int64(0)
	lastOpened := int64(-1)
	if k == 0 && !elideEmpty {
		if err := out.nextFile(); err != nil {
			return err
		}
		lastOpened = 0
	}
	var pos int64
	for pos < size {
		// Advance to the chunk containing this line's starting byte (GNU split).
		for cur < n-1 && pos >= chunkEnd(cur) {
			cur++
			if k == 0 && !elideEmpty {
				if err := out.nextFile(); err != nil {
					return err
				}
				lastOpened = cur
			}
		}
		nl := int64(-1)
		if i := bytes.Index(data[pos:], separator); i >= 0 {
			nl = pos + int64(i) + int64(len(separator))
		}
		end := size
		if nl >= 0 {
			end = nl
		}
		if k > 0 {
			if cur+1 == k {
				if _, err := stdout.Write(data[pos:end]); err != nil {
					return err
				}
			}
		} else {
			if elideEmpty && cur != lastOpened {
				if err := out.nextFile(); err != nil {
					return err
				}
				lastOpened = cur
			}
			if err := out.write(data[pos:end]); err != nil {
				return err
			}
		}
		pos = end
	}
	if k == 0 && !elideEmpty {
		for cur < n-1 {
			cur++
			if err := out.nextFile(); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseSize(s string) (int64, error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, fmt.Errorf("invalid number: %q", s)
	}
	digits, suffix := s[:i], s[i:]
	mult, ok := multiplier(suffix)
	if !ok {
		return 0, fmt.Errorf("invalid suffix: %q", s)
	}
	var n int64
	for _, c := range []byte(digits) {
		d := int64(c - '0')
		if n > (math.MaxInt64-d)/10 {
			return 0, fmt.Errorf("number too large: %q", s)
		}
		n = n*10 + d
	}
	if mult != 1 && n > math.MaxInt64/mult {
		return 0, fmt.Errorf("number too large: %q", s)
	}
	return n * mult, nil
}

func multiplier(suf string) (int64, bool) {
	if suf == "" {
		return 1, true
	}
	if suf == "b" {
		return 512, true
	}
	powers := map[byte]int{'K': 1, 'M': 2, 'G': 3, 'T': 4, 'P': 5, 'E': 6}
	c := suf[0]
	if c >= 'a' && c <= 'z' {
		c -= 'a' - 'A'
	}
	p, ok := powers[c]
	if !ok {
		return 0, false
	}
	var base int64
	switch {
	case len(suf) == 1:
		base = 1024
	case len(suf) == 2 && suf[1] == 'B':
		base = 1000
	case len(suf) == 3 && suf[1] == 'i' && suf[2] == 'B':
		base = 1024
	default:
		return 0, false
	}
	m := int64(1)
	for i := 0; i < p; i++ {
		m *= base
	}
	return m, true
}

func sysErr(err error) error {
	return tool.SysErr(err)
}
