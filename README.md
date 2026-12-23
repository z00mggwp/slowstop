> **Note:** This project is no longer actively developed. The code and releases stay available.

# slowstop

`docker stop` and `docker compose down` take 10 seconds, every time. That is no work being done: Docker asks the container to stop, nobody in it listens, and after the timeout it is killed. A database that is killed like that may have to repair itself.

slowstop looks into the running containers and says which ones will do that, why, and what to change. It stops nothing.

```text
$ slowstop
3 of 5 containers will not stop when Docker asks, but be killed after the timeout

api  10 s, then killed
  sh is in front of "redis-server *:7000" and does not pass SIGTERM on
  > /entry.sh: put exec in front of the last command

files  10 s, then killed
  python does not handle SIGTERM, and Linux protects PID 1 from it
  > compose.yaml: init: true
  > Or, as it handles SIGINT: compose.yaml: stop_signal: SIGINT
  Last time it was killed after 10.2 s, on Dec 23 14:03

worker  10 s, then killed
  bash is in front of "sleep 1" and does not pass SIGTERM on
  > compose.yaml: init: true

cache  stops
  redis-server handles SIGTERM

web  stops
  nginx handles SIGQUIT
```

With [Scoop](https://scoop.sh):

```
scoop bucket add z00 https://github.com/z00mggwp/scoop-bucket
scoop install z00/slowstop
```

## Install

One file for Linux, macOS and Windows from the [releases](https://github.com/z00mggwp/slowstop/releases), or:

```sh
go install github.com/z00mggwp/slowstop@latest
```

It uses the `docker` command, so it sees what `docker ps` sees.

```sh
slowstop                 # all running containers
slowstop api worker      # only these
slowstop --fail          # ends with 1 if one has to be killed, for CI
slowstop --json
```

## How it knows

Linux lists for each process which signals it handles, ignores or blocks. slowstop compares that with the stop signal of the container, and knows the special cases: PID 1 is protected from signals that it does not handle, shells keep signals for themselves, and `tini` or `--init` pass them on.

If Docker still remembers the last stop of a container, it also says how long that really took.

On Docker Desktop, or with Docker on another machine, the processes cannot be read directly. Then it starts a `busybox` container for a moment that shares the process list of the other one. `--helper IMAGE` takes another image.

## Is it right?

The [test](tests/real.sh) starts 25 containers, asks slowstop, then stops all of them and measures: nginx, PostgreSQL, Redis, Apache, Node.js, Python, Ruby, PHP, shells and scripts, with and without the advice. For 21 it says "stops" or "killed", and each time that is what happens.

For the other 4 it says "depends", because it cannot know from outside:

- **Node.js as PID 1** always handles SIGTERM a little, but only stops if the program has `process.on('SIGTERM')`
- **A script with a `trap`** runs it only when the current command has ended

"Stops" means that somebody takes the signal. A program can still need long to finish its work.

## Limits

- Docker only. Podman may work with its `docker` command, but is not tested
- Windows containers have no signals like these

## License

MIT
