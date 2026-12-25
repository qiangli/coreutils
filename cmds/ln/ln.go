// Package lncmd implements ln(1) per the GNU coreutils manual: make
// hard or symbolic links between files.
//
// Portions adapted from https://github.com/u-root/u-root cmds/core/ln (BSD-3-Clause).
// Changes: rewired to tool framework; reduced to the -s/-f/-v subset;
// operand-form detection kept, RunContext-relative path resolution
// added (symlink TARGET text is stored verbatim, as GNU does).
package lncmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/qiangli/coreutils/internal/destguard"
	"github.com/qiangli/coreutils/tool"
)

var cmd = &tool.Tool{
	PreviewLevel: "local-preview",
	Name:         "ln",
	Synopsis:     "Make links between files (hard by default, symbolic with --symbolic).",
	Usage: "ln [OPTION]... TARGET LINK_NAME\n" +
		"   or: ln [OPTION]... TARGET\n" +
		"   or: ln [OPTION]... TARGET... DIRECTORY",
}

// Run is wired in init: a literal would create an initialization cycle.
func init() { cmd.Run = run; tool.Register(cmd) }

func run(rc *tool.RunContext, args []string) int {
	fs := tool.NewFlags(cmd.Name)
	symbolic := fs.BoolP("symbolic", "s", false, "make symbolic links instead of hard links")
	force := fs.BoolP("force", "f", false, "remove existing destination files")
	logical := fs.BoolP("logical", "L", false, "dereference TARGETs that are symbolic links")
	physical := fs.BoolP("physical", "P", false, "make hard links directly to symbolic links")
	backup := fs.StringP("backup", "b", "", "make a backup of each existing destination file")
	fs.Lookup("backup").NoOptDefVal = "existing"
	suffix := fs.StringP("suffix", "S", "~", "override the usual backup suffix")
	interactive := fs.BoolP("interactive", "i", false, "prompt whether to remove destinations")
	noDeref := fs.BoolP("no-dereference", "n", false, "treat LINK_NAME as a normal file if it is a symlink to a directory")
	relative := fs.BoolP("relative", "r", false, "with -s, create links relative to link location")
	targetDir := fs.StringP("target-directory", "t", "", "specify the DIRECTORY in which to create the links")
	noTargetDir := fs.BoolP("no-target-directory", "T", false, "treat LINK_NAME as a normal file always")
	verbose := fs.BoolP("verbose", "v", false, "print name of each linked file")
	posix := envPresent(rc.Env, "POSIXLY_CORRECT")
	orderArgs := args
	if posix {
		orderArgs = posixOptionArgs(args)
	}
	replaceMode := replacementMode(orderArgs)
	var operands []string
	var code int
	// POSIX option recognition ends at the first operand, so a later "-f" or
	// "--" is a link name. GNU permits interspersed options; retain that
	// extension unless POSIXLY_CORRECT is present.
	if posix {
		operands, code = tool.ParseRequireOrder(rc, cmd, fs, tool.AliasHelpVersion(args))
	} else {
		operands, code = tool.Parse(rc, cmd, fs, tool.AliasHelpVersion(args))
	}
	if code >= 0 {
		return code
	}
	if len(operands) == 0 {
		return tool.UsageError(rc, cmd, "missing file operand")
	}
	if *targetDir != "" && *noTargetDir {
		return tool.UsageError(rc, cmd, "cannot combine -t and -T")
	}
	if *relative && !*symbolic {
		return tool.UsageError(rc, cmd, "--relative can only be used with --symbolic")
	}
	backupMode := ""
	backupRequested := fs.Changed("backup")
	if fs.Changed("backup") {
		var ok bool
		backupMode, ok = normalizeBackupMode(*backup)
		if !ok {
			return tool.NotSupported(rc, cmd, "--backup="+*backup+" (only none/simple/existing/numbered controls)")
		}
		if backupMode == "none" {
			backupRequested = false
			backupMode = ""
		}
	}
	if fs.Changed("suffix") && !backupRequested {
		return tool.NotSupported(rc, cmd, "-S/--suffix without -b/--backup (pass -b/--backup with -S)")
	}
	if !fs.Changed("suffix") {
		if envSuffix := rc.Getenv("SIMPLE_BACKUP_SUFFIX"); envSuffix != "" {
			*suffix = envSuffix
		}
	}
	if *logical && *physical {
		if lastDereferenceMode(orderArgs) == "logical" {
			*physical = false
		} else {
			*logical = false
		}
	}
	if replaceMode == "interactive" {
		*force = false
	} else if replaceMode == "force" {
		*interactive = false
	}
	reader := bufio.NewReader(rc.In)

	// Decide which GNU form applies: TARGET, TARGET LINK_NAME, or
	// TARGET... DIRECTORY (last operand is an existing directory).
	targets := operands
	linkName := ""
	dir := *targetDir
	if dir != "" {
		if fi, err := os.Stat(rc.Path(dir)); err != nil || !fi.IsDir() {
			fmt.Fprintf(rc.Err, "ln: target directory '%s' is not a directory\n", dir)
			return 1
		}
	} else if len(operands) > 1 {
		last := operands[len(operands)-1]
		if !*noTargetDir && isDestDir(rc, last, *noDeref) {
			dir = last
			targets = operands[:len(operands)-1]
		} else if len(operands) == 2 {
			targets = operands[:1]
			linkName = last
		} else {
			fmt.Fprintf(rc.Err, "ln: target '%s' is not a directory\n", last)
			return 1
		}
	}

	// Hard links this invocation made; replacing one could drop the only
	// name its content has left.
	var made destguard.Created
	exit := 0
	for _, target := range targets {
		dest := linkName
		if dest == "" {
			dest = filepath.Base(target)
		}
		if dir != "" {
			dest = destFor(dir, target)
		}
		destPath := rc.Path(dest)
		// POSIX: if the destination path exists and names the same directory
		// entry as the source, write a diagnostic and do nothing -- even when
		// -f is in effect. This prevents ln -f a a from unlinking a.
		srcPath := rc.Path(target)
		if _, err := os.Lstat(destPath); err == nil {
			if sameEntry(srcPath, destPath) {
				fmt.Fprintf(rc.Err, "ln: '%s' and '%s' are the same file\n", target, dest)
				exit = 1
				continue
			}
		}
		linkTarget := target
		if *symbolic && *relative {
			var err error
			linkTarget, err = relativeTarget(rc, target, dest)
			if err != nil {
				fmt.Fprintf(rc.Err, "ln: failed to create symbolic link '%s': %v\n", dest, reason(err))
				exit = 1
				continue
			}
		}
		if !rc.Effect(fmt.Sprintf("link from %q symbolic=%t (includes selected replacement and backup; confirmation not evaluated)", linkTarget, *symbolic), dest) {
			continue
		}
		// check refuses a replacement that would lose a file. It runs after any
		// prompt and before the destination is touched.
		check := func(backupPath string) bool {
			if backupPath != "" && destguard.BackupReplacesSource(srcPath, backupPath) {
				fmt.Fprintf(rc.Err, "ln: backing up '%s' might destroy source; '%s' not linked\n", dest, target)
				return false
			}
			if backupMode == "" && destguard.SourceReaches(srcPath, destPath) {
				fmt.Fprintf(rc.Err, "ln: '%s' and '%s' are the same file\n", target, dest)
				return false
			}
			if _, justMade := made.Find(destPath); justMade && backupMode != "numbered" {
				fmt.Fprintf(rc.Err, "ln: will not overwrite just-created '%s' with '%s'\n", dest, target)
				return false
			}
			return true
		}
		if *force {
			if !prepareExistingDestination(rc, dest, destPath, backupMode, *suffix, false, check) {
				exit = 1
				continue
			}
		} else if backupRequested || *interactive {
			ok, skipped := prepareOptionalExistingDestination(rc, reader, dest, destPath, backupMode, *suffix, *interactive, check)
			if skipped {
				continue
			}
			if !ok {
				exit = 1
				continue
			}
		}
		var err error
		if *symbolic {
			err = createSymlink(linkTarget, destPath, srcPath)
		} else {
			err = createHardLink(rc.Path(target), destPath, *logical)
		}
		if err != nil {
			kind := "hard"
			if *symbolic {
				kind = "symbolic"
			}
			fmt.Fprintf(rc.Err, "ln: failed to create %s link '%s': %v\n", kind, dest, reason(err))
			exit = 1
			continue
		}
		if !*symbolic {
			made.Add(destPath, nil)
		}
		if *verbose {
			arrow := "=>" // GNU prints => for hard links, -> for symlinks
			if *symbolic {
				arrow = "->"
			}
			fmt.Fprintf(rc.Out, "'%s' %s '%s'\n", dest, arrow, linkTarget)
		}
	}
	return exit
}

