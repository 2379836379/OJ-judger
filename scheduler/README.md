# scheduler

`scheduler` is a lightweight HTTP service that accepts source files, picks a language image, places the request into a bounded queue, runs it through a fixed worker pool, and returns JSON.

## Supported languages

- `c++`, `cpp`, `cxx`, `cc` -> `oj-judger:cpp`
- `python`, `python3`, `py` -> `oj-judger:python`
- `rust`, `rs` -> `oj-judger:rust`

## Run

From `/home/ubuntu/oj-judger/scheduler`:

```bash
go run ./cmd/scheduler
```

## API

- `GET /healthz` returns a simple health response.
- `POST /judge` accepts multipart form fields:
- `language`: required language name
- `file`: required source file upload
- `stdin`: optional stdin content
- `time_limit_ms`: optional run CPU limit in milliseconds, default `2000`
- `memory_limit_mb`: optional memory limit in MiB, default `256`

Example:

```bash
curl -X POST http://127.0.0.1:18080/judge \
  -F language=rust \
  -F file=@/path/to/main.rs \
  -F stdin=hello
```

## Environment variables

- `SCHEDULER_ADDR`: listen address, default `:18080`
- `SCHEDULER_DOCKER_BIN`: docker executable name, default `docker`
- `SCHEDULER_CPP_IMAGE`: override the C++ image tag
- `SCHEDULER_PYTHON_IMAGE`: override the Python image tag
- `SCHEDULER_RUST_IMAGE`: override the Rust image tag
- `SCHEDULER_STARTUP_TIMEOUT`: startup timeout, default `10s`
- `SCHEDULER_REQUEST_TIMEOUT`: whole request timeout, default `45s`
- `SCHEDULER_MAX_UPLOAD_BYTES`: upload limit, default `1048576`
- `SCHEDULER_MAX_OUTPUT_BYTES`: stdout/stderr limit, default `65536`
- `SCHEDULER_MAX_BINARY_BYTES`: compile artifact limit, default `67108864`
- `SCHEDULER_DEFAULT_TIME_LIMIT`: default run CPU limit, default `2s`
- `SCHEDULER_DEFAULT_MEMORY_LIMIT_BYTES`: default memory limit, default `268435456`
- `SCHEDULER_MAX_WORKERS`: global concurrent judging limit, default `2`
- `SCHEDULER_MAX_QUEUE_SIZE`: pending queue size, default `16`

## Notes

- The service needs host permission to call Docker.
- The global concurrency limit is enforced by a fixed worker pool.
- The queue is bounded; overloaded requests return `503 Service Unavailable`.
- Cached binaries are deleted after the request finishes.
