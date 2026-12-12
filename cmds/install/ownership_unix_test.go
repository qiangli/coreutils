//go:build unix

package installcmd

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

func TestInstallOwnership(t *testing.T) {
	uid, gid := os.Geteuid(), os.Getegid()
	owner, _ := user.LookupId(strconv.Itoa(uid))
	group, _ := user.LookupGroupId(strconv.Itoa(gid))
	type ownershipCase struct {
		flag, value string
		uid, gid    int
	}
	tests := []ownershipCase{
		{"-o", strconv.Itoa(uid), uid, gid},
		{"-g", strconv.Itoa(gid), uid, gid},
	}
	if owner != nil {
		tests = append(tests, ownershipCase{"--owner", owner.Username, uid, gid})
	}
	if group != nil {
		tests = append(tests, ownershipCase{"--group", group.Name, uid, gid})
	}
	if uid == 0 {
		// Root can set IDs other than its own, including IDs with no database entry.
		tests = append(tests,
			ownershipCase{"-o", "12345", 12345, gid},
			ownershipCase{"-g", "12345", uid, 12345},
		)
	}
	for _, tt := range tests {
		t.Run(tt.flag, func(t *testing.T) {
			dir := t.TempDir()
			write(t, filepath.Join(dir, "src"), "content")
			if _, stderr, code := runTool(t, dir, tt.flag, tt.value, "src", "dst"); code != 0 || stderr != "" {
				t.Fatalf("file: status=%d stderr=%q", code, stderr)
			}
			checkOwnership(t, filepath.Join(dir, "dst"), tt.uid, tt.gid)
			if _, stderr, code := runTool(t, dir, "-d", tt.flag, tt.value, "parent/leaf"); code != 0 || stderr != "" {
				t.Fatalf("directory: status=%d stderr=%q", code, stderr)
			}
			checkOwnership(t, filepath.Join(dir, "parent", "leaf"), tt.uid, tt.gid)
			checkOwnership(t, filepath.Join(dir, "parent"), uid, gid)
		})
	}
}

func TestInstallOwnershipInvalid(t *testing.T) {
	dir := t.TempDir()
	for _, tt := range []struct{ flag, id, kind string }{
		{"--owner", "", "user"},
		{"--owner", "4294967296", "user"},
		{"--group", "nonexistent-install-group", "group"},
	} {
		_, stderr, code := runTool(t, dir, "-d", tt.flag+"="+tt.id, "dst")
		want := "install: invalid " + tt.kind + " '" + tt.id + "'\n"
		if code != 1 || stderr != want {
			t.Errorf("%s: status=%d stderr=%q, want status 1 and %q", tt.flag, code, stderr, want)
		}
		if _, err := os.Stat(filepath.Join(dir, "dst")); !os.IsNotExist(err) {
			t.Fatalf("invalid ID should leave destination absent: %v", err)
		}
	}
}

func TestInstallOwnershipPermissionDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an unprivileged caller")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "src"), "content")
	write(t, filepath.Join(dir, "dst"), "content")
	if err := os.Chmod(filepath.Join(dir, "dst"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-C", "-o", "0", "src", "dst"}, "cannot change ownership of 'dst'"},
		{[]string{"-d", "-o", "0", "leaf"}, "cannot change owner and permissions of 'leaf'"},
	} {
		_, stderr, code := runTool(t, dir, tt.args...)
		want := "install: " + tt.want + ": Operation not permitted\n"
		if code != 1 || stderr != want {
			t.Errorf("%v: status=%d stderr=%q, want status 1 and %q", tt.args, code, stderr, want)
		}
	}
}

func checkOwnership(t *testing.T, path string, uid, gid int) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Uid != uint32(uid) || st.Gid != uint32(gid) {
		t.Errorf("%s: owner %d:%d, want %d:%d", filepath.Base(path), st.Uid, st.Gid, uid, gid)
	}
}
