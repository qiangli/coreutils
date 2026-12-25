// Package installcmd implements a practical GNU install(1) subset:
// directory creation plus copying regular files with ownership and modes.
// Supports backup (-b), compare (-C), preserve-timestamps (-p),
// strip (-s, no-op), suffix (-S), and context (-Z, --preserve-context, no-op).
package installcmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/qiangli/coreutils/internal/destguard"
	"github.com/qiangli/coreutils/tool"
)

var cmd = &tool.Tool{
	PreviewLevel: "local-preview",
	Name:         "install",
	Synopsis:     "Copy files and set attributes, or create directories.",
	Usage: "install [OPTION]... SOURCE DEST\n" +
		"   or: install [OPTION]... SOURCE... DIRECTORY\n" +
		"   or: install -d [OPTION]... DIRECTORY...",
}

// Run is wired in init: a literal would create an initialization cycle.
func init() { cmd.Run = run; tool.Register(cmd) }

type installer struct {
	rc       *tool.RunContext
	verbose  bool
	mode     os.FileMode
	uid, gid int
	failed   bool
	backupFn func(src, dst string) error // backup handler
	suffix   string                      // backup suffix
	made     destguard.Created           // files this invocation has made
}

func run(rc *tool.RunContext, args []string) int {
	args = normalizeOptionalArgs(args)
	fs := tool.NewFlags(cmd.Name)
	dirs := fs.BoolP("directory", "d", false, "treat all arguments as directory names; create all components")
	createParents := fs.BoolP("create-leading-directories", "D", false, "create leading components of the destination")
	modeStr := fs.StringP("mode", "m", "755", "set file mode (octal)")
	targetDir := fs.StringP("target-directory", "t", "", "install into DIRECTORY")
	noTargetDir := fs.BoolP("no-target-directory", "T", false, "treat DEST as a normal file")
	verbose := fs.BoolP("verbose", "v", false, "print the name of each created file or directory")
	owner := fs.StringP("owner", "o", "", "set owner by name or numeric user ID")
	group := fs.StringP("group", "g", "", "set group by name or numeric group ID")
	backup := fs.StringP("backup", "b", "", "make a backup of each existing destination file")
	fs.Lookup("backup").NoOptDefVal = "simple"
	compare := fs.BoolP("compare", "C", false, "compare content; skip if identical")
	preserveTimestamps := fs.BoolP("preserve-timestamps", "p", false, "apply source timestamps to destination")
	strip := fs.BoolP("strip", "s", false, "strip symbol tables (no-op without native strip)")
	stripProgram := fs.String("strip-program", "strip", "program used to strip binaries (accepted as a no-op)")
	unprivileged := fs.BoolP("unprivileged", "U", false, "avoid privileged ownership/context operations")
	fs.BoolP("copy", "c", false, "ignored compatibility option")
	suffix := fs.StringP("suffix", "S", "~", "override the usual backup suffix")
	contextStr := fs.StringP("context", "Z", "", "set SELinux security context (no-op without SELinux)")
	preserveContext := fs.BoolP("preserve-context", "P", false, "preserve SELinux security context (no-op without SELinux)")
	operands, code := tool.Parse(rc, cmd, fs, args)
	if code >= 0 {
		return code
	}
	_ = contextStr
	_ = preserveContext
	_ = strip // no-op: no native strip support in pure-Go
	_ = stripProgram
	if runtime.GOOS == "windows" && fs.Changed("mode") {
		return tool.NotSupported(rc, cmd, "-m/--mode on windows (no POSIX mode bits; mapping to read-only would change the documented meaning)")
	}
	mode, errCode := parseMode(rc, *modeStr)
	if errCode >= 0 {
		return errCode
	}
	in := &installer{rc: rc, verbose: *verbose, mode: mode, uid: -1, gid: -1}
	if !*unprivileged {
		if !supportsOwnership && (fs.Changed("owner") || fs.Changed("group")) {
			return tool.NotSupported(rc, cmd, "-o/--owner and -g/--group on this platform (no POSIX ownership)")
		}
		if fs.Changed("owner") {
			id, ok := resolveID(*owner, false)
			if !ok {
				in.errf("invalid user '%s'", *owner)
				return 1
			}
			in.uid = id
		}
		if fs.Changed("group") {
			id, ok := resolveID(*group, true)
			if !ok {
				in.errf("invalid group '%s'", *group)
				return 1
			}
			in.gid = id
		}
	}

	backupMode := *backup
	hasBackup := false
	switch backupMode {
	case "", "none", "off":
		hasBackup = false
	case "simple", "never":
		hasBackup = true
	case "numbered", "t", "existing", "nil":
		return tool.NotSupported(rc, cmd, "--backup="+backupMode+" (only simple/never/none/off are supported; use --backup=simple)")
	default:
		return tool.UsageError(rc, cmd, "invalid --backup value '%s'", backupMode)
	}
	if fs.Changed("suffix") && !hasBackup {
		return tool.NotSupported(rc, cmd, "-S/--suffix without -b/--backup (pass -b/--backup with -S)")
	}
	backupSuffix := *suffix
	in.suffix = backupSuffix
	if hasBackup {
		in.backupFn = func(src, dst string) error {
			return makeBackup(rc, dst, backupSuffix, "simple")
		}
	}

	switch {
	case *dirs:
		if *targetDir != "" || *noTargetDir || *createParents || *preserveTimestamps || *compare || hasBackup {
			return tool.UsageError(rc, cmd, "the -d option cannot be combined with -D, -t, -T, -p, -C, or -b")
		}
		if len(operands) == 0 {
			return tool.UsageError(rc, cmd, "missing file operand")
		}
		for _, op := range operands {
			in.makeDir(op)
		}
	case *targetDir != "":
		if *noTargetDir {
			return tool.UsageError(rc, cmd, "cannot combine -t and -T")
		}
		if len(operands) == 0 {
			return tool.UsageError(rc, cmd, "missing file operand")
		}
		if *createParents {
			in.makeParentDir(tool.OperandJoin(*targetDir, "x"))
		}
		for _, src := range operands {
			dst := destFor(*targetDir, src)
			in.copyFile(src, dst, *createParents, *preserveTimestamps, *compare)
		}
	default:
		switch len(operands) {
		case 0:
			return tool.UsageError(rc, cmd, "missing file operand")
		case 1:
			return tool.UsageError(rc, cmd, "missing destination file operand after '%s'", operands[0])
		}
		dest := operands[len(operands)-1]
		srcs := operands[:len(operands)-1]
		if len(srcs) > 1 && *noTargetDir {
			return tool.UsageError(rc, cmd, "extra operand '%s'", srcs[1])
		}
		if len(srcs) > 1 {
			if !isDir(rc.Path(dest)) {
				fmt.Fprintf(rc.Err, "install: target '%s' is not a directory\n", dest)
				return 1
			}
			for _, src := range srcs {
				in.copyFile(src, destFor(dest, src), false, *preserveTimestamps, *compare)
			}
			break
		}
		dst := dest
		if !*noTargetDir && isDir(rc.Path(dest)) {
			dst = destFor(dest, srcs[0])
		}
		in.copyFile(srcs[0], dst, *createParents, *preserveTimestamps, *compare)
	}
	if in.failed {
		return 1
	}
	return 0
}

