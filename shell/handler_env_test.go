package shell

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/qiangli/bash/expand"
	"github.com/qiangli/bash/interp"
	"github.com/qiangli/bash/syntax"

	_ "github.com/qiangli/coreutils/cmds/env"
	_ "github.com/qiangli/coreutils/cmds/nice"
	_ "github.com/qiangli/coreutils/cmds/nohup"
	_ "github.com/qiangli/coreutils/cmds/timeout"
	_ "github.com/qiangli/coreutils/cmds/xargs"
	"github.com/qiangli/coreutils/tool"
)

func init() {
	tool.Register(&tool.Tool{
		Name: "envprobe", Synopsis: "test environment", Usage: "envprobe NAME",
		Run: func(rc *tool.RunContext, args []string) int {
			for _, kv := range rc.Env {
				if strings.HasPrefix(kv, args[0]+"=") {
					rc.Out.Write([]byte(kv + "\n"))
				}
			}
			return 0
		},
	})
}

func runEnvScript(t *testing.T, script string, environ ...string) string {
	t.Helper()
	file, err := syntax.NewParser().Parse(strings.NewReader(script), "")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	r, err := interp.New(interp.StdIO(strings.NewReader("x\n"), &out, &out),
		interp.Env(expand.ListEnviron(environ...)), interp.ExecHandlers(Handler()))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), file); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return strings.TrimSpace(out.String())
}

// A program started through a tool sees the variables a direct call sees:
// the exported ones, and nothing the script removed or kept to itself.
func TestToolsPassOnlyExportedVariables(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	const child = ` /bin/sh -c 'echo ${V-gone}'`
	tools := map[string]string{
		"direct": "", "timeout": "timeout 20", "nice": "nice", "env": "env", "xargs": "xargs -I{}", "nohup": "nohup",
	}
	for _, tc := range []struct{ name, script, want string }{
		{"unset in a subshell", "export V=1; ( unset V; CMD )", "gone"},
		{"unset in a nested subshell", "export V=1; ( unset V; ( CMD ) )", "gone"},
		{"unset in the background", "export V=1; ( unset V; CMD ) & wait", "gone"},
		{"never exported", "V=1; CMD", "gone"},
		{"local", "f() { local V=1; CMD; }; f", "gone"},
		{"exported", "export V=1; CMD", "1"},
		{"re-exported after unset", "export V=1; ( unset V; export V=3; CMD )", "3"},
		{"for one command", "V=5 CMD", "5"},
		{"for one command after unset", "export V=1; ( unset V; V=5 CMD )", "5"},
	} {
		for name, prefix := range tools {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				command := prefix + child
				if name == "xargs" {
					command += " <<<x" // a background job has no input of its own
				}
				script := strings.ReplaceAll(tc.script, "CMD", command)
				if got := runEnvScript(t, script, "PATH="+os.Getenv("PATH")); got != tc.want {
					t.Errorf("%s\ngot %q, want %q", script, got, tc.want)
				}
			})
		}
	}
	// A PATH the shell keeps to itself: the tools use the default path, as
	// execvp does.
	for name, prefix := range tools {
		if name == "direct" || name == "nohup" {
			continue // the shell runs these itself, with its own PATH
		}
		command := "PATH=/nonexistent; " + prefix + " ls -d /"
		if name == "xargs" {
			command += " <<<x"
		}
		if got := runEnvScript(t, command); got != "/" {
			t.Errorf("%s: %s", command, got)
		}
	}
	// No older value may stay in the list either.
	for _, script := range []string{
		"export V=1; ( export -n V; envprobe V )",
		"export V=1; ( unset V; V=2; envprobe V )",
	} {
		if got := runEnvScript(t, script); got != "" {
			t.Errorf("%s: a tool still sees %q", script, got)
		}
	}
}

// A tool run twice in one shell gets the same environment list, in the order
// of the names and with `_` last, as a program does.
func TestToolEnvironmentOrder(t *testing.T) {
	want := "A1=1\nM=1\nN1=1\nN2=2\nN3=3\nN4=4\nN5=5\nZ9=2\na.b=1\n_=env"
	for _, inherited := range []string{"X=", "_=/inherited"} {
		out := runEnvScript(t, "unset X; export N5=5 N1=1 N3=3 N2=2 N4=4 Z9=2\n"+
			strings.Repeat("env; echo =END\n", 20), "A1=1", "M=1", "Z9=1", "a.b=1", inherited)
		for i, run := range strings.Split(strings.TrimSuffix(out, "\n=END"), "\n=END\n") {
			var got []string
			for _, line := range strings.Split(run, "\n") {
				if name, _, _ := strings.Cut(line, "="); strings.Contains("|A1|M|N1|N2|N3|N4|N5|Z9|a.b|X|_|", "|"+name+"|") {
					got = append(got, line)
				}
			}
			if s := strings.Join(got, "\n"); s != want {
				t.Fatalf("inherited %q, run %d got\n%s\nwant\n%s", inherited, i+1, s, want)
			}
		}
	}
}
