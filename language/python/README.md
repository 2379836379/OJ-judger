# oj-judger

Custom `go-judge` image with a Python runtime.

This image extends `criyle/go-judge:latest` directly and installs Python 3 in
place.

## Included tools

- `python3`
- standard Python runtime from Debian

## Build

From `/home/ubuntu/oj-judger/language/python`:

```bash
docker build -t oj-judger:python .
```

## Run

```bash
docker run -d \
  --name oj-judger-python \
  --privileged \
  --shm-size=256m \
  -p 5050:5050 \
  oj-judger:python
```

`go-judge` requires `--privileged` for nested container isolation.

## Verify

Check the service:

```bash
curl http://127.0.0.1:5050/version
curl http://127.0.0.1:5050/config
```

Check the Python runtime inside the image:

```bash
docker run --rm --entrypoint python3 oj-judger:python --version
```

## Notes

- Port `5050` is the HTTP API.
- Ports `5051` and `5052` are also exposed by `go-judge`.
- This project only builds the judge image; submission orchestration still needs to be implemented by the caller.
