// Package shell adapts the coreutils tool registry to mvdan.cc/sh/v3 so
// any embedding shell exposes the whole pure-Go userland as in-process
// commands. The adapter is an interp.ExecHandler middleware: argv[0] that
// names a registered tool runs via tool.Run (no process spawned, no PATH
// lookup); anything else falls through to the next handler.
//
// Precedence is pure-Go first — uniformity across Linux/macOS/Windows is
// the product. A host that wants the opposite (defer to system binaries,
// e.g. a strict GNU-bash drop-in) simply does not wire this middleware.
//
// This package imports sh; sh never imports coreutils. The core `tool`
// package stays sh-free — only this adapter and its consumers pull sh.
package shell

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/qiangli/bash/expand"
	"github.com/qiangli/bash/interp"
	"github.com/qiangli/bash/pathconv"

	"github.com/qiangli/coreutils/tool"
)

// Handler returns an interp.ExecHandler middleware that intercepts every
// registered tool. Wire it via interp.ExecHandlers(shell.Handler()) — or,
// for a persistent runner, append it to the middleware chain before the
// default exec handler.
func Handler() func(interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	return HandlerFunc(nil)
}

// HandlerFunc is like Handler but takes an optional predicate deciding
// whether argv[0] should be served from the registry. A nil predicate
// intercepts every registered tool. Use a predicate to carve out names a
// host wants to keep routing to PATH (e.g. allow only the agentic `yc`
// verbs while leaving file/text tools to the system).
func HandlerFunc(intercept func(name string) bool) func(interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	return func(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
		return func(ctx context.Context, args []string) error {
			if len(args) == 0 {
				return next(ctx, args)
			}
			name := args[0]
			if intercept != nil && !intercept(name) {
				return next(ctx, args)
			}
			t := tool.Lookup(name)
			if t == nil {
				return next(ctx, args)
			}
			hc := interp.HandlerCtx(ctx)
			umask := hc.Umask()
			rc := &tool.RunContext{
				Ctx:             ctx,
				Dir:             hc.Dir,
				Env:             envSlice(hc.Env, name),
				FS:              tool.NewLocalFS(),
				Umask:           umask,
				UmaskSet:        true,
				SIGPIPEIgnored:  hc.SignalIgnored("PIPE"),
				DirIsProcessCwd: processCwdMatches(shellDirToOS(hc.Dir)),
				Stdio: tool.Stdio{
					In:  hc.Stdin,
					Out: hc.Stdout,
					Err: hc.Stderr,
				},
			}
			code := t.Run(rc, args[1:])
			if code != 0 {
				return interp.ExitStatus(uint8(code))
			}
			return nil
		}
	}
}

// shellDirToOS spells the interpreter's directory natively: on Windows
// hc.Dir is in the shell's spelling (/tmp/x, /c/Users/x) and os.Stat of
// that form fails, which silently reported "not the process cwd" for
// every in-process applet. Elsewhere it is the identity.
func shellDirToOS(dir string) string {
	if dir == "" {
		return dir
	}
	return pathconv.ToOS(dir, dir)
}

func processCwdMatches(dir string) bool {
	if dir == "" {
		return false
	}
	cwd, err := os.Getwd()
	if err != nil {
		return false
	}
	if filepath.Clean(dir) == filepath.Clean(cwd) {
		return true
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		return false
	}
	cwdInfo, err := os.Stat(cwd)
	return err == nil && os.SameFile(dirInfo, cwdInfo)
}

// internalEnv names the shell's private channels to a bashy it starts itself.
// The interpreter keeps them from every program, so a tool must not see them.
var internalEnv = map[string]bool{
	interp.BashyInheritedFdsEnv:     true,
	interp.BashyInheritedHandlesEnv: true,
	interp.BashyHardIgnoreEnv:       true,
	"BASHY_PARENT_PID":              true,
	"BASHY_CASED_ENV":               true,
}

// envSlice flattens the interpreter environment into the os.Environ() shape
// tool.RunContext expects ("KEY=VALUE"): what a program started in the tool's
// place would get, as execEnv in the interpreter builds it. Only exported
// variables are included, one entry for each name and sorted by name, then `_`
// with the command. Each reports outer scopes first, so a later entry that is
// unset or no longer exported takes the earlier one out; a local variable only
// hides it from the shell.
func envSlice(env expand.Environ, command string) []string {
	if env == nil {
		return nil
	}
	values := map[string]string{}
	env.Each(func(name string, vr expand.Variable) bool {
		if internalEnv[name] || name == "_" {
			return true
		}
		switch {
		case vr.IsSet() && vr.Exported &&
			(vr.Kind == expand.String || vr.Kind == expand.NameRef || vr.Kind == expand.Object):
			values[name] = vr.String()
		case !vr.Local:
			delete(values, name)
		}
		return true
	})
	out := make([]string, 0, len(values)+1)
	for _, name := range slices.Sorted(maps.Keys(values)) {
		out = append(out, name+"="+values[name])
	}
	return append(out, "_="+command)
}
