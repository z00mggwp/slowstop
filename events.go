package main

import (
	"encoding/json"
	"strings"
	"time"
)

type event struct {
	Action   string
	TimeNano int64 `json:"timeNano"`
	Actor    struct{ Attributes map[string]string }
}

// Past is how the last stop of a container went
type Past struct {
	Took   time.Duration
	Killed bool
	When   time.Time
}

// history reads the last stops from the events that Docker remembers, by container name
func history() map[string]Past {
	out, err := docker("events", "--since", "168h", "--until", "0s", "--filter", "type=container",
		"--filter", "event=kill", "--filter", "event=die", "--format", "{{json .}}")
	if err != nil {
		return nil // only additional information
	}
	return parseEvents(string(out))
}

func parseEvents(out string) map[string]Past {
	past := map[string]Past{}
	asked := map[string]event{}
	killed := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		name := e.Actor.Attributes["name"]
		switch e.Action {
		case "kill":
			if e.Actor.Attributes["signal"] == "9" {
				killed[name] = true
			} else if _, ok := asked[name]; !ok {
				asked[name] = e
			}
		case "die":
			if start, ok := asked[name]; ok {
				past[name] = Past{Took: time.Duration(e.TimeNano - start.TimeNano), Killed: killed[name], When: time.Unix(0, e.TimeNano)}
			}
			delete(asked, name)
			delete(killed, name)
		}
	}
	return past
}