func parseMode(rc *tool.RunContext, s string) (os.FileMode, int) {
	n, err := strconv.ParseUint(s, 8, 32)
	if err == nil && n <= 0o7777 {
		mode := os.FileMode(n & 0o777)
		if n&0o1000 != 0 {
			mode |= os.ModeSticky
		}
		if n&0o2000 != 0 {
			mode |= os.ModeSetgid
		}
		if n&0o4000 != 0 {
			mode |= os.ModeSetuid
		}
		return mode, -1
	}
	if s == "" || allDigits(s) {
		return 0, tool.UsageError(rc, cmd, "invalid mode '%s'", s)
	}
	return 0, tool.NotSupported(rc, cmd, fmt.Sprintf("symbolic mode '%s' for -m/--mode (only octal modes)", s))
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func resolveID(spec string, group bool) (int, bool) {
	number := strings.TrimPrefix(strings.TrimLeft(spec, " \t\n\r\v\f"), "+")
	if !strings.ContainsRune(number, '_') {
		if id, err := strconv.ParseUint(number, 0, 32); err == nil {
			return ownershipID(id), true
		}
	}
	if group {
		entry, err := user.LookupGroup(spec)
		if err != nil {
			return -1, false
		}
		number = entry.Gid
	} else {
		entry, err := user.Lookup(spec)
		if err != nil {
			return -1, false
		}
		number = entry.Uid
	}
	id, err := strconv.ParseUint(number, 10, 32)
	return ownershipID(id), err == nil
}

func ownershipID(id uint64) int {
	// The all-ones uid_t/gid_t value means to leave that attribute alone.
	if id == 1<<32-1 {
		return -1
	}
	return int(id)
}

func (in *installer) setsOwnership() bool {
	return in.uid != -1 || in.gid != -1
}

func makeBackup(rc *tool.RunContext, dst, suffix, config string) error {
	backupName := dst + suffix
	if _, err := os.Stat(rc.Path(dst)); os.IsNotExist(err) {
		return nil
	}
	if config == "numbered" || config == "t" {
		for i := 1; i < 1000; i++ {
			candidate := fmt.Sprintf("%s%s.%d~", dst, suffix, i)
			if _, err := os.Stat(rc.Path(candidate)); os.IsNotExist(err) {
				backupName = candidate
				break
			}
		}
	}
	return os.Rename(rc.Path(dst), rc.Path(backupName))
}

func (in *installer) makeDir(name string) {
	if name == "" {
		in.errf("cannot create directory '': No such file or directory")
		return
	}
	if !in.rc.Effect(fmt.Sprintf("install directory and parents mode=%s", in.mode), name) {
		return
	}
	path := in.rc.Path(name)
	created := !isDir(path)
	var err error
	if created && in.setsOwnership() {
		if err = os.MkdirAll(filepath.Dir(filepath.Clean(path)), 0o777); err == nil {
			err = os.Mkdir(path, 0o700)
			if os.IsExist(err) && isDir(path) {
				created, err = false, nil
			}
		}
	} else {
		err = os.MkdirAll(path, 0o777)
	}
	if err != nil {
		in.errf("cannot create directory '%s': %s", name, reason(err))
		return
	}
	if in.setsOwnership() {
		if err := os.Chown(path, in.uid, in.gid); err != nil {
			in.errf("cannot change owner and permissions of '%s': %s", name, reason(err))
			return
		}
	}
	if err := os.Chmod(path, in.mode); err != nil {
		in.errf("cannot change permissions of '%s': %s", name, reason(err))
		return
	}
	if created {
		in.verbosef("install: creating directory '%s'", name)
	}
}

// destFor is the destination operand for one SOURCE when the target is a
// directory. tool.OperandJoin keeps it in the caller's spelling: on Windows
// filepath.Join would rewrite /tmp/d into \tmp\d, which no longer matches
// the /tmp mount (Story #682).
func destFor(dest, src string) string {
	return tool.OperandJoin(dest, filepath.Base(src))
}

func (in *installer) makeParentDir(dst string) bool {
	parent := tool.OperandDir(dst)
	if parent == "." || parent == dst {
		return true
	}
	if err := os.MkdirAll(in.rc.Path(parent), 0o777); err != nil {
		in.errf("cannot create directory '%s': %s", parent, reason(err))
		return false
	}
	return true
}

func (in *installer) copyFile(src, dst string, parents, preserveTs, compare bool) {
	if src == "" {
		in.errf("cannot stat '': No such file or directory")
		return
	}
	fi, err := os.Stat(in.rc.Path(src))
	if err != nil {
		in.errf("cannot stat '%s': %s", src, reason(err))
		return
	}
	if fi.IsDir() {
		in.errf("omitting directory '%s'", src)
		return
	}
	if !in.rc.Effect(fmt.Sprintf("install from %q mode=%s parents=%t (includes selected backup and timestamps; content comparison not evaluated)", src, in.mode, parents), dst) {
		return
	}
	if parents && !in.makeParentDir(dst) {
		return
	}

	if compare {
		srcData, err := os.ReadFile(in.rc.Path(src))
		if err != nil {
			in.errf("cannot read '%s': %s", src, reason(err))
			return
		}
		dstData, err := os.ReadFile(in.rc.Path(dst))
		if err == nil && bytes.Equal(srcData, dstData) &&
			(!in.setsOwnership() || in.attributesMatch(in.rc.Path(dst))) {
			in.verbosef("'%s' -> '%s' (unchanged, skipped)", src, dst)
			return
		}
	}

	if di, err := os.Stat(in.rc.Path(dst)); err == nil {
		if os.SameFile(fi, di) {
			in.errf("'%s' and '%s' are the same file", src, dst)
			return
		}
		if di.IsDir() {
			in.errf("cannot overwrite directory '%s' with non-directory", dst)
			return
		}
		if from, made := in.made.Find(in.rc.Path(dst)); made && !os.SameFile(from, fi) {
			in.errf("will not overwrite just-created '%s' with '%s'", dst, src)
			return
		}
		if in.backupFn != nil {
			if destguard.BackupReplacesSource(in.rc.Path(src), in.rc.Path(dst+in.suffix)) {
				in.errf("backing up '%s' might destroy source; '%s' not copied", dst, src)
				return
			}
			if err := in.backupFn(src, dst); err != nil {
				in.errf("cannot backup '%s': %s", dst, reason(err))
				return
			}
		} else {
			if err := os.Remove(in.rc.Path(dst)); err != nil {
				in.errf("cannot remove '%s': %s", dst, reason(err))
				return
			}
		}
	}
	inp, err := os.Open(in.rc.Path(src))
	if err != nil {
		in.errf("cannot open '%s' for reading: %s", src, reason(err))
		return
	}
	defer inp.Close()
	createMode := os.FileMode(0o777)
	if in.setsOwnership() {
		createMode = 0o600
	}
	out, err := os.OpenFile(in.rc.Path(dst), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, createMode)
	if err != nil {
		in.errf("cannot create regular file '%s': %s", dst, reason(err))
		return
	}
	in.made.Add(in.rc.Path(dst), fi)
	_, werr := io.Copy(out, inp)
	var ownershipErr error
	if werr == nil && in.setsOwnership() {
		ownershipErr = out.Chown(in.uid, in.gid)
	}
	cerr := out.Close()
	if werr != nil {
		in.errf("error writing '%s': %s", dst, reason(werr))
		return
	}
	if cerr != nil {
		in.errf("error writing '%s': %s", dst, reason(cerr))
		return
	}
	if ownershipErr != nil {
		in.errf("cannot change ownership of '%s': %s", dst, reason(ownershipErr))
		return
	}
	if err := os.Chmod(in.rc.Path(dst), in.mode); err != nil {
		in.errf("cannot change permissions of '%s': %s", dst, reason(err))
		return
	}
	if preserveTs {
		atime := fi.ModTime()
		if err := os.Chtimes(in.rc.Path(dst), atime, atime); err != nil {
			in.errf("cannot set timestamps of '%s': %s", dst, reason(err))
			return
		}
	}
	in.verbosef("'%s' -> '%s'", src, dst)
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func normalizeOptionalArgs(args []string) []string {
	out := make([]string, len(args))
	copy(out, args)
	for i, a := range out {
		if a == "--" {
			break
		}
		if a == "--backup" {
			out[i] = "--backup=simple"
		}
		if a == "--context" || (a == "-Z" && (i+1 >= len(out) || !strings.Contains(out[i+1], ":"))) {
			out[i] = "--context="
		}
	}
	return out
}

func (in *installer) errf(format string, a ...any) {
	fmt.Fprintf(in.rc.Err, "install: "+format+"\n", a...)
	in.failed = true
}

func (in *installer) verbosef(format string, a ...any) {
	if in.verbose {
		fmt.Fprintf(in.rc.Out, format+"\n", a...)
	}
}

// reason renders the filesystem cause of err the way GNU does: the errno
// text with its first letter capitalized, with the os wrappers unwrapped so
// the caller's own "<tool>: <name>: " prefix is not doubled. tool.SysErrString
// is the one implementation; on Windows it also maps the OS's own sentence
// ("The system cannot find the file specified.") onto the POSIX strerror
// wording every GNU diagnostic — and bash's fixtures — expect.
func reason(err error) string {
	return tool.SysErrString(err)
}
