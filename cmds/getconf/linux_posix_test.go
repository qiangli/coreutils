//go:build linux

package getconfcmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qiangli/coreutils/tool"
	"golang.org/x/sys/unix"
)

// The Linux adapter deliberately avoids libc and derives only values exposed
// by kernel interfaces. Compare that bounded set with the host's independent
// libc implementation so a plausible but wrong selector or formula fails.
func TestLinuxDerivedValuesMatchHostGetconf(t *testing.T) {
	system, err := exec.LookPath("getconf")
	if err != nil {
		t.Skip("no independent host getconf oracle")
	}
	// ARG_MAX is absent: since 9175655a it reports min(host, Bashy launch
	// budget), pinned by TestArgMaxUsesStricterOfHostAndBashy.
	// OPEN_MAX (and STREAM_MAX, which shares its code) is absent: it reports
	// this process's RLIMIT_NOFILE soft limit, and the Go runtime raises that
	// limit to hard-1 at startup while restoring the original only for
	// exec'd children. The host getconf below is such a child, so it reports
	// the pre-raise limit and can never match an in-process query on a host
	// whose soft limit started below hard-1. It is pinned against the
	// process limit instead by TestLinuxOpenMaxReportsProcessSoftLimit.
	for _, name := range []string{
		"CHILD_MAX", "CLK_TCK", "NGROUPS_MAX",
		"PAGESIZE", "PAGE_SIZE", "SIGQUEUE_MAX", "_NPROCESSORS_CONF",
		"_NPROCESSORS_ONLN",
	} {
		wantBytes, err := exec.Command(system, name).Output()
		if err != nil {
			t.Fatalf("host getconf %s: %v", name, err)
		}
		want := strings.TrimSpace(string(wantBytes))
		got, stderr, code := runCmd(t, name)
		if code != 0 || stderr != "" || got != want {
			t.Errorf("%s = (%q, %q, %d), host getconf %q", name, got, stderr, code, want)
		}
	}
}

// OPEN_MAX is sysconf(_SC_OPEN_MAX): the calling process's RLIMIT_NOFILE
// soft limit. Lower that limit to a value chosen by this test and require
// OPEN_MAX and STREAM_MAX (same code path) to follow it exactly, so the
// check does not depend on the host's configured limits.
func TestLinuxOpenMaxReportsProcessSoftLimit(t *testing.T) {
	var orig unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &orig); err != nil {
		t.Fatalf("get RLIMIT_NOFILE: %v", err)
	}
	if orig.Cur < 128 {
		t.Skipf("soft RLIMIT_NOFILE %d is too low to lower for the OPEN_MAX check", orig.Cur)
	}
	want := orig.Cur / 2
	lowered := orig
	lowered.Cur = want
	if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &lowered); err != nil {
		t.Fatalf("lower RLIMIT_NOFILE to %d: %v", want, err)
	}
	t.Cleanup(func() {
		if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &orig); err != nil {
			t.Errorf("restore RLIMIT_NOFILE: %v", err)
		}
	})
	for _, name := range []string{"OPEN_MAX", "STREAM_MAX"} {
		got, stderr, code := runCmd(t, name)
		if code != 0 || stderr != "" || got != strconv.FormatUint(want, 10) {
			t.Errorf("%s = (%q, %q, %d), want (%q, empty, 0)", name, got, stderr, code, strconv.FormatUint(want, 10))
		}
	}
}

func TestLinuxSymlinkCapabilityUsesFilesystemType(t *testing.T) {
	for _, fsType := range []int64{unix.MSDOS_SUPER_MAGIC, unix.CRAMFS_MAGIC, unix.DEVPTS_SUPER_MAGIC} {
		if got := linuxSymlinkSupport(fsType); got != undefined {
			t.Errorf("no-symlink filesystem %#x = %q, want undefined", fsType, got)
		}
	}
	if got := linuxSymlinkSupport(unix.EXT4_SUPER_MAGIC); got != "1" {
		t.Fatalf("symlink-capable ext filesystem = %q, want 1", got)
	}
}

