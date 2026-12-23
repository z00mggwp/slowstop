package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

type Container struct {
	ID    string `json:"Id"`
	Name  string
	State struct {
		Pid     int
		Running bool
		Paused  bool
	}
	Config struct {
		StopSignal  string
		StopTimeout *int
		Labels      map[string]string
	}
	HostConfig struct{ PidMode string }
}

func (c Container) title() string { return strings.TrimPrefix(c.Name, "/") }

func (c Container) compose() bool { return c.Config.Labels["com.docker.compose.service"] != "" }

func (c Container) timeout() int {
	if c.Config.StopTimeout != nil {
		return *c.Config.StopTimeout
	}
	return 10
}

func docker(args ...string) ([]byte, error) {
	cmd := exec.Command("docker", args...)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		if text := strings.TrimSpace(errs.String()); text != "" {
			return nil, fmt.Errorf("%s", text)
		}
		return nil, fmt.Errorf("docker: %w", err)
	}
	return out.Bytes(), nil
}

func containers(names []string) ([]Container, error) {
	if len(names) == 0 {
		out, err := docker("ps", "-q", "--no-trunc")
		if err != nil {
			return nil, err
		}
		names = strings.Fields(string(out))
		if len(names) == 0 {
			return nil, nil
		}
	}
	out, err := docker(append([]string{"container", "inspect", "--"}, names...)...)
	if err != nil {
		return nil, err
	}
	var found []Container
	return found, json.Unmarshal(out, &found)
}

// parseStatus reads /proc/PID/status and /proc/PID/cmdline
func parseStatus(status, cmdline string) (Proc, bool) {
	var p Proc
	seen := 0
	lines := bufio.NewScanner(strings.NewReader(status))
	for lines.Scan() {
		key, value, _ := strings.Cut(lines.Text(), ":")
		value = strings.TrimSpace(value)
		switch key {
		case "Name":
			p.Name = value
		case "Pid":
			p.Pid, _ = strconv.Atoi(value)
			p.InnerPid = p.Pid
			seen++
		case "PPid":
			p.Parent, _ = strconv.Atoi(value)
		case "NSpid":
			// From outside to inside
			if f := strings.Fields(value); len(f) > 0 {
				p.InnerPid, _ = strconv.Atoi(f[len(f)-1])
			}
		case "SigBlk":
			p.Blocked, _ = strconv.ParseUint(value, 16, 64)
		case "SigIgn":
			p.Ignored, _ = strconv.ParseUint(value, 16, 64)
		case "SigCgt":
			p.Caught, _ = strconv.ParseUint(value, 16, 64)
			seen++
		}
	}
	if cmdline = strings.TrimRight(cmdline, "\x00"); cmdline != "" {
		p.Args = strings.Split(cmdline, "\x00")
	}
	return p, seen == 2
}

// fromHost reads the processes directly. That works on the Linux machine that runs Docker
func fromHost(c Container) (Proc, []Proc, bool) {
	if runtime.GOOS != "linux" || c.State.Pid == 0 {
		return Proc{}, nil, false
	}
	// With a Docker on another machine this number could be any process of this one
	group, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", c.State.Pid))
	if err != nil || !strings.Contains(string(group), c.ID) {
		return Proc{}, nil, false
	}
	var all []Proc
	folders, _ := filepath.Glob("/proc/[0-9]*")
	for _, f := range folders {
		status, err := os.ReadFile(f + "/status")
		if err != nil {
			continue
		}
		cmdline, _ := os.ReadFile(f + "/cmdline")
		if p, ok := parseStatus(string(status), string(cmdline)); ok {
			all = append(all, p)
		}
	}
	return pick(all, c.State.Pid)
}

func pick(all []Proc, pid int) (Proc, []Proc, bool) {
	for _, p := range all {
		if p.Pid == pid {
			return p, all, true
		}
	}
	return Proc{}, nil, false
}

const look = `cd /proc; for p in [0-9]*; do [ -r $p/status ] || continue; echo "@@@ $p"; cat $p/status; echo "@@="; tr '\0' '\001' < $p/cmdline; echo; done 2>/dev/null`

// fromHelper starts a small container that sees the processes of the other one, for Docker Desktop and other machines
func fromHelper(c Container, image string) (Proc, []Proc, error) {
	pid := 1
	if c.HostConfig.PidMode == "host" {
		pid = c.State.Pid
	} else if c.HostConfig.PidMode != "" && c.HostConfig.PidMode != "private" {
		return Proc{}, nil, fmt.Errorf("it shares its processes with %s", c.HostConfig.PidMode)
	}
	out, err := docker("run", "--rm", "--network", "none", "--pid", "container:"+c.ID, "--entrypoint", "sh", image, "-c", look)
	if err != nil {
		return Proc{}, nil, err
	}
	all := parseHelper(string(out))
	if main, all, ok := pick(all, pid); ok {
		if c.HostConfig.PidMode == "" || c.HostConfig.PidMode == "private" {
			main.InnerPid = 1
		}
		return main, all, nil
	}
	return Proc{}, nil, fmt.Errorf("its main process is gone")
}

func parseHelper(out string) []Proc {
	var all []Proc
	for _, part := range strings.Split("\n"+out, "\n@@@ ")[1:] {
		status, cmdline, _ := strings.Cut(part, "\n@@=\n")
		cmdline = strings.ReplaceAll(strings.TrimSuffix(cmdline, "\n"), "\x01", "\x00")
		if p, ok := parseStatus(status, cmdline); ok {
			all = append(all, p)
		}
	}
	return all
}