func prepareOptionalExistingDestination(rc *tool.RunContext, reader *bufio.Reader, dest, destPath, backupMode, suffix string, interactive bool, check func(backupPath string) bool) (ok, skipped bool) {
	if _, err := os.Lstat(destPath); err != nil {
		if os.IsNotExist(err) {
			return true, false
		}
		fmt.Fprintf(rc.Err, "ln: cannot access '%s': %v\n", dest, reason(err))
		return false, false
	}
	if interactive {
		if tool.PromptBlocked(rc, "ln") {
			return false, false
		}
		fmt.Fprintf(rc.Err, "ln: replace '%s'? ", dest)
		yes, err := readYes(reader)
		if err != nil && err != io.EOF {
			fmt.Fprintf(rc.Err, "ln: cannot read response: %v\n", reason(err))
			return false, false
		}
		if !yes {
			return true, true
		}
	}
	return prepareExistingDestination(rc, dest, destPath, backupMode, suffix, true, check), false
}

// prepareExistingDestination makes way for the new link, unless check refuses.
func prepareExistingDestination(rc *tool.RunContext, dest, destPath, backupMode, suffix string, mustExist bool, check func(backupPath string) bool) bool {
	if _, err := os.Lstat(destPath); err != nil {
		if os.IsNotExist(err) && !mustExist {
			return true
		}
		fmt.Fprintf(rc.Err, "ln: cannot access '%s': %v\n", dest, reason(err))
		return false
	}
	backupPath := ""
	if backupMode != "" {
		var err error
		backupPath, err = backupName(destPath, backupMode, suffix)
		if err != nil {
			fmt.Fprintf(rc.Err, "ln: cannot backup '%s': %v\n", dest, reason(err))
			return false
		}
	}
	if !check(backupPath) {
		return false
	}
	if backupPath != "" {
		if err := os.Rename(destPath, backupPath); err != nil {
			fmt.Fprintf(rc.Err, "ln: cannot backup '%s': %v\n", dest, reason(err))
			return false
		}
		return true
	}
	if err := unlinkDestination(destPath); err != nil {
		fmt.Fprintf(rc.Err, "ln: cannot remove '%s': %v\n", dest, reason(err))
		return false
	}
	return true
}