func TestLinuxLP64ConfstrEnvironment(t *testing.T) {
	if !linuxLP64Build() {
		t.Skip("not an LP64 target")
	}
	for _, name := range []string{
		"POSIX_V7_LP64_OFF64_CFLAGS", "POSIX_V7_LP64_OFF64_LDFLAGS", "POSIX_V7_LP64_OFF64_LIBS",
	} {
		if got, ok := platformConfstrValue(name); !ok || got != "" {
			t.Errorf("%s = (%q, %v), want (empty, true)", name, got, ok)
		}
	}
	got, ok := platformConfstrValue("POSIX_V7_WIDTH_RESTRICTED_ENVS")
	if !ok || got != "POSIX_V7_LP64_OFF64" || !platformSpecification(got) {
		t.Fatalf("width-restricted environments = (%q, %v), want a usable LP64 specification", got, ok)
	}
}

func TestLinuxV7EnvironmentCanPrefixEnv(t *testing.T) {
	if got, ok := platformConfstrValue("V7_ENV"); !ok || got != "" {
		t.Fatalf("V7_ENV = (%q, %v), want a defined empty environment prefix", got, ok)
	}
	var out, errb bytes.Buffer
	rc := &tool.RunContext{Stdio: tool.Stdio{Out: &out, Err: &errb}}
	if code := run(rc, []string{"V7_ENV"}); code != 0 || out.String() != "\n" || errb.String() != "" {
		t.Fatalf("getconf V7_ENV = (%q, %q, %d), want a defined empty line", out.String(), errb.String(), code)
	}
	args := append([]string{"-i"}, strings.Fields(out.String())...)
	args = append(args, "PATH=/bin:/usr/bin", "VAR1=visible", "sh", "-c", `test "$VAR1" = visible`)
	if output, err := exec.Command("env", args...).CombinedOutput(); err != nil {
		t.Fatalf("env -i $(getconf V7_ENV) PATH=... VAR1=...: %v: %s", err, output)
	}
}

func TestLinuxPOSIXStopsOptionParsingAtFirstOperand(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"-v", "--"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		var out, errb bytes.Buffer
		rc := &tool.RunContext{
			Dir: dir, Env: []string{"POSIXLY_CORRECT="},
			Stdio: tool.Stdio{Out: &out, Err: &errb},
		}
		code := run(rc, []string{"PATH_MAX", name})
		if code != 0 || strings.TrimSpace(out.String()) != "4096" || errb.String() != "" {
			t.Errorf("getconf PATH_MAX %s = (%q, %q, %d)", name, out.String(), errb.String(), code)
		}
	}
}

func TestLinuxDerivedPathValuesMatchHostGetconf(t *testing.T) {
	system, err := exec.LookPath("getconf")
	if err != nil {
		t.Skip("no independent host getconf oracle")
	}
	dir := t.TempDir()
	names := []string{
		"MAX_CANON", "MAX_INPUT", "NAME_MAX", "PATH_MAX", "PIPE_BUF",
		"_POSIX_CHOWN_RESTRICTED", "_POSIX_NO_TRUNC", "_POSIX_VDISABLE",
		"POSIX2_SYMLINKS", "POSIX_ALLOC_SIZE_MIN", "POSIX_REC_MIN_XFER_SIZE",
		"POSIX_REC_XFER_ALIGN",
	}
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		t.Fatalf("statfs temporary directory: %v", err)
	}
	if _, ok := linuxFileSizeBits(int64(st.Type)); ok {
		names = append(names, "FILESIZEBITS")
	}
	for _, name := range names {
		wantBytes, err := exec.Command(system, name, dir).Output()
		if err != nil {
			t.Fatalf("host getconf %s: %v", name, err)
		}
		want := strings.TrimSpace(string(wantBytes))
		got, stderr, code := runCmd(t, name, dir)
		if code != 0 || stderr != "" || got != want {
			t.Errorf("%s = (%q, %q, %d), host getconf %q", name, got, stderr, code, want)
		}
	}
}

