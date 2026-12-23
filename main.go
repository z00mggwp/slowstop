// slowstop finds out why containers take 10 seconds to stop
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"time"
)

var version = "dev"

type Result struct {
	Container string   `json:"container"`
	Verdict   string   `json:"verdict"`
	Seconds   int      `json:"timeout"`
	Why       string   `json:"why"`
	Advice    []string `json:"advice,omitempty"`
	LastStop  *float64 `json:"lastStop,omitempty"`
	Killed    bool     `json:"lastStopKilled,omitempty"`
	when      time.Time
	level     int
}

const usage = `slowstop finds out why containers take 10 seconds to stop. It stops nothing.

  slowstop [CONTAINER...]     all running containers, or only these

`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errs io.Writer) int {
	flags := flag.NewFlagSet("slowstop", flag.ContinueOnError)
	flags.SetOutput(errs)
	flags.Usage = func() { fmt.Fprint(errs, usage); flags.PrintDefaults() }
	fail := flags.Bool("fail", false, "end with 1 if a container has to be killed")
	asJSON := flags.Bool("json", false, "print JSON")
	helper := flags.String("helper", "busybox:1.37", "image to look with, if the processes cannot be read directly")
	forceHelper := flags.Bool("use-helper", false, "always use that image")
	showVersion := flags.Bool("version", false, "print the version")
	if err := flags.Parse(args); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(out, "slowstop", version)
		return 0
	}

	found, err := containers(flags.Args())
	if err != nil {
		fmt.Fprintln(errs, "slowstop:", err)
		return 2
	}
	past := history()
	results := []Result{}
	problems := 0
	for _, c := range found {
		if !c.State.Running {
			fmt.Fprintf(errs, "slowstop: %s is not running\n", c.title())
			problems++
			continue
		}
		main, all, ok := Proc{}, []Proc(nil), false
		if !*forceHelper {
			main, all, ok = fromHost(c)
		}
		if !ok {
			if main, all, err = fromHelper(c, *helper); err != nil {
				fmt.Fprintf(errs, "slowstop: cannot look into %s: %v\n", c.title(), err)
				problems++
				continue
			}
		}
		f, err := diagnose(main, all, c.Config.StopSignal, c.compose())
		if err != nil {
			fmt.Fprintf(errs, "slowstop: %s: %v\n", c.title(), err)
			problems++
			continue
		}
		r := Result{Container: c.title(), Verdict: f.Verdict.String(), Seconds: c.timeout(), Why: f.Why, Advice: f.Advice, level: int(f.Verdict)}
		if p, ok := past[c.title()]; ok {
			s := p.Took.Seconds()
			r.LastStop, r.Killed, r.when = &s, p.Killed, p.When
		}
		results = append(results, r)
	}
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].level != results[j].level {
			return results[i].level > results[j].level
		}
		return results[i].Container < results[j].Container
	})

	if *asJSON {
		e := json.NewEncoder(out)
		e.SetIndent("", "  ")
		e.SetEscapeHTML(false)
		e.Encode(results)
	} else {
		print(out, results)
	}
	if problems > 0 {
		return 2
	}
	if *fail && len(results) > 0 && results[0].level == int(Waits) {
		return 1
	}
	return 0
}

func print(out io.Writer, results []Result) {
	if len(results) == 0 {
		fmt.Fprintln(out, "No container is running.")
		return
	}
	bad := 0
	for _, r := range results {
		if r.level == int(Waits) {
			bad++
		}
	}
	containers := "containers"
	if len(results) == 1 {
		containers = "container"
	}
	fmt.Fprintf(out, "%d of %d %s will not stop when Docker asks, but be killed after the timeout\n", bad, len(results), containers)
	for _, r := range results {
		switch Verdict(r.level) {
		case Waits:
			fmt.Fprintf(out, "\n%s  %d s, then killed\n", r.Container, r.Seconds)
		case Depends:
			fmt.Fprintf(out, "\n%s  depends\n", r.Container)
		default:
			fmt.Fprintf(out, "\n%s  stops\n", r.Container)
		}
		fmt.Fprintf(out, "  %s\n", r.Why)
		for _, a := range r.Advice {
			fmt.Fprintf(out, "  > %s\n", a)
		}
		if r.LastStop != nil {
			how := "took"
			if r.Killed {
				how = "was killed after"
			}
			fmt.Fprintf(out, "  The last stop %s %.1f s, on %s\n", how, *r.LastStop, r.when.Format("Jan 2 15:04"))
		}
	}
}
