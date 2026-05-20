# oj-judger

`oj-judger` is a lightweight judging stack built on top of `criyle/go-judge`.
It contains language-specific judge images and a scheduler service that accepts
source code submissions, selects the correct image, runs the submission inside
`go-judge`, and returns the result as JSON.

## Components

- `language/c++`: C++ judge image, tag `oj-judger:cpp`
- `language/python`: Python judge image, tag `oj-judger:python`
- `language/rust`: Rust judge image, tag `oj-judger:rust`
- `scheduler`: Go service that exposes HTTP APIs and dispatches jobs to the
  language images

## Directory layout

```text
oj-judger/
├── language/
│   ├── c++/
│   ├── python/
│   └── rust/
└── scheduler/
```

## How it works

1. The client uploads a source file to the scheduler.
2. The scheduler chooses the image by language.
3. The scheduler starts a temporary `go-judge` container from that image.
4. The source code is compiled if needed, then executed inside `go-judge`.
5. The scheduler collects the result and returns JSON.

The scheduler uses a bounded queue and a fixed worker pool:

- requests are queued before execution
- the number of concurrent judging jobs is globally limited
- overloaded requests return `503 Service Unavailable`

## Supported languages

- `c++`, `cpp`, `cxx`, `cc` -> `oj-judger:cpp`
- `python`, `python3`, `py` -> `oj-judger:python`
- `rust`, `rs` -> `oj-judger:rust`

## Build language images

Build all three images:

```bash
cd /home/ubuntu/oj-judger/language/c++
sudo docker build -t oj-judger:cpp .

cd /home/ubuntu/oj-judger/language/python
sudo docker build -t oj-judger:python .

cd /home/ubuntu/oj-judger/language/rust
sudo docker build -t oj-judger:rust .
```

## Run scheduler

From `/home/ubuntu/oj-judger/scheduler`:

```bash
go run ./cmd/scheduler
```

Default address:

```text
:18080
```

Note: the scheduler must run with permission to access Docker on the host.
If the current user cannot access `/var/run/docker.sock`, start it with a user
that has Docker permission.

## API

### `GET /healthz`

Returns scheduler health and queue state.

### `POST /judge`

Multipart form fields:

- `language`: required language name
- `file`: required source file upload
- `stdin`: optional standard input
- `time_limit_ms`: optional CPU time limit, default `2000`
- `memory_limit_mb`: optional memory limit, default `256`

Example:

```bash
curl -X POST http://127.0.0.1:18080/judge \
  -F language=python \
  -F file=@/path/to/main.py \
  -F stdin=hello
```

## Scheduler configuration

The scheduler supports these environment variables:

- `SCHEDULER_ADDR`: listen address, default `:18080`
- `SCHEDULER_DOCKER_BIN`: docker executable name, default `docker`
- `SCHEDULER_CPP_IMAGE`: override the C++ image tag
- `SCHEDULER_PYTHON_IMAGE`: override the Python image tag
- `SCHEDULER_RUST_IMAGE`: override the Rust image tag
- `SCHEDULER_STARTUP_TIMEOUT`: temporary judge container startup timeout, default `10s`
- `SCHEDULER_REQUEST_TIMEOUT`: whole judging request timeout, default `45s`
- `SCHEDULER_MAX_UPLOAD_BYTES`: upload size limit, default `1048576`
- `SCHEDULER_MAX_OUTPUT_BYTES`: stdout/stderr size limit, default `65536`
- `SCHEDULER_MAX_BINARY_BYTES`: compiled artifact size limit, default `67108864`
- `SCHEDULER_DEFAULT_TIME_LIMIT`: default run CPU limit, default `2s`
- `SCHEDULER_DEFAULT_MEMORY_LIMIT_BYTES`: default run memory limit, default `268435456`
- `SCHEDULER_MAX_WORKERS`: global concurrent judging limit, default `2`
- `SCHEDULER_MAX_QUEUE_SIZE`: waiting queue size, default `16`

Example custom startup:

```bash
cd /home/ubuntu/oj-judger/scheduler
SCHEDULER_ADDR=:19080 \
SCHEDULER_MAX_WORKERS=4 \
SCHEDULER_MAX_QUEUE_SIZE=32 \
go run ./cmd/scheduler
```

## Per-language notes

- C++ image includes `g++`, `gcc`, and `make`
- Python image includes `python3`
- Rust image includes `rustc`

See the language-specific READMEs for details:

- [language/c++/README.md](/home/ubuntu/oj-judger/language/c++/README.md)
- [language/python/README.md](/home/ubuntu/oj-judger/language/python/README.md)
- [language/rust/README.md](/home/ubuntu/oj-judger/language/rust/README.md)
- [scheduler/README.md](/home/ubuntu/oj-judger/scheduler/README.md)

## Notes

- `go-judge` containers are started with `--privileged`.
- The scheduler creates one temporary judge container per request.
- Compiled binaries cached by `go-judge` are deleted after the request.
- This project currently focuses on single-submission execution and does not yet implement full OJ business concepts such as test case sets, scoring, or persistence.
