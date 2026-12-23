# Contributing

- `diagnose.go` decides. It only gets the processes and the stop signal, so everything there can be tested without Docker
- `docker.go` reads the processes, directly or with a small container
- `events.go` finds out how the last stop went

`go test ./...` works everywhere. `go build && bash tests/real.sh` needs Linux with Docker and `jq`. It takes about a minute, and only touches containers named `slowstop-test-*`.

It says the wrong thing about a container? Add the container to `tests/real.sh`. That is the most useful pull request.