// createHardLink makes the new directory entry for a hard link.  POSIX
// Issue 7 leaves the -L/-P default implementation-defined when source_file
// is a symbolic link; this implementation documents -P (link to the symlink
// itself) as the default on platforms where hardLinkPhysical uses linkat or a
// native POSIX link syscall. os.Link cannot express that portably — darwin's
// link(2) follows symlinks — so supported Unix targets use an explicit -P
// path; fallback targets retain os.Link's platform-defined behavior.
func createHardLink(targetPath, destPath string, logical bool) error {
	if logical {
		resolved, err := filepath.EvalSymlinks(targetPath)
		if err != nil {
			return err
		}
		return os.Link(resolved, destPath)
	}
	return hardLinkPhysical(targetPath, destPath)
}

func readYes(reader *bufio.Reader) (bool, error) {
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return false, err
	}
	line = strings.TrimSpace(line)
	return strings.HasPrefix(line, "y") || strings.HasPrefix(line, "Y"), err
}

func normalizeBackupMode(mode string) (string, bool) {
	switch mode {
	case "none", "off":
		return "none", true
	case "", "existing", "nil":
		return "existing", true
	case "simple", "never":
		return "simple", true
	case "numbered", "t":
		return "numbered", true
	default:
		return "", false
	}
}

func backupName(path, mode, suffix string) (string, error) {
	if mode == "existing" {
		if hasNumberedBackup(path) {
			mode = "numbered"
		} else {
			mode = "simple"
		}
	}
	if mode == "simple" {
		return path + suffix, nil
	}
	n, err := nextNumberedBackup(path)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s.~%d~", path, n), nil
}

// destFor is the link name created under -t DIRECTORY. tool.OperandJoin
// keeps it in the caller's spelling: on Windows filepath.Join would rewrite
// /tmp/d into \tmp\d, which no longer matches the /tmp mount (Story #682).
func destFor(dir, target string) string {
	return tool.OperandJoin(dir, filepath.Base(target))
}