// POSIX GA67 supplies a valid relative pathname near PATH_MAX. When the
// invocation directory is also absolute, concatenating the two creates an
// invalid overlong pathname even though the kernel can resolve the original
// relative operand from the process cwd. Exercise that exact process-cwd
// contract for every pathname variable queried by the assertion.
func TestLinuxPathValuesAcceptNearPathMaxRelativeOperand(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}

	const componentSize = 40
	target := unix.PathMax - 2 // leave room for the terminating NUL
	var parts []string
	relLen := 0
	addDir := func(name string) {
		t.Helper()
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatalf("mkdir component: %v", err)
		}
		if err := os.Chdir(name); err != nil {
			t.Fatalf("chdir component: %v", err)
		}
		if len(parts) > 0 {
			relLen++
		}
		parts = append(parts, name)
		relLen += len(name)
	}
	component := strings.Repeat("x", componentSize)
	for relLen+len(component)+1 <= target {
		addDir(component)
	}
	if remaining := target - relLen; remaining > 1 {
		addDir(strings.Repeat("x", remaining-1))
	}
	relative := strings.Join(parts, string(filepath.Separator))
	if len(relative)+1 > unix.PathMax {
		t.Fatalf("setup: relative operand length %d exceeds PATH_MAX %d", len(relative), unix.PathMax)
	}
	if len(filepath.Join(base, relative))+1 <= unix.PathMax {
		t.Fatal("setup: materialized absolute pathname does not exceed PATH_MAX")
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		"LINK_MAX", "NAME_MAX", "PATH_MAX", "PIPE_BUF",
		"_POSIX_CHOWN_RESTRICTED", "_POSIX_NO_TRUNC", "FILESIZEBITS",
		"SYMLINK_MAX", "POSIX2_SYMLINKS", "_POSIX_TIMESTAMP_RESOLUTION",
	} {
		var out, errb bytes.Buffer
		rc := &tool.RunContext{
			Dir: base, DirIsProcessCwd: true,
			Stdio: tool.Stdio{Out: &out, Err: &errb},
		}
		if code := run(rc, []string{name, relative}); code != 0 || out.Len() == 0 || errb.Len() != 0 {
			t.Errorf("%s on %d-byte relative path = (stdout %q, stderr %q, exit %d)",
				name, len(relative), out.String(), errb.String(), code)
		}
		if name == "_POSIX_TIMESTAMP_RESOLUTION" {
			short, stderr, code := runCmd(t, name, base)
			if code != 0 || stderr != "" || strings.TrimSpace(out.String()) != short {
				t.Errorf("%s differs between near-limit relative path %q and short path %q",
					name, strings.TrimSpace(out.String()), short)
			}
		}
	}
}

