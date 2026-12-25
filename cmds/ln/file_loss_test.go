package lncmd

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

// TestLnNeverRemovesTheFileItsSourceReaches covers todo 55f7ccc649cc: the source is a link to the destination.
func TestLnNeverRemovesTheFileItsSourceReaches(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "force", setup: "a=A l->a", args: "-f l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "physical", setup: "a=A l->a", args: "-fP l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "logical", setup: "a=A l->a", args: "-fL l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "symbolic", setup: "a=A l->a", args: "-sf l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "chain", setup: "a=A m->a l->m", args: "-f l a", want: "a=A l->m m->a", diag: "'l' and 'a' are the same file", code: 1},
		{name: "into directory", setup: "d/a=A a->d/a", args: "-f a d", want: "a->d/a d/a=A", diag: "'a' and 'd/a' are the same file", code: 1},
		{name: "backup none", setup: "a=A l->a", args: "-f --backup=none l a", want: "a=A l->a", diag: "'l' and 'a' are the same file", code: 1},
	})
}

// TestLnRefusesJustCreatedDestination covers two sources with one destination name.
func TestLnRefusesJustCreatedDestination(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "force", setup: "p/a=P q/a=Q d/", args: "-f p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "existing destination", setup: "p/a=P q/a=Q d/a=O", args: "-f p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "simple backup", setup: "p/a=P q/a=Q d/", args: "-fb p/a q/a d", want: "d/a=P p/a=P q/a=Q", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
		{name: "later sources go on", setup: "p/a=P q/a=Q q/b=B d/", args: "-f p/a q/a q/b d", want: "d/a=P d/b=B p/a=P q/a=Q q/b=B", diag: "will not overwrite just-created 'd/a' with 'q/a'", code: 1},
	})
}

// TestLnStillReplaces guards replacements that lose nothing.
func TestLnStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "ordinary", setup: "a=A b=B", args: "-f a b", want: "a=A b=A", diag: "", code: 0},
		{name: "symbolic over symlink", setup: "a=A b=B l->a", args: "-sf b l", want: "a=A b=B l->b", diag: "", code: 0},
		{name: "target onto its link", setup: "a=A l->a", args: "-f a l", want: "a=A l=A", diag: "", code: 0},
		{name: "link onto other hard link", setup: "a=A h=@a l->a", args: "-fL l h", want: "a=A h=A l->a", diag: "", code: 0},
		{name: "numbered backup", setup: "p/a=P q/a=Q d/", args: "-f --backup=numbered p/a q/a d", want: "d/a=Q d/a.~1~=P p/a=P q/a=Q", diag: "", code: 0},
		{name: "symbolic same name", setup: "p/a=P q/a=Q d/", args: "-sf p/a q/a d", want: "d/a->q/a p/a=P q/a=Q", diag: "", code: 0},
		{name: "hard-linked older destinations", setup: "p/a=P q/b=Q d/b=@p/a", args: "-f p/a q/b d", want: "d/a=P d/b=Q p/a=P q/b=Q", diag: "", code: 0},
	})
}

// TestLnBackupNeverReplacesSource covers todo 23a851449334: the backup name is the source.
func TestLnBackupNeverReplacesSource(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "plain", setup: "a=A a~=B", args: "-fb a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "symbolic", setup: "a=A a~=B", args: "-sfb a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "without force", setup: "a=A a~=B", args: "-b a~ a", want: "a=A a~=B", diag: "backing up 'a' might destroy source", code: 1},
		{name: "suffix", setup: "a=A a.o=B", args: "-fb -S .o a.o a", want: "a=A a.o=B", diag: "backing up 'a' might destroy source", code: 1},
	})
}

// TestLnBackupStillReplaces guards backups that leave the source alone.
func TestLnBackupStillReplaces(t *testing.T) {
	runLossCases(t, []lossCase{
		{name: "other backup", setup: "a=A b=B a~=C", args: "-fb b a", want: "a=B a~=A b=B", diag: "", code: 0},
		{name: "numbered", setup: "a=A a~=B", args: "-f --backup=numbered a~ a", want: "a=B a.~1~=A a~=B", diag: "", code: 0},
	})
}
