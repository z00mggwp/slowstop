package main

import (
	"strings"
	"testing"
	"time"
)

func proc(pid, parent int, caught, ignored uint64, args ...string) Proc {
	return Proc{Pid: pid, Parent: parent, InnerPid: pid, Name: args[0], Args: args, Caught: caught, Ignored: ignored}
}

const term, interrupt, hangup = 1 << 14, 1 << 1, 1

func TestDiagnose(t *testing.T) {
	for name, c := range map[string]struct {
		all     []Proc
		signal  string
		compose bool
		verdict Verdict
		says    string
	}{
		"handles":      {[]Proc{proc(1, 0, term, 0, "/srv/app")}, "", false, Stops, "app handles SIGTERM"},
		"does not":     {[]Proc{proc(1, 0, 0, 0, "app")}, "", false, Waits, "docker run --init"},
		"compose":      {[]Proc{proc(1, 0, 0, 0, "app")}, "", true, Waits, "compose.yaml: init: true"},
		"other signal": {[]Proc{proc(1, 0, interrupt, 0, "python3", "-m", "http.server")}, "", true, Waits, "stop_signal: SIGINT"},
		"shell form":   {[]Proc{proc(1, 0, 0, 0, "/bin/sh", "-c", "app --port 80"), proc(7, 1, term, 0, "app", "--port", "80")}, "", false, Waits, `CMD ["app", "--port", "80"]`},
		"variable":     {[]Proc{proc(1, 0, 0, 0, "/bin/sh", "-c", "app $PORT"), proc(7, 1, term, 0, "app", "80")}, "", false, Waits, "CMD exec app $PORT"},
		"several":      {[]Proc{proc(1, 0, 0, 0, "/bin/sh", "-c", "migrate && app"), proc(7, 1, term, 0, "app")}, "", false, Waits, "exec in front of the last command"},
		"script":       {[]Proc{proc(1, 0, 0, 0, "/bin/bash", "-e", "/start.sh"), proc(7, 1, 0, 0, "app")}, "", false, Waits, "/start.sh: put exec"},
		"unprotected":  {[]Proc{proc(1, 0, 0, 0, "/bin/bash", "/start.sh"), proc(7, 1, 0, 0, "app")}, "", false, Waits, "--init"},
		"trap":         {[]Proc{proc(1, 0, term, 0, "bash", "/start.sh"), proc(7, 1, 0, 0, "app")}, "", false, Depends, "trap"},
		"init":         {[]Proc{proc(1, 0, 0, 0, "/sbin/docker-init", "--", "app"), proc(7, 1, 0, 0, "app")}, "", false, Stops, "ends app"},
		"init ignored": {[]Proc{proc(1, 0, 0, 0, "tini", "--", "app"), proc(7, 1, 0, term, "app")}, "", false, Waits, "ignores"},
		"interactive":  {[]Proc{proc(1, 0, hangup, term, "bash")}, "", false, Waits, "SIGHUP"},
		"kill":         {[]Proc{proc(1, 0, 0, 0, "app")}, "SIGKILL", false, Stops, "killed at once"},
		"number":       {[]Proc{proc(1, 0, 1<<27, 0, "apache2")}, "28", false, Stops, "SIGWINCH"},
		"node":         {[]Proc{proc(1, 0, term, 0, "node", "a.js")}, "", false, Depends, "process.on('SIGTERM')"},
		"real time":    {[]Proc{proc(1, 0, 1<<36, 0, "init")}, "SIGRTMIN+3", false, Stops, "handles"},
	} {
		f, err := diagnose(c.all[0], c.all, c.signal, c.compose)
		text := f.Why + "\n" + strings.Join(f.Advice, "\n")
		if err != nil || f.Verdict != c.verdict || !strings.Contains(text, c.says) {
			t.Errorf("%s: %v %v\n%s", name, f.Verdict, err, text)
		}
	}
	if _, err := diagnose(proc(1, 0, 0, 0, "a"), nil, "SIGNONSENSE", false); err == nil {
		t.Error("unknown signal")
	}
}

func TestParse(t *testing.T) {
	status := "Name:\tapp\nUmask:\t0022\nPid:\t4711\nPPid:\t4700\nNSpid:\t4711\t1\nSigBlk:\t0000000000000000\nSigIgn:\t0000000000001000\nSigCgt:\t0000000000004002\n"
	p, ok := parseStatus(status, "app\x00--name\x00a b\x00")
	if !ok || p.Pid != 4711 || p.InnerPid != 1 || p.Parent != 4700 || len(p.Args) != 3 || !has(p.Caught, 15) || !has(p.Caught, 2) || has(p.Caught, 9) || !has(p.Ignored, 13) {
		t.Errorf("%+v %v", p, ok)
	}
	all := parseHelper("@@@ 1\n" + status + "@@=\napp\x01x\x01\n@@@ 9\nbroken\n@@=\n\n")
	if len(all) != 1 || strings.Join(all[0].Args, "|") != "app|x" {
		t.Errorf("%+v", all)
	}
}

func TestEvents(t *testing.T) {
	past := parseEvents(`{"Action":"kill","timeNano":1000000000,"Actor":{"Attributes":{"name":"a","signal":"15"}}}
{"Action":"kill","timeNano":2000000000,"Actor":{"Attributes":{"name":"b","signal":"15"}}}
{"Action":"die","timeNano":2500000000,"Actor":{"Attributes":{"name":"b","exitCode":"0"}}}
{"Action":"kill","timeNano":11000000000,"Actor":{"Attributes":{"name":"a","signal":"9"}}}
{"Action":"die","timeNano":11100000000,"Actor":{"Attributes":{"name":"a","exitCode":"137"}}}
{"Action":"die","timeNano":12000000000,"Actor":{"Attributes":{"name":"c","exitCode":"1"}}}
`)
	if len(past) != 2 || !past["a"].Killed || past["a"].Took != 10100*time.Millisecond || past["b"].Killed || past["b"].Took != 500*time.Millisecond {
		t.Errorf("%+v", past)
	}
}