func TestLinuxFileSizeBitsMapping(t *testing.T) {
	tests := []struct {
		name   string
		fsType int64
		want   string
		ok     bool
	}{
		{name: "ext family", fsType: unix.EXT4_SUPER_MAGIC, want: "64", ok: true},
		{name: "unknown filesystem is not inferred", fsType: 0x12345678},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := linuxFileSizeBits(tt.fsType)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("linuxFileSizeBits(%#x) = (%q, %v), want (%q, %v)", tt.fsType, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestLinuxTimestampResolutionIsExactOrUndefined(t *testing.T) {
	dir := t.TempDir()
	want := undefined
	if linuxNanosecondFilesystem(dir) {
		want = "1"
	}
	got, stderr, code := runCmd(t, "_POSIX_TIMESTAMP_RESOLUTION", dir)
	if code != 0 || stderr != "" || got != want {
		t.Fatalf("timestamp resolution = (%q, %q, %d), want %q", got, stderr, code, want)
	}
}

func TestLinuxProgrammingEnvironmentMatchesUbuntuOracle(t *testing.T) {
	if !linuxLP64Build() {
		t.Skip("this Linux target does not claim an LP64/OFF64 C environment")
	}
	system, err := exec.LookPath("getconf")
	if err != nil {
		t.Skip("no independent host getconf oracle")
	}
	for _, version := range []string{"V6", "V7"} {
		specification := "POSIX_" + version + "_LP64_OFF64"
		query := "_" + specification
		wantBytes, err := exec.Command(system, query).Output()
		if err != nil {
			t.Fatalf("host getconf %s: %v", query, err)
		}
		if want := strings.TrimSpace(string(wantBytes)); want != "1" {
			t.Fatalf("host %s=%q, certification image does not advertise expected environment", query, want)
		}
		if got, stderr, code := runCmd(t, query); code != 0 || stderr != "" || got != "1" {
			t.Errorf("%s = (%q, %q, %d), want (1, empty, 0)", query, got, stderr, code)
		}
		plain, plainErr, plainCode := runCmd(t, "ARG_MAX")
		got, stderr, code := runCmd(t, "-v", specification, "ARG_MAX")
		if code != plainCode || stderr != plainErr || got != plain {
			t.Errorf("-v %s ARG_MAX = (%q, %q, %d), default (%q, %q, %d)", specification, got, stderr, code, plain, plainErr, plainCode)
		}
		dir := t.TempDir()
		plain, plainErr, plainCode = runCmd(t, "NAME_MAX", dir)
		got, stderr, code = runCmd(t, "-v", specification, "NAME_MAX", dir)
		if code != plainCode || stderr != plainErr || got != plain {
			t.Errorf("-v %s NAME_MAX = (%q, %q, %d), default (%q, %q, %d)", specification, got, stderr, code, plain, plainErr, plainCode)
		}
	}
}

func TestLinuxDoesNotClaimOtherProgrammingEnvironments(t *testing.T) {
	for _, shape := range []string{"ILP32_OFF32", "ILP32_OFFBIG", "LPBIG_OFFBIG"} {
		for _, version := range []string{"V6", "V7"} {
			specification := "POSIX_" + version + "_" + shape
			if got, stderr, code := runCmd(t, "_"+specification); code != 0 || stderr != "" || got != undefined {
				t.Errorf("_%s = (%q, %q, %d), want undefined", specification, got, stderr, code)
			}
			if out, stderr, code := runCmd(t, "-v", specification, "ARG_MAX"); code == 0 || out != "" || !strings.Contains(stderr, "unsupported specification") {
				t.Errorf("-v %s = (%q, %q, %d), want rejection", specification, out, stderr, code)
			}
		}
	}
}

// TestLinuxPathReportsStandardUtilityPath pins the `command -p` product
// contract: getconf PATH is the queryable form of the standard-utility search
// path, so it must report the stable path the product guarantees rather than
// undefined. The host-oracle tests deliberately exclude PATH — glibc's
// confstr(_CS_PATH) "/bin:/usr/bin" is a libc policy, not this guarantee.
func TestLinuxPathReportsStandardUtilityPath(t *testing.T) {
	got, stderr, code := runCmd(t, "PATH")
	if code != 0 || stderr != "" || got != standardUtilsPath {
		t.Fatalf("PATH = (%q, stderr %q, exit %d), want %q", got, stderr, code, standardUtilsPath)
	}
}

// TestLinuxAllIncludesStandardUtilityPath keeps the -a extension honest: it
// must list PATH exactly once, with the same value the single-variable query
// reports.
func TestLinuxAllIncludesStandardUtilityPath(t *testing.T) {
	out, stderr, code := runCmd(t, "-a")
	if code != 0 || stderr != "" {
		t.Fatalf("-a = (exit %d, stderr %q)", code, stderr)
	}
	found := 0
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || fields[0] != "PATH" {
			continue
		}
		found++
		if fields[1] != standardUtilsPath {
			t.Errorf("-a PATH = %q, want %q", fields[1], standardUtilsPath)
		}
	}
	if found != 1 {
		t.Errorf("-a listed PATH %d times, want exactly 1", found)
	}
}
