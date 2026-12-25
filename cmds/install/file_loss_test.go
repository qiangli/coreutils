package installcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// lossCase sets up files ("name=content") and links ("name->target"), runs the
// tool once, and compares the exit status, the diagnostic and every file left.
type lossCase struct {
	name, setup, args, want, diag string
	code                          int
}

func runLossCases(t *testing.T, cases []lossCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, item := range strings.Fields(tc.setup) {
				name, target, isLink := strings.Cut(item, "->")
				content := ""
				if !isLink {
					name, content, _ = strings.Cut(item, "=")
				}
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				var err error
				switch {
				case isLink:
					if err = os.Symlink(target, path); err != nil {
						t.Skipf("symbolic links unavailable: %v", err)
					}
				case strings.HasSuffix(name, "/"):
					err = os.MkdirAll(path, 0o755)
				case strings.HasPrefix(content, "@"):
					err = os.Link(filepath.Join(dir, content[1:]), path)
				default:
					err = os.WriteFile(path, []byte(content), 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			_, stderr, code := runTool(t, dir, strings.Fields(tc.args)...)
			if code != tc.code || !strings.Contains(stderr, tc.diag) || (tc.diag == "" && stderr != "") {
				t.Errorf("code=%d stderr=%q; want code %d and %q", code, stderr, tc.code, tc.diag)
			}
			if got := treeState(t, dir); got != tc.want {
				t.Errorf("files after:\n got %s\nwant %s", got, tc.want)
			}
		})
	}
}

func treeState(t *testing.T, dir string) string {
	t.Helper()
	var state []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		rel = filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			state = append(state, rel+"->"+filepath.ToSlash(target))
			return err
		}
		data, err := os.ReadFile(path)
		state = append(state, rel+"="+string(data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(state, " ")
}

// TestInstallRefusesJustCreatedDestination covers two sources with one destination name (todo 55f7ccc649cc).
func TestInstallRefusesJustCreatedDestination(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "p/a=P q/a=Q d/", args: "p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "target directory", setup: "p/a=P q/a=Q d/", args: "-t d p/a q/a", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "existing destination", setup: "p/a=P q/a=Q d/a=O", args: "p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "backup", setup: "p/a=P q/a=Q d/", args: "-b p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "later sources go on", setup: "p/a=P q/a=Q q/b=B d/", args: "p/a q/a q/b d", want: "d/a=P d/b=B p/a=P q/a=Q q/b=B", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
	})
}

// TestInstallStillReplaces guards replacements that lose nothing.
func TestInstallStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "ordinary", setup: "a=A b=B", args: "a b", want: "a=A b=A", diag: "", code: 0},
		{name: "same source twice", setup: "p/a=P d/", args: "p/a p/a d", want: "d/a=P p/a=P", diag: "", code: 0},
	})
}

// TestInstallBackupNeverReplacesSource covers todo 23a851449334: the backup name is the source.
func TestInstallBackupNeverReplacesSource(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "a=A a~=B", args: "-b a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "suffix", setup: "a=A a.o=B", args: "-b -S .o a.o a", want: "a=A a.o=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "through a link", setup: "a=A a~=B l->a~", args: "-b l a", want: "a=A a~=B l->a~", diag: "backing up 'a' might destroy source", code: 1},
	})
}

// TestInstallBackupStillReplaces guards backups that leave the source alone.
func TestInstallBackupStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "other backup", setup: "a=A b=B a~=C", args: "-b b a", want: "a=B a~=A b=B", diag: "", code: 0},
	})
}
