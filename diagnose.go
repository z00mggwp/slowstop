package main

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Proc is a process, as /proc shows it
type Proc struct {
	Pid, Parent int
	InnerPid    int // the number that it has inside of the container
	Name        string
	Args        []string
	Blocked     uint64
	Ignored     uint64
	Caught      uint64
}

type Verdict int

const (
	Stops Verdict = iota
	Depends
	Waits
)

func (v Verdict) String() string { return [...]string{"stops", "depends", "waits"}[v] }

// Finding says what a container does when Docker asks it to stop
type Finding struct {
	Verdict Verdict
	Why     string
	Advice  []string
}

var signals = map[string]int{
	"HUP": 1, "INT": 2, "QUIT": 3, "ILL": 4, "TRAP": 5, "ABRT": 6, "BUS": 7, "FPE": 8, "KILL": 9, "USR1": 10,
	"SEGV": 11, "USR2": 12, "PIPE": 13, "ALRM": 14, "TERM": 15, "STKFLT": 16, "CHLD": 17, "CONT": 18, "STOP": 19, "TSTP": 20,
	"TTIN": 21, "TTOU": 22, "URG": 23, "XCPU": 24, "XFSZ": 25, "VTALRM": 26, "PROF": 27, "WINCH": 28, "IO": 29, "PWR": 30, "SYS": 31,
}

// signalNumber understands "SIGTERM", "term", "15" and "SIGRTMIN+3"
func signalNumber(s string) (int, string, error) {
	if s == "" {
		s = "SIGTERM"
	}
	if n, err := strconv.Atoi(s); err == nil && n > 0 && n < 65 {
		for name, number := range signals {
			if number == n {
				return n, "SIG" + name, nil
			}
		}
		return n, "signal " + s, nil
	}
	name := strings.TrimPrefix(strings.ToUpper(s), "SIG")
	if n, ok := signals[name]; ok {
		return n, "SIG" + name, nil
	}
	if rest, ok := strings.CutPrefix(name, "RTMIN"); ok {
		plus := 0
		if rest != "" {
			var err error
			if plus, err = strconv.Atoi(rest); err != nil {
				return 0, "", fmt.Errorf("unknown signal %q", s)
			}
		}
		return 34 + plus, "SIG" + name, nil
	}
	return 0, "", fmt.Errorf("unknown signal %q", s)
}

func has(mask uint64, signal int) bool { return mask>>(signal-1)&1 == 1 }

// These do nothing by default, also when the process is not PID 1
func harmless(signal int) bool {
	return signal == signals["CHLD"] || signal == signals["CONT"] || signal == signals["URG"] || signal == signals["WINCH"]
}

func (p Proc) program() string {
	if len(p.Args) > 0 {
		// Login shells are "-bash", and some programs write a sentence there, like "nginx: master process"
		name := path.Base(strings.TrimPrefix(p.Args[0], "-"))
		if name != "" && name != "." && !strings.ContainsAny(name, " :") {
			return name
		}
	}
	return p.Name
}

func (p Proc) isShell() bool {
	switch p.program() {
	case "sh", "bash", "dash", "ash", "zsh", "ksh", "mksh":
		return true
	case "busybox":
		return len(p.Args) > 1 && (p.Args[1] == "sh" || p.Args[1] == "ash")
	}
	return false
}

// Small programs made to be PID 1: they pass the signal to their child
func (p Proc) isInit() bool {
	switch p.program() {
	case "docker-init", "tini", "tini-static", "dumb-init", "catatonit":
		return true
	}
	return false
}

func (p Proc) isNode() bool {
	n := p.program()
	return n == "node" || n == "nodejs" || n == "npm" || n == "npx" || n == "yarn" || n == "pnpm" ||
		strings.HasPrefix(p.Name, "npm ") || p.Name == "node" || p.Name == "node-MainThread"
}

func (p Proc) command() string {
	s := strings.Join(p.Args, " ")
	if s == "" {
		s = p.Name
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:57]) + "..."
	}
	return s
}