func hasNumberedBackup(path string) bool {
	n, err := nextNumberedBackup(path)
	return err == nil && n > 1
}

func nextNumberedBackup(path string) (int, error) {
	dir, base := filepath.Dir(path), filepath.Base(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	max := 0
	prefix := base + ".~"
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, "~") {
			continue
		}
		n, err := strconv.Atoi(name[len(prefix) : len(name)-1])
		if err == nil && n > max {
			max = n
		}
	}
	return max + 1, nil
}

func replacementMode(args []string) string {
	mode := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		switch {
		case arg == "-f" || arg == "--force":
			mode = "force"
		case arg == "-i" || arg == "--interactive":
			mode = "interactive"
		case strings.HasPrefix(arg, "--"):
			continue
		case strings.HasPrefix(arg, "-") && arg != "-":
			for _, r := range arg[1:] {
				switch r {
				case 'f':
					mode = "force"
				case 'i':
					mode = "interactive"
				}
			}
		}
	}
	return mode
}

func lastDereferenceMode(args []string) string {
	mode := ""
	for _, arg := range args {
		if arg == "--" {
			break
		}
		switch {
		case arg == "-L" || arg == "--logical":
			mode = "logical"
		case arg == "-P" || arg == "--physical":
			mode = "physical"
		case strings.HasPrefix(arg, "--"):
			continue
		case strings.HasPrefix(arg, "-") && arg != "-":
			for _, r := range arg[1:] {
				switch r {
				case 'L':
					mode = "logical"
				case 'P':
					mode = "physical"
				}
			}
		}
	}
	return mode
}

// posixOptionArgs returns only the arguments ParseRequireOrder recognizes as
// options. Required option values are skipped: they are neither options nor
// the first operand boundary.
func posixOptionArgs(args []string) []string {
	options := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(options, arg)
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			return options
		}
		options = append(options, arg)
		if optionConsumesNext(arg) && i+1 < len(args) {
			i++
		}
	}
	return options
}

func optionConsumesNext(arg string) bool {
	if strings.HasPrefix(arg, "--") {
		if strings.Contains(arg, "=") {
			return false
		}
		name := strings.TrimPrefix(arg, "--")
		matches := 0
		matched := ""
		for _, candidate := range []string{
			"symbolic", "force", "logical", "physical", "backup", "suffix",
			"interactive", "no-dereference", "relative", "target-directory",
			"no-target-directory", "verbose", "help", "version",
		} {
			if strings.HasPrefix(candidate, name) {
				matches++
				matched = candidate
			}
		}
		return matches == 1 && (matched == "suffix" || matched == "target-directory")
	}
	for i := 1; i < len(arg); i++ {
		if arg[i] == 'S' || arg[i] == 't' {
			return i == len(arg)-1
		}
	}
	return false
}

// envPresent reports whether key is assigned in the invocation environment,
// even to an empty value; GNU's POSIXLY_CORRECT convention is presence-based.
func envPresent(env []string, key string) bool {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return true
		}
	}
	return false
}

func isDestDir(rc *tool.RunContext, operand string, noDeref bool) bool {
	var (
		fi  os.FileInfo
		err error
	)
	if noDeref {
		fi, err = os.Lstat(rc.Path(operand))
	} else {
		fi, err = os.Stat(rc.Path(operand))
	}
	return err == nil && fi.IsDir()
}

// sameEntry reports whether a and b name the same directory entry.  Comparing
// path strings is insufficient here: a and b may be aliases (for example,
// two hard-link names, or paths containing symlinked directories).  GNU ln
// diagnoses that case before -f can unlink the existing name.
func sameEntry(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ai, errA := os.Lstat(a)
	bi, errB := os.Lstat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}

func relativeTarget(rc *tool.RunContext, target, dest string) (string, error) {
	targetAbs := rc.Path(target)
	if !filepath.IsAbs(targetAbs) {
		targetAbs = filepath.Join(rc.Dir, target)
	}
	destDir := filepath.Dir(rc.Path(dest))
	rel, err := filepath.Rel(destDir, targetAbs)
	if err != nil {
		return "", err
	}
	return rel, nil
}

// reason unwraps os wrapper errors and GNU-capitalizes so diagnostics read
// like GNU's (strerror shape).
func reason(err error) error {
	return tool.SysErr(err)
}
