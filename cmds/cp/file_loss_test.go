package cpcmd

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

// TestCpNeverRemovesTheFileItsSourceReaches covers todo 55f7ccc649cc: the source is a link to the destination.
func TestCpNeverRemovesTheFileItsSourceReaches(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "physical", setup: "a=A l->a", args: "-P l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "physical force", setup: "a=A l->a", args: "-Pf l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "recursive", setup: "a=A l->a", args: "-R l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "chain", setup: "a=A m->a l->m", args: "-a l a", want: "a=A l->m m->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "into directory", setup: "d/a=A a->d/a", args: "-P a d", want: "a->d/a d/a=A", diag: "'a' and 'd/a' are the same file", code: 1},
	})
}

// TestCpRefusesJustCreatedDestination covers two sources with one destination name.
func TestCpRefusesJustCreatedDestination(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "p/a=P q/a=Q d/", args: "p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "existing destination", setup: "p/a=P q/a=Q d/a=O", args: "p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "force", setup: "p/a=P q/a=Q d/", args: "-f p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "recursive", setup: "p/a=P q/a=Q d/", args: "-R p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "remove destination", setup: "p/a=P q/a=Q d/", args: "--remove-destination p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "simple backup", setup: "p/a=P q/a=Q d/", args: "-b p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "symlinks", setup: "p/a->one q/a->two d/", args: "-P p/a q/a d", want: "d/a->one p/a->one q/a->two", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "through symlink", setup: "p/a->../v q/a=Q v=V d/", args: "-P p/a q/a d", want: "d/a->../v p/a->../v q/a=Q v=V", diag: "will not copy 'q/a' through just-created symlink 'd/a'", code: 1},
		{name: "later sources go on", setup: "p/a=P q/a=Q q/b=B d/", args: "p/a q/a q/b d", want: "d/a=P d/b=B p/a=P q/a=Q q/b=B", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
	})
}

// TestCpStillReplaces guards replacements that lose nothing.
func TestCpStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "ordinary", setup: "a=A b=B", args: "a b", want: "a=A b=A", diag: "", code: 0},
		{name: "same source twice", setup: "p/a=P d/", args: "p/a p/a d", want: "d/a=P p/a=P", diag: "", code: 0},
		{name: "two links to one file", setup: "a=A l->a m->a", args: "-P l m", want: "a=A l->a m->a", diag: "", code: 0},
		{name: "no clobber link", setup: "a=A l->a", args: "-nP l a", want: "a=A l->a", diag: "", code: 0},
		{name: "no clobber", setup: "p/a=P q/a=Q d/", args: "-n p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "", code: 0},
		{name: "merged directories", setup: "p/x/f=P q/x/f=Q q/x/k=K d/", args: "-R p/x q/x d", want: "d/x/f=Q d/x/k=K p/x/f=P q/x/f=Q q/x/k=K", diag: "", code: 0},
		{name: "overlay", setup: "p/f=P q/f=Q d/", args: "-R p/. q/. d", want: "d/f=Q p/f=P q/f=Q", diag: "", code: 0},
	})
}

// TestCpBackupNeverReplacesSource covers todo 23a851449334: the backup name is the source.
func TestCpBackupNeverReplacesSource(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "a=A a~=B", args: "-b a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "suffix", setup: "a=A a.o=B", args: "-b -S .o a.o a", want: "a=A a.o=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "through a link", setup: "a=A a~=B l->a~", args: "-b l a", want: "a=A a~=B l->a~", diag: "backing up 'a' might destroy source", code: 1},
		{name: "symlink source", setup: "a=A x=X a~->x", args: "-Pb a~ a", want: "a=A a~->x x=X", diag: "backing up 'a' might destroy source", code: 1},
	})
}

// TestCpBackupStillReplaces guards backups that leave the source alone.
func TestCpBackupStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "other backup", setup: "a=A b=B a~=C", args: "-b b a", want: "a=B a~=A b=B", diag: "", code: 0},
		{name: "hard link to backup", setup: "a=A a~=B h=@a~", args: "-b h a", want: "a=B a~=A h=B", diag: "", code: 0},
	})
}