// script is the file or, with -c, the text that a shell runs
func (p Proc) script() (text string, inline bool) {
	args := p.Args
	if len(args) > 0 {
		args = args[1:]
	}
	if p.program() == "busybox" && len(args) > 0 {
		args = args[1:]
	}
	for i, a := range args {
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
		if !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "+") {
			return a, false
		}
	}
	return "", false
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+, -]+$`)

// Several commands, not only one with arguments
var several = regexp.MustCompile("[;&|\n`]|\\$\\(")

// diagnose says what happens when the main process of a container gets the signal
func diagnose(main Proc, all []Proc, stopSignal string, compose bool) (Finding, error) {
	signal, name, err := signalNumber(stopSignal)
	if err != nil {
		return Finding{}, err
	}
	useInit := "docker run --init"
	useSignal := func(s string) string {
		return "docker run --stop-signal " + s + ", or STOPSIGNAL " + s + " in the Dockerfile"
	}
	if compose {
		useInit = "compose.yaml: init: true"
		useSignal = func(s string) string { return "compose.yaml: stop_signal: " + s }
	}

	if signal == signals["KILL"] {
		return Finding{Verdict: Stops, Why: "it is killed at once, as its stop signal says"}, nil
	}
	if main.isInit() {
		for _, p := range all {
			if p.Parent == main.Pid {
				p.InnerPid = 0 // the kernel protects only PID 1
				return diagnose(p, all, stopSignal, compose)
			}
		}
		return Finding{Verdict: Stops, Why: main.program() + " stops"}, nil
	}

	first := main.InnerPid == 1
	child := newestChild(main, all)

	switch {
	case has(main.Ignored, signal):
		if main.isShell() {
			f := Finding{Verdict: Waits, Why: "a shell that waits for input ignores " + name}
			if has(main.Caught, signals["HUP"]) {
				f.Advice = []string{useSignal("SIGHUP")}
			} else {
				f.Advice = []string{useSignal("SIGKILL")}
			}
			return f, nil
		}
		return Finding{Verdict: Waits, Why: main.program() + " ignores " + name, Advice: otherSignal(main, signal, useSignal)}, nil

	case has(main.Caught, signal):
		if main.isShell() && child != nil {
			return Finding{Verdict: Depends,
				Why:    fmt.Sprintf("%s has a trap for %s, but runs it only when %q has ended", main.program(), name, child.command()),
				Advice: []string{"Fine if the script starts it with & and then uses wait. If not, change that"}}, nil
		}
		if main.isNode() && first {
			return Finding{Verdict: Depends,
				Why:    "Node.js as PID 1 stops only if the program has process.on('" + name + "')",
				Advice: []string{"If it has not: " + useInit}}, nil
		}
		return Finding{Verdict: Stops, Why: main.program() + " handles " + name}, nil

	case has(main.Blocked, signal):
		// It takes the signal with sigwait or signalfd
		return Finding{Verdict: Stops, Why: main.program() + " waits for " + name}, nil

	case !first && !harmless(signal):
		return Finding{Verdict: Stops, Why: name + " ends " + main.program()}, nil
	}

	// Nobody takes the signal
	if main.isShell() && child != nil {
		return shellInFront(main, *child, signal, name, useInit), nil
	}
	f := Finding{Verdict: Waits, Why: fmt.Sprintf("%s does not handle %s", main.program(), name)}
	if harmless(signal) {
		f.Advice = []string{useSignal("SIGTERM")}
		return f, nil
	}
	f.Why += ", and Linux protects PID 1 from it"
	f.Advice = []string{useInit}
	if !main.isShell() {
		f.Advice = append(f.Advice, otherSignal(main, signal, useSignal)...)
	}
	return f, nil
}

func newestChild(p Proc, all []Proc) *Proc {
	var found *Proc
	for i := range all {
		if all[i].Parent == p.Pid && (found == nil || all[i].Pid > found.Pid) {
			found = &all[i]
		}
	}
	return found
}

// shellInFront is the usual reason: the shell gets the signal and keeps it for itself
func shellInFront(shell, child Proc, signal int, name, useInit string) Finding {
	f := Finding{Verdict: Waits, Why: fmt.Sprintf("%s is in front of %q and does not pass %s on", shell.program(), child.command(), name)}
	if child.program() == "sleep" {
		// A loop. There is no last command that could take over
		f.Advice = []string{useInit}
		return f
	}
	text, inline := shell.script()
	text = strings.TrimSpace(text)
	switch {
	case !inline && text != "":
		f.Advice = []string{fmt.Sprintf("%s: put exec in front of the last command", text)}
	case strings.HasPrefix(text, "exec ") || several.MatchString(text) || text == "":
		f.Advice = []string{"Put exec in front of the last command in the shell"}
	case plain.MatchString(text):
		f.Advice = []string{`Dockerfile: CMD ["` + strings.Join(strings.Fields(text), `", "`) + `"]`}
	default:
		f.Advice = []string{"Dockerfile: CMD exec " + text}
	}
	if !has(child.Caught|child.Blocked, signal) || child.isNode() {
		// Then it would be PID 1 itself and be protected too
		f.Advice = append(f.Advice, "And, as "+child.program()+" may not handle "+name+" either: "+useInit)
	}
	return f
}

// otherSignal finds a signal that the program does handle
func otherSignal(p Proc, not int, use func(string) string) []string {
	for _, s := range []string{"TERM", "INT", "QUIT"} {
		if signals[s] != not && has(p.Caught, signals[s]) {
			return []string{"Or, as it handles SIG" + s + ": " + use("SIG"+s)}
		}
	}
	return nil
}
