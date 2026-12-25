package mvcmd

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

// TestMvNeverReplacesTheFileItsSourceReaches covers todo 55f7ccc649cc: the source is a link to the destination.
func TestMvNeverReplacesTheFileItsSourceReaches(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "a=A l->a", args: "l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "force", setup: "a=A l->a", args: "-f l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "chain", setup: "a=A m->a l->m", args: "l a", want: "a=A l->m m->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "into directory", setup: "d/a=A a->d/a", args: "a d", want: "a->d/a d/a=A", diag: "'a' and 'd/a' are the same file", code: 1},
		{name: "backup none", setup: "a=A l->a", args: "--backup=none l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
	})
}

// TestMvRefusesJustCreatedDestination covers two sources with one destination name.
func TestMvRefusesJustCreatedDestination(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "p/a=P q/a=Q d/", args: "p/a q/a d", want: "d/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "force", setup: "p/a=P q/a=Q d/", args: "-f p/a q/a d", want: "d/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "existing destination", setup: "p/a=P q/a=Q d/a=O", args: "p/a q/a d", want: "d/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "target directory", setup: "p/a=P q/a=Q d/", args: "-t d p/a q/a", want: "d/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "simple backup", setup: "p/a=P q/a=Q d/", args: "-b p/a q/a d", want: "d/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "symlinks", setup: "p/a->one q/a->two d/", args: "p/a q/a d", want: "d/a->one q/a->two", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "later sources go on", setup: "p/a=P q/a=Q q/b=B d/", args: "p/a q/a q/b d", want: "d/a=P d/b=B q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
	})
}

// TestMvStillReplaces guards replacements that lose nothing.
func TestMvStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "ordinary", setup: "a=A b=B", args: "a b", want: "b=A", diag: "", code: 0},
		{name: "target onto its link", setup: "a=A l->a", args: "a l", want: "l=A", diag: "", code: 0},
		{name: "two links to one file", setup: "a=A l->a m->a", args: "l m", want: "a=A m->a", diag: "", code: 0},
		{name: "link onto other hard link", setup: "a=A h=@a l->a", args: "l h", want: "a=A h->a", diag: "", code: 0},
		{name: "link with backup", setup: "a=A l->a", args: "-b l a", want: "a->a a~=A", diag: "", code: 0},
		{name: "no clobber", setup: "a=A l->a", args: "-n l a", want: "a=A l->a", diag: "", code: 0},
		{name: "numbered backup", setup: "p/a=P q/a=Q d/", args: "--backup=numbered p/a q/a d", want: "d/a=Q d/a.~1~=P", diag: "", code: 0},
		{name: "empty directories", setup: "p/a/ q/a/f=F d/", args: "p/a q/a d", want: "d/a/f=F", diag: "", code: 0},
	})
}

// The cross-device path removes the destination itself, so the checks must
// stand in front of it as well.
func TestMvEXDEVKeepsFiles(t *testing.T) {
	for _, tc := range []struct{ name, diag string }{
		{"link", "are the same file"}, {"just created", "will not overwrite just-created"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			args, want := []string{"l", "a"}, "a=A l->a"
			if tc.name == "link" {
				write(t, filepath.Join(dir, "a"), "A")
				if err := os.Symlink("a", filepath.Join(dir, "l")); err != nil {
					t.Skip(err)
				}
			} else {
				write(t, filepath.Join(dir, "p", "a"), "P")
				write(t, filepath.Join(dir, "q", "a"), "Q")
				write(t, filepath.Join(dir, "d", "x"), "X")
				args, want = []string{"p/a", "q/a", "d"}, "d/a=P d/x=X q/a=Q"
			}
			_, stderr, code := runToolInputDeps(t, dir, "", exdevDeps(), args...)
			if got := treeState(t, dir); code != 1 || !strings.Contains(stderr, tc.diag) || got != want {
				t.Fatalf("code=%d stderr=%q files=%s; want %s", code, stderr, got, want)
			}
		})
	}
}

// TestMvBackupNeverReplacesSource covers todo 23a851449334: the backup name is the source.
func TestMvBackupNeverReplacesSource(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "a=A a~=B", args: "-b a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "force", setup: "a=A a~=B", args: "-f --backup=simple a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "suffix", setup: "a=A a.o=B", args: "-b -S .o a.o a", want: "a=A a.o=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "source is a symlink", setup: "a=A x=X a~->x", args: "-b a~ a", want: "a=A a~->x x=X", diag: "backing up 'a' might destroy source", code: 1},
		{name: "dangling symlink", setup: "a=A a~->no", args: "-b a~ a", want: "a=A a~->no", diag: "backing up 'a' might destroy source", code: 1},
	})
}

// TestMvBackupStillReplaces guards backups that leave the source alone.
func TestMvBackupStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "other backup", setup: "a=A b=B a~=C", args: "-b b a", want: "a=B a~=A", diag: "", code: 0},
		{name: "numbered", setup: "a=A a~=B", args: "--backup=numbered a~ a", want: "a=B a.~1~=A", diag: "", code: 0},
		{name: "hard link to backup", setup: "a=A a~=B h=@a~", args: "-b h a", want: "a=B a~=A", diag: "", code: 0},
	})
}
